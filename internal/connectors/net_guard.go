package connectors

import (
	"context"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

var (
	scriptStyleBlockRe = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	blockBreakTagRe    = regexp.MustCompile(`(?i)</?(br|p|div|li|tr|h[1-6]|blockquote)\b[^>]*>`)
	htmlTitleTagRe     = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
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

// A wrapped default transport cannot be cloned to install the guarded dialer.
func cloneDefaultTransport() *http.Transport {
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		return base.Clone()
	}
	return &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true}
}

// safeHTTPClient returns an HTTP client whose transport blocks SSRF targets and redirects.
func safeHTTPClient(timeout time.Duration) *http.Client {
	tr := cloneDefaultTransport()
	tr.DialContext = safeDialContext
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// PublicWebpage holds sanitized plain-text content read from a public HTTP(S) page.
type PublicWebpage struct {
	URL       string
	FinalURL  string
	Title     string
	Text      string
	Truncated bool
}

// FetchPublicWebpage fetches one public HTTP(S) webpage through PCAS's SSRF-hardened
// transport (blocking loopback, RFC1918 private, link-local, CGNAT, and cloud metadata
// IPs across DNS and up to 3 redirects) and returns clean plain text.
func FetchPublicWebpage(ctx context.Context, rawURL string, maxRunes int) (PublicWebpage, error) {
	if maxRunes <= 0 {
		maxRunes = 4800
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return PublicWebpage{}, fmt.Errorf("invalid_url")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return PublicWebpage{}, fmt.Errorf("unsupported_scheme")
	}
	if isBlockedHostLiteral(parsed.Hostname()) {
		return PublicWebpage{}, fmt.Errorf("blocked_remote_host")
	}

	tr := cloneDefaultTransport()
	tr.DialContext = safeDialContext
	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too_many_redirects")
			}
			s := strings.ToLower(req.URL.Scheme)
			if (s != "http" && s != "https") || req.URL.User != nil || isBlockedHostLiteral(req.URL.Hostname()) {
				return fmt.Errorf("blocked_redirect")
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return PublicWebpage{}, err
	}
	req.Header.Set("User-Agent", "PCAS-WebReader/1.0 (+public-read-only)")
	req.Header.Set("Accept", "text/html,text/plain,text/markdown,application/xhtml+xml;q=0.9,*/*;q=0.1")

	resp, err := client.Do(req)
	if err != nil {
		return PublicWebpage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PublicWebpage{}, fmt.Errorf("http_%d", resp.StatusCode)
	}
	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if ct != "" && !strings.Contains(ct, "text/") && !strings.Contains(ct, "html") && !strings.Contains(ct, "json") && !strings.Contains(ct, "xml") {
		return PublicWebpage{}, fmt.Errorf("unsupported_content_type")
	}

	const maxBytes = 512 << 10
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return PublicWebpage{}, err
	}
	truncated := len(bodyBytes) > maxBytes
	if truncated {
		bodyBytes = bodyBytes[:maxBytes]
	}
	raw := string(bodyBytes)
	title := ""
	if m := htmlTitleTagRe.FindStringSubmatch(raw); len(m) == 2 {
		title = strings.TrimSpace(html.UnescapeString(spaceCollapseRe.ReplaceAllString(m[1], " ")))
	}
	text := raw
	if ct == "" || strings.Contains(ct, "html") || strings.Contains(ct, "xml") {
		text = stripHTMLClean(raw)
	} else {
		text = strings.TrimSpace(raw)
	}
	runes := []rune(text)
	if len(runes) > maxRunes {
		text = string(runes[:maxRunes])
		truncated = true
	}
	finalURL := parsed.String()
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return PublicWebpage{
		URL:       parsed.String(),
		FinalURL:  finalURL,
		Title:     title,
		Text:      text,
		Truncated: truncated,
	}, nil
}

// pollHTTPClient applies full SSRF protection by default, while allowing self-hosted
// local poll bridges only when PCAS_ALLOW_LOCAL_POLL=true (cloud metadata stays blocked).
func pollHTTPClient(timeout time.Duration) *http.Client {
	allowLocal := strings.EqualFold(strings.TrimSpace(os.Getenv("PCAS_ALLOW_LOCAL_POLL")), "true")
	if !allowLocal {
		return safeHTTPClient(timeout)
	}
	tr := cloneDefaultTransport()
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
