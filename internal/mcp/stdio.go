package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (s Server) Stdio(ctx context.Context, in io.Reader, out io.Writer, token, endpoint string) error {
	if !strings.HasPrefix(token, Prefix) {
		return errors.New("missing MCP key")
	}
	if endpoint != "" {
		u, err := url.Parse(endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			return errors.New("invalid MCP URL")
		}
		if u.Path == "" || u.Path == "/" {
			u.Path = "/mcp"
		}
		endpoint = u.String()
	} else if _, err := s.Store.AuthenticateMCPKey(ctx, token); err != nil {
		return err
	}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), maxMessage)
	enc := json.NewEncoder(out)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if endpoint != "" {
			msg, err := proxy(ctx, endpoint, token, scanner.Bytes())
			if err != nil {
				return err
			}
			if len(msg) > 0 {
				if err := enc.Encode(msg); err != nil {
					return err
				}
			}
			continue
		}
		// Reauthenticate every frame so revocation also reaches long-lived clients.
		k, err := s.Store.AuthenticateMCPKey(ctx, token)
		if err != nil {
			return err
		}
		if result := s.Handle(ctx, k, scanner.Bytes()); result != nil {
			if err := enc.Encode(result); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func proxy(ctx context.Context, endpoint, token string, raw []byte) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusAccepted {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, errors.New("MCP proxy request rejected")
	}
	var msg json.RawMessage
	err = json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&msg)
	return msg, err
}
