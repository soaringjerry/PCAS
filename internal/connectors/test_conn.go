package connectors

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// TestConnectionResult reports the outcome of a live pre-save connector connectivity test.
type TestConnectionResult struct {
	OK        bool     `json:"ok"`
	Kind      string   `json:"kind"`
	LatencyMs int64    `json:"latencyMs"`
	Message   string   `json:"message"`
	Count     int      `json:"count,omitempty"`
	Samples   []string `json:"samples,omitempty"`
	Error     string   `json:"error,omitempty"`
}

var imapExistsRe = regexp.MustCompile(`(?i)^\*\s+(\d+)\s+EXISTS\b`)

// TestConnection validates a connector configuration and performs a bounded, SSRF-safe
// live connectivity probe (without mutating database state).
func TestConnection(ctx context.Context, in ConfigureRequest, fallbackZone string) TestConnectionResult {
	started := time.Now()
	out := TestConnectionResult{Kind: in.Kind}
	if in.IntervalSeconds == 0 {
		in.IntervalSeconds = 300
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = "connectivity-test"
	}
	if err := CheckConfiguration(in); err != nil {
		out.LatencyMs = time.Since(started).Milliseconds()
		out.Error = "invalid_config"
		out.Message = "配置参数不合法（请检查必填项、端口范围、环境变量需以 PCAS_CONNECTOR_ 开头，且地址不可指向内网）"
		return out
	}

	switch in.Kind {
	case "webhook", "im", "phone":
		out.OK = true
		out.LatencyMs = time.Since(started).Milliseconds()
		out.Message = "推送通道配置有效，保存后将生成专属 Bearer Webhook 令牌"
		return out

	case "folder":
		return testFolderConnection(started, out)

	case "calendar_ics":
		return testICSConnection(ctx, in, fallbackZone, started, out)

	case "email_imap":
		return testIMAPConnection(ctx, in, started, out)

	case "poll", "yufolo":
		if in.Kind == "yufolo" && strings.TrimSpace(in.URL) == "" {
			out.OK = true
			out.LatencyMs = time.Since(started).Milliseconds()
			out.Message = "Yufolo 推送通道配置有效，保存后将生成专属令牌"
			return out
		}
		return testPollConnection(ctx, in, started, out)

	default:
		out.LatencyMs = time.Since(started).Milliseconds()
		out.Error = "unsupported_kind"
		out.Message = "不支持的连接器类型"
		return out
	}
}

func testFolderConnection(started time.Time, out TestConnectionResult) TestConnectionResult {
	root := strings.TrimSpace(os.Getenv("PCAS_INBOX_DIR"))
	out.LatencyMs = time.Since(started).Milliseconds()
	if root == "" {
		out.Error = "inbox_dir_unset"
		out.Message = "服务端尚未设置 PCAS_INBOX_DIR 环境变量，无法监听本地目录"
		return out
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		out.Error = "inbox_dir_unreadable"
		out.Message = "服务端 PCAS_INBOX_DIR 目录不存在或无读取权限"
		return out
	}
	out.OK = true
	out.Message = "本地收件目录可用，保存后将自动为该通道分配隔离目录"
	return out
}

