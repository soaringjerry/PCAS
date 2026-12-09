package connectors

import (
	"context"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"time"
)

var (
	scriptStyleBlockRe = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	blockBreakTagRe    = regexp.MustCompile(`(?i)</?(br|p|div|li|tr|h[1-6]|blockquote)\b[^>]*>`)
)

// stripHTMLClean removes <script>/<style> blocks, turns block tags into newlines,
// strips remaining HTML tags, and decodes HTML entities cleanly.
func stripHTMLClean(raw string) string {
	s := scriptStyleBlockRe.ReplaceAllString(raw, " ")
	s = blockBreakTagRe.ReplaceAllString(s, "\n")
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = spaceCollapseRe.ReplaceAllString(s, " ")
	s = blankLinesRe.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// isAlwaysBlockedIP reports IPs that are never safe targets even when local poll bridges
// are explicitly enabled (cloud metadata, link-local, multicast, unspecified, CGNAT).
func isAlwaysBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	if netip.MustParsePrefix("100.64.0.0/10").Contains(addr) {
		return true
	}
	// AWS/cloud IPv6 metadata endpoint fd00:ec2::254
	if addr.String() == "fd00:ec2::254" {
		return true
	}
	return false
}

// isBlockedRemoteIP reports whether ip belongs to loopback, private, link-local,
// multicast, unspecified, or carrier-grade NAT space (SSRF protection).
func isBlockedRemoteIP(ip net.IP) bool {
	if isAlwaysBlockedIP(ip) {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate()
}

// isBlockedHostLiteral checks obvious literal loopback/internal hostnames before DNS.
func isBlockedHostLiteral(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimSuffix(h, ".")
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".internal") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return isBlockedRemoteIP(ip)
	}
	return false
}

func isAlwaysBlockedHostLiteral(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimSuffix(h, ".")
	if h == "" || h == "metadata.google.internal" || strings.HasSuffix(h, ".internal") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return isAlwaysBlockedIP(ip)
	}
	return false
}

func dialWithIPPolicy(ctx context.Context, network, addr string, allowLocal bool) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if allowLocal {
		if isAlwaysBlockedHostLiteral(host) {
			return nil, fmt.Errorf("blocked_remote_host")
		}
	} else {
		if isBlockedHostLiteral(host) {
			return nil, fmt.Errorf("blocked_remote_host")
		}
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("resolve_failed")
	}
	var allowed []net.IPAddr
	for _, ip := range ips {
		if allowLocal {
			if isAlwaysBlockedIP(ip.IP) {
				return nil, fmt.Errorf("blocked_remote_ip")
			}
		} else if isBlockedRemoteIP(ip.IP) {
			return nil, fmt.Errorf("blocked_remote_ip")
		}
		allowed = append(allowed, ip)
	}
	d := &net.Dialer{Timeout: 15 * time.Second}
	var lastErr error
	for _, ip := range allowed {
		conn, derr := d.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}

// safeDialContext resolves host DNS and refuses to connect to loopback, private,
// link-local, or cloud-metadata IP addresses to prevent SSRF.
func safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return dialWithIPPolicy(ctx, network, addr, false)
}

// safeHTTPClient returns an HTTP client whose transport blocks SSRF targets and redirects.
func safeHTTPClient(timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = safeDialContext
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// pollHTTPClient applies full SSRF protection by default, while allowing self-hosted
// local poll bridges only when PCAS_ALLOW_LOCAL_POLL=true (cloud metadata stays blocked).
func pollHTTPClient(timeout time.Duration) *http.Client {
	allowLocal := strings.EqualFold(strings.TrimSpace(os.Getenv("PCAS_ALLOW_LOCAL_POLL")), "true")
	if !allowLocal {
		return safeHTTPClient(timeout)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return dialWithIPPolicy(ctx, network, addr, true)
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
