package butler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
)

const (
	Stage                = "memory.butler"
	HourlyCalls          = 10
	Interval             = 30 * time.Minute
	Window               = 14 * 24 * time.Hour
	ignoreThreshold      = 3
	maxDraftPreviewRunes = 8000
)

type SenderOutcome struct {
	From, State string
}

type Candidate struct {
	Ref                                              memory.Ref
	SourceID                                         string
	SourceVersion                                    int
	DeadlineID, Subject, Text, Account, Conversation string
	Headers                                          connectors.MailHeaders
	Due                                              *time.Time
}

type PatrolStore interface {
	ReadRewrite(context.Context, worker.Job, string) (Action, error)
	FinishRewrite(context.Context, worker.Job, Key, Action) error
	ButlerOwners(context.Context) ([]memory.ID, error)
	ButlerInputs(context.Context, memory.ID, time.Time, time.Time, time.Time, memory.ID) ([]Candidate, error)
	// Return the latest outcomes per From header in chronological order.
	ButlerSenderOutcomes(context.Context, memory.ID, int) ([]SenderOutcome, error)
	QueueButler(context.Context, memory.ID, []Candidate) (int, error)
	FinishButler(context.Context, worker.Job, *Action) error
}

type Generator interface {
	GenerateForJob(context.Context, worker.Job, string, prompts.Definition, string, json.RawMessage, []memory.Ref) (json.RawMessage, string, error)
}

type Patrol struct {
	Store     PatrolStore
	Generator Generator
	Now       func() time.Time
}

var (
	billSignal      = regexp.MustCompile(`(?i)\b(bill(ing)?|invoices?|renew(al|s|ing)?|subscriptions?|expiry|expir(es?|ed|ing|ation)|quotas?|domain renewal|certificate renewal|usage alert|low balance|payment due|auto-renew|credits? (low|remaining)|usage limit)\b|续费|到期|过期|账单|扣款|配额|额度|欠费|订阅|发票`)
	inquiry         = regexp.MustCompile(`(?i)\?|？|\b(please|request|proposal|contract|partnership|partner|collaboration|quotation|quote|inquiries|inquiry|follow[ -]?up|confirm|feedback|urgent|approval|action required|meeting)\b|合作|确认|请|咨询|跟进|合同|报价|回复`)
	automated       = regexp.MustCompile(`(?i)no[ ._-]?reply|do[ ._-]?not[ ._-]?reply|mailer-daemon|notifications?@|newsletter|digest@|marketing@|unsubscribe|manage preferences|view in browser|退订|取消订阅`)
	automatedSender = regexp.MustCompile(`(?i)^(failed-?payments?|billing|invoices?|payments?|statements?|accounts?|receipts?|alerts?|subscriptions?|renewals?|auto-?confirm)@`)
	billSubject     = regexp.MustCompile(`(?i)\b(payment\b.*\b(unsuccessful|failed|declined|overdue)\b|low balance\b|action required:.*\b(payment|billing|subscription)\b|past due\b|invoice #)`)
	msgID           = regexp.MustCompile(`^<[^<>\s@]+@[^<>\s@]+>$`)
)

func (c Candidate) StageName() string {
	if c.Due != nil {
		return fmt.Sprintf("%s:%s:%d", Stage, c.DeadlineID, c.Due.Unix())
	}
	return Stage + ":mail"
}

// Only read the leading envelope of an older import. Quoted headers in
// the message body must never override the transport recipients.
func (c Candidate) envelope() connectors.MailHeaders {
	h := c.Headers
	if h.From != "" && h.To != "" && h.Cc != "" {
		return h
	}
	for line := range strings.SplitSeq(c.Text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		key, value, ok := strings.Cut(strings.Replace(line, "：", ":", 1), ":")
		if !ok {
			break
		}
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "发件人", "from":
			if h.From == "" {
				h.From = value
			}
		case "收件人", "to":
			if h.To == "" {
				h.To = value
			}
		case "抄送", "cc":
			if h.Cc == "" {
				h.Cc = value
			}
		}
	}
	return h
}

func recipientAddresses(header string) map[string]bool {
	found := map[string]bool{}
	if list, err := mail.ParseAddressList(header); err == nil {
		for _, addr := range list {
			found[strings.ToLower(addr.Address)] = true
		}
		return found
	}
	// Some imports use semicolons or contain a malformed display name.
	for _, part := range strings.FieldsFunc(header, func(r rune) bool { return r == ',' || r == ';' }) {
		addr := senderAddress(strings.TrimSpace(part))
		if addr == "" {
			if _, rest, ok := strings.Cut(part, "<"); ok {
				candidate, _, _ := strings.Cut(rest, ">")
				addr = senderAddress(strings.TrimSpace(candidate))
			} else if fields := strings.Fields(part); len(fields) > 1 {
				// A display name without angle brackets is not RFC 5322.
				addr = senderAddress(fields[len(fields)-1])
			}
		}
		if addr != "" {
			found[addr] = true
		}
	}
	return found
}

