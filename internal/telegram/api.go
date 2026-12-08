// Package telegram connects one private Telegram chat to the workspace secretary.
package telegram

import (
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

const maxFileSize = 20 << 20

// Errors deliberately omit credential-bearing URLs and remote response bodies.
var errAPI = errors.New("telegram request failed")
var errFile = errors.New("telegram attachment unavailable or exceeds 20 MB")

type botAPI struct {
	baseURL string
	client  *http.Client
}

func newAPI() botAPI {
	return botAPI{baseURL: "https://api.telegram.org", client: &http.Client{
		Timeout:       40 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (a botAPI) call(ctx context.Context, token, method string, input, output any) error {
	b, err := json.Marshal(input)
	if err != nil {
		return errAPI
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/bot"+token+"/"+method, bytes.NewReader(b))
	if err != nil {
		return errAPI
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return errAPI
	}
	defer resp.Body.Close()
	var envelope struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&envelope) != nil || !envelope.OK {
		return errAPI
	}
	if output != nil && json.Unmarshal(envelope.Result, output) != nil {
		return errAPI
	}
	return nil
}

// identity asks Telegram for the stable bot user ID; credentials never become
// part of a request ID or a user-visible identifier.
func (a botAPI) identity(ctx context.Context, token string) (int64, error) {
	var user struct {
		ID  int64 `json:"id"`
		Bot bool  `json:"is_bot"`
	}
	if err := a.call(ctx, token, "getMe", map[string]any{}, &user); err != nil {
		return 0, err
	}
	if user.ID <= 0 || !user.Bot {
		return 0, errAPI
	}
	return user.ID, nil
}

func (a botAPI) download(ctx context.Context, token string, f file) ([]byte, string, error) {
	if f.Size > maxFileSize {
		return nil, "", errFile
	}
	var remote struct {
		Path string `json:"file_path"`
		Size int64  `json:"file_size"`
	}
	if err := a.call(ctx, token, "getFile", map[string]string{"file_id": f.ID}, &remote); err != nil {
		return nil, "", err
	}
	if remote.Size > maxFileSize || remote.Path == "" {
		return nil, "", errFile
	}
	// file_path is a relative path supplied by Telegram, never an arbitrary URL.
	for _, part := range strings.Split(remote.Path, "/") {
		if part == ".." || part == "." || part == "" {
			return nil, "", errFile
		}
	}
	path := (&url.URL{Path: remote.Path}).EscapedPath()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+"/file/bot"+token+"/"+path, nil)
	if err != nil {
		return nil, "", errAPI
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, "", errAPI
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > maxFileSize {
		return nil, "", errFile
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxFileSize+1))
	if err != nil || len(b) > maxFileSize {
		return nil, "", errFile
	}
	return b, remote.Path, nil
}

type chat struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title,omitempty"`
}
type tgUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`
	Username  string `json:"username,omitempty"`
}
type location struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}
type forwardOrigin struct {
	Type           string  `json:"type,omitempty"`
	SenderUser     *tgUser `json:"sender_user,omitempty"`
	SenderUserName string  `json:"sender_user_name,omitempty"`
	Chat           *chat   `json:"chat,omitempty"`
	SenderChat     *chat   `json:"sender_chat,omitempty"`
}
type replyMessage struct {
	ID      int64   `json:"message_id"`
	Text    string  `json:"text,omitempty"`
	Caption string  `json:"caption,omitempty"`
	From    *tgUser `json:"from,omitempty"`
}
type file struct {
	// Duration is the length in seconds of a voice or audio message.
	Duration int    `json:"duration"`
	ID       string `json:"file_id"`
	Size     int64  `json:"file_size"`
	Name     string `json:"file_name"`
	MIME     string `json:"mime_type"`
}
type message struct {
	ID                int64          `json:"message_id"`
	Chat              chat           `json:"chat"`
	Text              string         `json:"text"`
	Caption           string         `json:"caption"`
	Voice             *file          `json:"voice"`
	Audio             *file          `json:"audio"`
	Photo             []file         `json:"photo"`
	Document          *file          `json:"document"`
	Location          *location      `json:"location,omitempty"`
	ReplyTo           *replyMessage  `json:"reply_to_message,omitempty"`
	ForwardOrigin     *forwardOrigin `json:"forward_origin,omitempty"`
	ForwardFrom       *tgUser        `json:"forward_from,omitempty"`
	ForwardSenderName string         `json:"forward_sender_name,omitempty"`
}
type callback struct {
	ID   string `json:"id"`
	From struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Message *message `json:"message"`
	Data    string   `json:"data"`
}
type update struct {
	ID       int64     `json:"update_id"`
	Message  *message  `json:"message"`
	Callback *callback `json:"callback_query"`
}
type button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}
type keyboard struct {
	Rows [][]button `json:"inline_keyboard"`
}
type botCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

func (a botAPI) send(ctx context.Context, token, chatID, text string, rows [][]button) (int64, error) {
	in := map[string]any{"chat_id": chatID, "text": text, "link_preview_options": map[string]bool{"is_disabled": true}}
	if len(rows) > 0 {
		in["reply_markup"] = keyboard{Rows: rows}
	}
	var sent message
	err := a.call(ctx, token, "sendMessage", in, &sent)
	return sent.ID, err
}

func (a botAPI) sendHTML(ctx context.Context, token, chatID, htmlText string, rows [][]button) (int64, error) {
	in := map[string]any{
		"chat_id":              chatID,
		"text":                 htmlText,
		"parse_mode":           "HTML",
		"link_preview_options": map[string]bool{"is_disabled": true},
	}
	if len(rows) > 0 {
		in["reply_markup"] = keyboard{Rows: rows}
	}
	var sent message
	if err := a.call(ctx, token, "sendMessage", in, &sent); err == nil {
		return sent.ID, nil
	}
	// Fallback to plain text if Telegram rejects HTML entities or markup.
	return a.send(ctx, token, chatID, stripBasicHTMLTags(htmlText), rows)
}

func (a botAPI) editMessage(ctx context.Context, token, chatID string, messageID int64, text, parseMode string, rows [][]button) error {
	in := map[string]any{
		"chat_id":              chatID,
		"message_id":           messageID,
		"text":                 text,
		"link_preview_options": map[string]bool{"is_disabled": true},
	}
	if parseMode != "" {
		in["parse_mode"] = parseMode
	}
	if rows != nil {
		in["reply_markup"] = keyboard{Rows: rows}
	}
	return a.call(ctx, token, "editMessageText", in, nil)
}

func (a botAPI) editReplyMarkup(ctx context.Context, token, chatID string, messageID int64, rows [][]button) error {
	if rows == nil {
		rows = [][]button{}
	}
	return a.call(ctx, token, "editMessageReplyMarkup", map[string]any{
		"chat_id":      chatID,
		"message_id":   messageID,
		"reply_markup": keyboard{Rows: rows},
	}, nil)
}

func (a botAPI) sendChatAction(ctx context.Context, token, chatID, action string) error {
	return a.call(ctx, token, "sendChatAction", map[string]any{
		"chat_id": chatID,
		"action":  action,
	}, nil)
}

// startTyping sends a Telegram "typing" indicator immediately and refreshes it
// every 4 seconds until the returned stop function is called. Calling stop
// waits for the background goroutine to finish so callers never leak requests.
func (a botAPI) startTyping(ctx context.Context, token, chatID string) func() {
	if token == "" || chatID == "" {
		return func() {}
	}
	initCtx, initCancel := context.WithTimeout(ctx, 2*time.Second)
	_ = a.sendChatAction(initCtx, token, chatID, "typing")
	initCancel()
	tctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-tctx.Done():
				return
			case <-ticker.C:
				_ = a.sendChatAction(tctx, token, chatID, "typing")
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func (a botAPI) setMyCommands(ctx context.Context, token string, cmds []botCommand) error {
	return a.call(ctx, token, "setMyCommands", map[string]any{"commands": cmds}, nil)
}

func (a botAPI) answer(ctx context.Context, token, id, text string) error {
	return a.call(ctx, token, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": clip(text, 180)}, nil)
}

func stripBasicHTMLTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}
