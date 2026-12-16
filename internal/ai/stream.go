package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/diagnostics"
)

const (
	maxSSELineBytes  = 4 << 20
	maxSSETotalBytes = 32 << 20
)

func (r *Registry) doProviderRequest(ctx context.Context, p Provider, path string, body any, acceptSSE bool) (*http.Response, string, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.BaseURL, "/")+path, bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if acceptSSE {
		req.Header.Set("Accept", "text/event-stream, application/json")
	}
	key := os.Getenv(p.KeyEnv)
	if p.managed {
		key = p.apiKey
	}
	if key != "" {
		if p.Protocol == "anthropic" {
			req.Header.Set("x-api-key", key)
			if isOpenRouterURL(p.BaseURL) {
				req.Header.Set("Authorization", "Bearer "+key)
			}
		} else {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	if p.Protocol == "anthropic" {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	r.applyOpenRouterHeaders(req, p.BaseURL)
	response, err := r.httpClient().Do(req)
	if err != nil {
		return nil, key, mapTransportError(err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		defer response.Body.Close()
		var retryAfter time.Duration
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusServiceUnavailable {
			retryAfter = parseRetryAfter(response.Header.Get("Retry-After"), time.Now())
		}
		return nil, key, httpProviderError(p.Protocol, key, response, retryAfter)
	}
	return response, key, nil
}

func mapTransportError(err error) error {
	var networkErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkErr) && networkErr.Timeout()) {
		return context.DeadlineExceeded
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	return &ProviderError{OutcomeUnknown: true, Cause: err}
}

func cloneStreamBody(body map[string]any, includeStreamOptions bool) map[string]any {
	cloned := make(map[string]any, len(body)+2)
	for k, v := range body {
		cloned[k] = v
	}
	cloned["stream"] = true
	if includeStreamOptions {
		cloned["stream_options"] = map[string]any{"include_usage": true}
	}
	return cloned
}

func isStreamOptionsRejected(err error) bool {
	var pe *ProviderError
	if !errors.As(err, &pe) || pe.HTTPStatus != http.StatusBadRequest {
		return false
	}
	low := strings.ToLower(pe.Code + " " + pe.Message)
	return strings.Contains(low, "stream_options") || strings.Contains(low, "include_usage")
}

func (r *Registry) callStreamingJSON(
	ctx context.Context,
	p Provider,
	path string,
	body map[string]any,
	nonStreamOut any,
	consumeSSE func(reader io.Reader, key string) error,
) (bool, error) {
	wantOpts := path == "/chat/completions"
	reqBody := cloneStreamBody(body, wantOpts)
	resp, key, err := r.doProviderRequest(ctx, p, path, reqBody, true)
	if err != nil && wantOpts && isStreamOptionsRejected(err) && ctx.Err() == nil {
		reqBody = cloneStreamBody(body, false)
		resp, key, err = r.doProviderRequest(ctx, p, path, reqBody, true)
	}
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		return true, consumeSSE(resp.Body, key)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(nonStreamOut); err != nil {
		return false, &ProviderError{OutcomeUnknown: true, Cause: err}
	}
	return false, nil
}

func readSSEEvents(ctx context.Context, body io.Reader, onEvent func(eventName, data string) (bool, error)) error {
	scanner := bufio.NewScanner(io.LimitReader(body, maxSSETotalBytes))
	scanner.Buffer(make([]byte, 16<<10), maxSSELineBytes)

	var eventName string
	var dataBuf strings.Builder
	hasData := false
	totalBytes := 0

	flush := func() (bool, error) {
		if !hasData {
			eventName = ""
			return false, nil
		}
		payload := dataBuf.String()
		ev := eventName
		dataBuf.Reset()
		hasData = false
		eventName = ""
		return onEvent(ev, payload)
	}

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := strings.TrimRight(scanner.Text(), "\r")
		totalBytes += len(line) + 1
		if totalBytes > maxSSETotalBytes {
			return &ProviderError{OutcomeUnknown: true, Cause: fmt.Errorf("SSE stream exceeded limit")}
		}
		if line == "" {
			done, err := flush()
			if err != nil {
				return err
			}
			if done {
				return nil
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "event:"); ok {
			eventName = strings.TrimSpace(rest)
			continue
		}
		if rest, ok := strings.CutPrefix(line, "data:"); ok {
			if len(rest) > 0 && rest[0] == ' ' {
				rest = rest[1:]
			}
			if hasData {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(rest)
			hasData = true
		}
	}
	if err := scanner.Err(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return mapTransportError(err)
	}
	_, err := flush()
	return err
}

func parseSSEErrorEnvelope(protocol, key string, raw []byte) *ProviderError {
	var env struct {
		Type  string `json:"type"`
		Code  any    `json:"code"`
		Error *struct {
			Code                  any    `json:"code"`
			Type, Status, Message string `json:"type"`
			Msg                   string `json:"message"`
		} `json:"error"`
		Response *struct {
			Error *struct {
				Code    any    `json:"code"`
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		} `json:"response"`
	}
	// Decode flexibly using a generic map so standard error fields never collide.
	var root map[string]any
	if json.Unmarshal(raw, &root) != nil {
		return nil
	}
	errMap, _ := root["error"].(map[string]any)
	if errMap == nil {
		if respMap, ok := root["response"].(map[string]any); ok {
			errMap, _ = respMap["error"].(map[string]any)
		}
	}
	evType, _ := root["type"].(string)
	if errMap == nil && evType != "error" && evType != "response.failed" {
		_ = env
		return nil
	}
	code, msg := "", ""
	if errMap != nil {
		code = stringifyCode(errMap["code"])
		if code == "" {
			code, _ = errMap["status"].(string)
		}
		if code == "" {
			code, _ = errMap["type"].(string)
		}
		msg, _ = errMap["message"].(string)
	}
	if code == "" {
		code = stringifyCode(root["code"])
	}
	if code == "" && evType != "" {
		code = evType
	}
	if msg == "" {
		msg, _ = root["message"].(string)
	}
	if key != "" {
		code = strings.ReplaceAll(code, key, "[REDACTED]")
		msg = strings.ReplaceAll(msg, key, "[REDACTED]")
	}
	status := http.StatusBadGateway
	if code == "rate_limit_exceeded" || strings.Contains(strings.ToLower(code), "rate_limit") {
		status = http.StatusTooManyRequests
	}
	return &ProviderError{
		Protocol:   protocol,
		HTTPStatus: status,
		Code:       diagnostics.Sanitize(code, 48),
		Message:    diagnostics.Sanitize(msg, 160),
	}
}

func stringifyCode(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case float64:
		return fmt.Sprint(c)
	default:
		return ""
	}
}