func testICSConnection(ctx context.Context, in ConfigureRequest, fallbackZone string, started time.Time, out TestConnectionResult) TestConnectionResult {
	rawURL := in.URL
	if strings.HasPrefix(strings.ToLower(rawURL), "webcal://") {
		rawURL = "https://" + rawURL[len("webcal://"):]
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		out.LatencyMs = time.Since(started).Milliseconds()
		out.Error = "invalid_url"
		out.Message = "日历订阅地址格式无效"
		return out
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		out.LatencyMs = time.Since(started).Milliseconds()
		out.Error = "request_error"
		out.Message = "构造请求失败"
		return out
	}
	req.Header.Set("Accept", "text/calendar, text/plain;q=0.8")
	if in.TokenEnv != "" {
		token := os.Getenv(in.TokenEnv)
		if token == "" {
			out.LatencyMs = time.Since(started).Milliseconds()
			out.Error = "token_env_missing"
			out.Message = fmt.Sprintf("环境变量 %s 未设置或为空", in.TokenEnv)
			return out
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := safeHTTPClient(15 * time.Second).Do(req)
	out.LatencyMs = time.Since(started).Milliseconds()
	if err != nil {
		out.Error = "network_error"
		out.Message = "连接日历订阅地址失败（请检查地址可达性，内网地址已出于安全策略拦截）"
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		out.Error = fmt.Sprintf("http_%d", resp.StatusCode)
		out.Message = fmt.Sprintf("日历服务器返回 HTTP %d，请检查订阅链接或认证令牌", resp.StatusCode)
		return out
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, readBytes+1))
	if err != nil || len(data) > readBytes {
		out.Error = "read_failed"
		out.Message = "读取日历内容失败或体积超过 8 MiB 上限"
		return out
	}
	tz := strings.TrimSpace(fallbackZone)
	if tz == "" {
		tz = "UTC"
	}
	events, _, err := ParseICS(data, tz)
	if err != nil {
		out.Error = "parse_failed"
		out.Message = "返回内容不是有效的 RFC 5545 .ics 日历格式"
		return out
	}
	out.OK = true
	out.Count = len(events)
	for _, ev := range events {
		if len(out.Samples) >= 3 {
			break
		}
		out.Samples = append(out.Samples, ev.Title)
	}
	out.Message = fmt.Sprintf("连通成功！解析到 %d 条日程（含周期重复展开）", len(events))
	return out
}

func testIMAPConnection(ctx context.Context, in ConfigureRequest, started time.Time, out TestConnectionResult) TestConnectionResult {
	host, _ := in.Config["host"].(string)
	username, _ := in.Config["username"].(string)
	mailbox, _ := in.Config["mailbox"].(string)
	host = strings.TrimSpace(host)
	username = strings.TrimSpace(username)
	mailbox = strings.TrimSpace(mailbox)
	if mailbox == "" {
		mailbox = "INBOX"
	}
	port := "993"
	if p, ok := in.Config["port"].(float64); ok && p > 0 && p < 65536 {
		port = strconv.Itoa(int(p))
	} else if ps, ok := in.Config["port"].(string); ok && strings.TrimSpace(ps) != "" {
		port = strings.TrimSpace(ps)
	}
	password := os.Getenv(in.TokenEnv)
	if password == "" || hasIMAPControl(password) {
		out.LatencyMs = time.Since(started).Milliseconds()
		out.Error = "token_env_missing"
		out.Message = fmt.Sprintf("服务端环境变量 %s 未设置（请先配置邮箱应用专用密码）", in.TokenEnv)
		return out
	}

	rawConn, err := safeDialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		out.LatencyMs = time.Since(started).Milliseconds()
		out.Error = "dial_failed"
		out.Message = fmt.Sprintf("无法连接到 IMAP 服务器 %s:%s", host, port)
		return out
	}
	tlsConn := tls.Client(rawConn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = rawConn.Close()
		out.LatencyMs = time.Since(started).Milliseconds()
		out.Error = "tls_failed"
		out.Message = "IMAP TLS 握手失败，请确认端口支持 IMAPS (993)"
		return out
	}
	defer tlsConn.Close()
	_ = tlsConn.SetDeadline(time.Now().Add(15 * time.Second))

	reader := bufio.NewReader(tlsConn)
	if _, err := readIMAPLine(reader); err != nil {
		out.LatencyMs = time.Since(started).Milliseconds()
		out.Error = "greeting_failed"
		out.Message = "未收到 IMAP 服务器欢迎响应"
		return out
	}
	tagNum := 0
	cmd := func(c string) ([]string, error) {
		tagNum++
		tag := fmt.Sprintf("T%04d", tagNum)
		if _, err := fmt.Fprintf(tlsConn, "%s %s\r\n", tag, c); err != nil {
			return nil, err
		}
		var lines []string
		for {
			line, err := readIMAPLine(reader)
			if err != nil {
				return nil, err
			}
			line = strings.TrimRight(line, "\r\n")
			if strings.HasPrefix(line, tag+" ") {
				if !strings.HasPrefix(strings.ToUpper(line), tag+" OK") {
					return lines, fmt.Errorf("imap_rejected")
				}
				return lines, nil
			}
			lines = append(lines, line)
		}
	}
	quote := func(s string) string {
		s = strings.ReplaceAll(s, `\`, `\\`)
		s = strings.ReplaceAll(s, `"`, `\"`)
		return `"` + s + `"`
	}
	if _, err := cmd("LOGIN " + quote(username) + " " + quote(password)); err != nil {
		out.LatencyMs = time.Since(started).Milliseconds()
		out.Error = "auth_failed"
		out.Message = "IMAP 登录认证失败，请核对邮箱账号与应用专用密码"
		return out
	}
	selectLines, err := cmd("SELECT " + quote(mailbox))
	_, _ = cmd("LOGOUT")
	out.LatencyMs = time.Since(started).Milliseconds()
	if err != nil {
		out.Error = "mailbox_not_found"
		out.Message = fmt.Sprintf("登录成功，但打开文件夹「%s」失败，请检查文件夹名称", mailbox)
		return out
	}
	for _, line := range selectLines {
		if m := imapExistsRe.FindStringSubmatch(strings.TrimSpace(line)); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				out.Count = n
			}
		}
	}
	out.OK = true
	out.Message = fmt.Sprintf("IMAP 连通成功！文件夹「%s」共有 %d 封邮件", mailbox, out.Count)
	return out
}