func (c Candidate) classify() (Action, bool) {
	a := Action{SourceID: c.SourceID, SourceVersion: c.SourceVersion, DeadlineID: c.DeadlineID, Subject: strings.Join(strings.Fields(c.Subject), " "), Due: c.Due, AccountEmail: c.Account, From: c.Headers.From}
	if a.Subject == "" || c.Headers.Sent {
		return Action{}, false
	}
	if r := []rune(a.Subject); len(r) > 400 {
		a.Subject = string(r[:400])
	}
	a.DedupKey = "mail:" + c.SourceID
	if c.DeadlineID != "" {
		if c.Due == nil || !billSignal.MatchString(c.Subject+" "+c.Text) {
			return Action{}, false
		}
		a.Kind = Bill
		a.DedupKey = c.StageName()
		return a, true
	}
	h := c.envelope()
	a.From = h.From
	addr, err := mail.ParseAddress(a.From)
	if err == nil && strings.EqualFold(addr.Address, c.Account) {
		return Action{}, false
	}
	bulk := c.Headers.Bulk || (err == nil && automatedSender.MatchString(addr.Address)) || automated.MatchString(a.From+" "+c.Subject+" "+c.Text)
	text := a.Subject + " " + c.Text
	reply := !bulk && err == nil && inquiry.MatchString(text)
	if owner := strings.ToLower(strings.TrimSpace(c.Account)); reply && owner != "" {
		to := recipientAddresses(h.To)
		if !to[owner] && (len(to) > 0 || recipientAddresses(h.Cc)[owner]) {
			reply = false
		}
	}
	if billSubject.MatchString(a.Subject) || (!reply && billSignal.MatchString(text)) {
		a.Kind = Bill
		return a, true
	}
	if !reply || len(addr.Address) > 254 {
		return Action{}, false
	}
	a.Kind = Email
	a.Recipient = addr.Address
	if _, id, ok := strings.Cut(c.Conversation, "gmail-thread:"); ok {
		a.ThreadID = id
	}
	if len(c.Headers.MessageID) <= 900 && msgID.MatchString(c.Headers.MessageID) {
		a.InReplyTo = c.Headers.MessageID
		for _, id := range strings.Fields(c.Headers.References) {
			if msgID.MatchString(id) && id != a.InReplyTo && len(a.References)+len(id)+len(a.InReplyTo) < 960 {
				a.References = strings.TrimSpace(a.References + " " + id)
			}
		}
	}
	return a, true
}

func (p Patrol) inputs(ctx context.Context, owner, id memory.ID) ([]Candidate, error) {
	now := p.Now()
	return p.Store.ButlerInputs(ctx, owner, now.Add(-Window), now, now.Add(Window), id)
}

