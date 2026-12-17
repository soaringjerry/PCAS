// Package butler owns patrol selection, review and the one-shot send protocol.
package butler

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
)

var ErrVaultOutboundBlocked = errors.New("vault_outbound_blocked")

const (
	Email     = "email_reply_draft"
	Bill      = "bill_expiry_alert"
	Partner   = "partner_followup"
	Draft     = "draft"
	Awaiting  = "awaiting_approval"
	Approved  = "approved"
	Sending   = "sending"
	Sent      = "sent"
	Failed    = "failed"
	Uncertain = "uncertain"
	Ignored   = "ignored"
)

type Action struct {
	ID            string     `json:"id"`
	Kind          string     `json:"kind"`
	State         string     `json:"state"`
	Revision      int        `json:"revision"`
	Token         string     `json:"callbackToken"`
	DedupKey      string     `json:"dedupKey"`
	SourceID      string     `json:"sourceId,omitempty"`
	SourceVersion int        `json:"sourceVersion,omitempty"`
	DeadlineID    string     `json:"deadlineId,omitempty"`
	AccountEmail  string     `json:"accountEmail,omitempty"`
	From          string     `json:"from,omitempty"`
	Recipient     string     `json:"recipient,omitempty"`
	Subject       string     `json:"subject"`
	ThreadID      string     `json:"threadId,omitempty"`
	InReplyTo     string     `json:"inReplyToMessageId,omitempty"`
	References    string     `json:"referencesHeader,omitempty"`
	Rewrite       string     `json:"-"`
	Body          string     `json:"draftBody,omitempty"`
	Rationale     string     `json:"rationale"`
	Due           *time.Time `json:"expiresOrDueAt,omitempty"`
	SentID        string     `json:"sentMessageId,omitempty"`
	LastError     string     `json:"lastError,omitempty"`
	ChatID        string     `json:"-"`
	MessageID     int64      `json:"-"`
	EditPrompt    int64      `json:"-"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	ApprovedAt    *time.Time `json:"approvedAt,omitempty"`
	ExecutedAt    *time.Time `json:"executedAt,omitempty"`
}

func newToken() string {
	var b [24]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// Key binds web requests to a revision and Telegram requests to the card or
// the bot's persisted edit prompt. Every revision has its own random token.
type Key struct {
	ID, Token, ChatID     string
	Revision              int
	MessageID, EditPrompt int64
}

type Mutation func(*Action) (*workspace.Item, error)

type ReviewStore interface {
	PendingButler(context.Context, memory.Scope) ([]Action, error)
	ChangeButler(context.Context, memory.Scope, Key, Mutation) (Action, error)
	ListButler(context.Context, memory.Scope) ([]Action, error)
}
type Sender interface {
	Status(string, string) (connectors.SenderStatus, error)
	SendReply(context.Context, string, string, connectors.GmailReply) (string, error)
}
type Review struct {
	Store  ReviewStore
	Sender Sender
}

func (a Action) Matches(k Key) bool {
	if k.ChatID != "" {
		if k.ChatID != a.ChatID {
			return false
		}
		if k.EditPrompt > 0 {
			return k.EditPrompt == a.EditPrompt
		}
		if k.MessageID <= 0 || k.MessageID != a.MessageID {
			return false
		}
	} else if k.ID != a.ID || k.Revision != a.Revision {
		return false
	}
	return k.Token != "" && k.Token == a.Token
}

func (a Action) Key() Key { return Key{ID: a.ID, Revision: a.Revision, Token: a.Token} }

func (a Action) replyable() bool {
	return (a.Kind == Email || a.Kind == Partner) && a.Recipient != "" && a.Body != ""
}

// Bind records a delivered card or an edit prompt only while that version is current.
func (r Review) Bind(ctx context.Context, scope memory.Scope, k Key, chat string, id int64, prompt bool) error {
	_, err := r.Store.ChangeButler(ctx, scope, k, func(a *Action) (*workspace.Item, error) {
		if !a.Matches(k) || a.State != Awaiting || chat == "" || id <= 0 {
			return nil, memory.ErrConflict
		}
		if prompt {
			if !a.replyable() || a.ChatID != chat {
				return nil, memory.ErrConflict
			}
			a.EditPrompt = id
		} else {
			a.ChatID = chat
			a.MessageID = id
		}
		return nil, nil
	})
	return err
}

func validBody(body string) bool {
	return strings.TrimSpace(body) != "" && utf8.RuneCountInString(body) <= 1200 && !strings.ContainsRune(body, 0)
}

func (r Review) Act(ctx context.Context, scope memory.Scope, k Key, op, body string) (Action, error) {
	if !scope.Valid() || !scope.IsOwner {
		return Action{}, memory.ErrForbidden
	}
	if k.EditPrompt != 0 && op != "ed" && op != "rewrite" {
		return Action{}, memory.ErrInvalid
	}
	var sender string
	if op == "ok" && r.Sender != nil {
		status, err := r.Sender.Status(string(scope.OwnerID), "")
		if err == nil && status.Connected {
			sender = status.Email
		}
	}
	a, err := r.Store.ChangeButler(ctx, scope, k, func(a *Action) (*workspace.Item, error) {
		if !a.Matches(k) || (a.State != Awaiting && !(a.State == Draft && (op == "ed" || op == "ig"))) {
			return nil, memory.ErrConflict
		}
		now := time.Now()
		switch op {
		case "ig":
			a.Rewrite = ""
			a.State = Ignored
			a.ExecutedAt = &now
		case "ed", "rewrite":
			if !a.replyable() || !validBody(body) {
				return nil, memory.ErrInvalid
			}
			a.Revision++
			a.Token, a.State, a.Rewrite = newToken(), Awaiting, ""
			if op == "rewrite" {
				if a.SourceID == "" {
					return nil, memory.ErrInvalid
				}
				a.State, a.Rewrite = Draft, strings.TrimSpace(body)
			} else {
				a.Body = strings.TrimSpace(body)
			}
			a.ChatID, a.MessageID, a.EditPrompt = "", 0, 0
			a.LastError = ""
		case "td", "done":
			if a.Kind != Bill {
				return nil, memory.ErrInvalid
			}
			a.State, a.ApprovedAt, a.ExecutedAt = Approved, &now, &now
			if op == "td" {
				item := workspace.NewItem("task", a.Subject)
				item.Notes = a.Rationale
				if a.Due != nil {
					item.Due = a.Due.Format(time.RFC3339)
				}
				if a.SourceID != "" {
					item.Sources = append(item.Sources, workspace.SourceRef{SourceID: a.SourceID, Version: a.SourceVersion, Label: a.Subject, At: item.CreatedAt})
				}
				return &item, nil
			}
		case "ok":
			if !a.replyable() {
				return nil, memory.ErrInvalid
			}
			if _, drawer, _ := memorypolicy.ScoreSensitivity(memorypolicy.SensitivityInput{Title: a.Subject, Text: a.Body}); drawer == memorypolicy.DrawerVault {
				return nil, ErrVaultOutboundBlocked
			}
			if sender == "" {
				return nil, connectors.ErrGoogleNotConnected
			}
			a.State, a.ApprovedAt = Approved, &now
		default:
			return nil, memory.ErrInvalid
		}
		return nil, nil
	})
	if err != nil || op != "ok" {
		return a, err
	}
	// Only this successful approver may claim the submission. Never resume a
	// sending row, even after a process crash or a lost commit response.
	a, err = r.Store.ChangeButler(ctx, scope, k, func(a *Action) (*workspace.Item, error) {
		if !a.Matches(k) || a.State != Approved || !a.replyable() {
			return nil, memory.ErrConflict
		}
		a.State = Sending
		return nil, nil
	})
	if err != nil {
		return a, err
	}
	id, sendErr := r.Sender.SendReply(ctx, string(scope.OwnerID), sender, connectors.GmailReply{
		AccountEmail: a.AccountEmail, Recipient: a.Recipient, Subject: a.Subject,
		ThreadID: a.ThreadID, InReplyTo: a.InReplyTo, References: a.References, Body: a.Body,
	})
	if sendErr == nil && id == "" {
		sendErr = connectors.ErrSendUncertain
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	result, err := r.Store.ChangeButler(finish, scope, k, func(a *Action) (*workspace.Item, error) {
		if !a.Matches(k) || a.State != Sending {
			return nil, memory.ErrConflict
		}
		now := time.Now()
		switch {
		case errors.Is(sendErr, connectors.ErrGoogleNotConnected):
			a.State, a.ApprovedAt, a.LastError = Awaiting, nil, "sender_disconnected"
		case errors.Is(sendErr, connectors.ErrSendUncertain) || errors.Is(sendErr, context.DeadlineExceeded) || errors.Is(sendErr, context.Canceled):
			a.State, a.LastError = Uncertain, "send_uncertain"
		case sendErr != nil:
			a.State, a.LastError = Failed, "send_failed"
		default:
			a.State, a.SentID, a.ExecutedAt = Sent, id, &now
		}
		return nil, nil
	})
	if err != nil {
		return a, connectors.ErrSendUncertain
	}
	if result.State == Uncertain {
		return result, connectors.ErrSendUncertain
	}
	return result, sendErr
}

func (r Review) CheckEdit(ctx context.Context, scope memory.Scope, k Key) error {
	_, err := r.Store.ChangeButler(ctx, scope, k, func(a *Action) (*workspace.Item, error) {
		if !a.Matches(k) || a.State != Awaiting || !a.replyable() {
			return nil, memory.ErrConflict
		}
		return nil, nil
	})
	return err
}