func testPollConnection(ctx context.Context, in ConfigureRequest, started time.Time, out TestConnectionResult) TestConnectionResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, in.URL, nil)
	if err != nil {
		out.LatencyMs = time.Since(started).Milliseconds()
		out.Error = "invalid_url"
		out.Message = "轮询 URL 格式无效"
		return out
	}
	req.Header.Set("Accept", "application/json")
	if in.TokenEnv != "" {
		token := os.Getenv(in.TokenEnv)
		if token == "" {
			out.LatencyMs = time.Since(started).Milliseconds()
			out.Error = "token_env_missing"
			out.Message = fmt.Sprintf("服务端环境变量 %s 未设置或为空", in.TokenEnv)
			return out
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := pollHTTPClient(15 * time.Second).Do(req)
	out.LatencyMs = time.Since(started).Milliseconds()
	if err != nil {
		out.Error = "network_error"
		out.Message = "连接轮询端点失败（内网/元地址默认被安全策略拦截）"
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotModified {
		out.Error = fmt.Sprintf("http_%d", resp.StatusCode)
		out.Message = fmt.Sprintf("轮询接口返回 HTTP %d", resp.StatusCode)
		return out
	}
	if resp.StatusCode == http.StatusNotModified {
		out.OK = true
		out.Message = "轮询接口连通成功（304 无新内容）"
		return out
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, readBytes+1))
	if err != nil || len(data) > readBytes {
		out.Error = "read_failed"
		out.Message = "读取响应体失败或超过 8 MiB"
		return out
	}
	var b Batch
	if err := json.Unmarshal(data, &b); err != nil {
		out.Error = "invalid_json"
		out.Message = "响应不是有效的 PCAS Batch JSON（需包含 records 数组）"
		return out
	}
	out.OK = true
	out.Count = len(b.Records)
	for _, r := range b.Records {
		if len(out.Samples) >= 3 {
			break
		}
		label := strings.TrimSpace(r.Title)
		if label == "" {
			label = r.ID
		}
		out.Samples = append(out.Samples, label)
	}
	out.Message = fmt.Sprintf("轮询连通成功！接口当前返回 %d 条记录", len(b.Records))
	return out
}