// ScheduleAll runs the worker patrol for each workspace owner.
func (p Patrol) ScheduleAll(ctx context.Context) (int, error) {
	owners, err := p.Store.ButlerOwners(ctx)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, owner := range owners {
		if !owner.Valid() {
			continue
		}
		n, err := p.Schedule(ctx, memory.Scope{OwnerID: owner, PrincipalID: "worker", IsOwner: true})
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

func senderAddress(from string) string {
	addr, err := mail.ParseAddress(from)
	if err != nil {
		return ""
	}
	return strings.ToLower(addr.Address)
}

func (p Patrol) consecutiveIgnores(ctx context.Context, owner memory.ID) (map[string]int, error) {
	outcomes, err := p.Store.ButlerSenderOutcomes(ctx, owner, ignoreThreshold)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int)
	for _, outcome := range outcomes {
		address := senderAddress(outcome.From)
		if address == "" {
			continue
		}
		if outcome.State == Ignored {
			counts[address]++
		} else {
			delete(counts, address)
		}
	}
	return counts, nil
}

func (p Patrol) Schedule(ctx context.Context, scope memory.Scope) (int, error) {
	if !scope.IsOwner || !scope.Valid() {
		return 0, memory.ErrForbidden
	}
	inputs, err := p.inputs(ctx, scope.OwnerID, "")
	if err != nil {
		return 0, err
	}
	selected := []Candidate{}
	seen := map[string]bool{}
	var ignores map[string]int
	for _, c := range inputs {
		a, ok := c.classify()
		if !ok {
			continue
		}
		if c.SourceID != "" && seen[c.SourceID] {
			continue
		}
		if c.DeadlineID == "" && a.From != "" {
			if ignores == nil {
				ignores, err = p.consecutiveIgnores(ctx, scope.OwnerID)
				if err != nil {
					return 0, err
				}
			}
			if ignores[senderAddress(a.From)] >= ignoreThreshold {
				continue
			}
		}
		seen[c.SourceID] = true
		selected = append(selected, c)
	}
	return p.Store.QueueButler(ctx, scope.OwnerID, selected)
}

type proposal struct {
	Relevant  *bool   `json:"relevant"`
	Rationale string  `json:"rationale"`
	Draft     *string `json:"draftBody"`
	Due       string  `json:"expiresOrDueAt"`
}

func proposalJSON(output string) []byte {
	output = strings.TrimSpace(output)
	if body, ok := strings.CutPrefix(output, "```"); ok {
		if body, ok = strings.CutSuffix(body, "```"); ok {
			output = strings.TrimSpace(body)
			if len(output) >= 4 && strings.EqualFold(output[:4], "json") {
				output = strings.TrimSpace(output[4:])
			}
		}
	}
	return []byte(output)
}

func (p Patrol) Process(ctx context.Context, job worker.Job) error {
	if id, ok := strings.CutPrefix(job.Stage, Stage+":rewrite:"); ok {
		return p.rewrite(ctx, job, id)
	}
	inputs, err := p.inputs(ctx, job.OwnerID, job.Record.ID)
	if err != nil {
		return err
	}
	for _, c := range inputs {
		if c.Ref != job.Record || c.StageName() != job.Stage {
			continue
		}
		a, ok := c.classify()
		if !ok {
			break
		}
		refs := []memory.Ref{c.Ref}
		if c.SourceID != "" && c.SourceID != string(c.Ref.ID) {
			refs = append(refs, memory.Ref{ID: memory.ID(c.SourceID), Kind: memory.SourceKind, Version: c.SourceVersion})
		}
		now := p.Now().UTC()
		h := c.envelope()
		body := []rune(c.Text)
		n := min(len(body), maxDraftPreviewRunes)
		input, err := json.Marshal(map[string]any{
			"kind":       a.Kind,
			"subject":    a.Subject,
			"sender":     a.From,
			"ownerEmail": c.Account,
			"to":         h.To,
			"cc":         h.Cc,
			"text":       string(body[:n]),
			"truncated":  len(body) > n,
			"omitted":    len(body) - n,
			"due":        a.Due,
			"now":        now,
		})
		if err != nil {
			return err
		}
		_, output, err := p.Generator.GenerateForJob(ctx, job, "butler", prompts.Must("butler-draft"), "", input, refs)
		if err != nil {
			return err
		}
		var out proposal
		invalid := &worker.JobError{Code: "butler_output_invalid"}
		if json.Unmarshal(proposalJSON(output), &out) != nil || out.Relevant == nil {
			return invalid
		}
		if !*out.Relevant {
			break
		}
		a.Rationale = strings.TrimSpace(out.Rationale)
		if a.Rationale == "" || strings.ContainsRune(a.Rationale, 0) {
			return invalid
		}
		if a.Kind == Email {
			switch {
			case out.Draft == nil:
				return invalid
			case validBody(*out.Draft):
				a.Body = strings.TrimSpace(*out.Draft)
			case strings.TrimSpace(*out.Draft) == "" && billSignal.MatchString(a.Subject+" "+c.Text):
				// An alert has no reply target and must pass the same due window as a direct bill.
				a.Kind = Bill
				a.Recipient, a.ThreadID, a.InReplyTo, a.References, a.Body = "", "", "", "", ""
			default:
				return invalid
			}
		}
		if a.Due == nil && out.Due != "" {
			due, err := time.Parse(time.RFC3339, out.Due)
			if err != nil {
				return invalid
			}
			if a.Kind == Bill && (due.Before(now) || due.After(now.Add(Window))) {
				break
			}
			a.Due = &due
		}
		a.ID, a.State, a.Revision, a.Token = string(memory.NewID()), Awaiting, 1, newToken()
		return p.Store.FinishButler(ctx, job, &a)
	}
	return p.Store.FinishButler(ctx, job, nil)
}

func (a Action) RewriteStage() string {
	return fmt.Sprintf("%s:rewrite:%s:%d", Stage, a.ID, a.Revision)
}

func (p Patrol) rewrite(ctx context.Context, job worker.Job, suffix string) error {
	id, _, _ := strings.Cut(suffix, ":")
	if !memory.ID(id).Valid() {
		return memory.ErrInvalid
	}
	a, err := p.Store.ReadRewrite(ctx, job, id)
	if err != nil {
		return err
	}
	if a.State != Draft || a.RewriteStage() != job.Stage || a.Rewrite == "" {
		return p.Store.FinishButler(ctx, job, nil)
	}
	input, err := json.Marshal(map[string]string{"kind": a.Kind, "subject": a.Subject, "draftBody": a.Body, "revisionRequest": a.Rewrite})
	if err != nil {
		return err
	}
	_, output, err := p.Generator.GenerateForJob(ctx, job, "butler", prompts.Must("butler-draft"), "", input, []memory.Ref{job.Record})
	if err != nil {
		return err
	}
	var out proposal
	if json.Unmarshal(proposalJSON(output), &out) != nil || out.Draft == nil || !validBody(*out.Draft) {
		if job.Attempts < 2 {
			return &worker.JobError{Code: "butler_output_invalid", Retry: true}
		}
		a.LastError = "butler_output_invalid"
	} else {
		a.Body = strings.TrimSpace(*out.Draft)
		a.Rewrite, a.LastError = "", ""
	}
	expected := a.Key()
	a.State, a.Token = Awaiting, newToken()
	return p.Store.FinishRewrite(ctx, job, expected, a)
}
