package connectors

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type MailHeaders = memory.MailHeaders

func mailHeaders(get func(string) string) *MailHeaders {
	h := &MailHeaders{
		From: get("From"), To: get("To"), Cc: get("Cc"),
		MessageID: get("Message-ID"), References: get("References"),
		ListID: get("List-ID"), ListUnsubscribe: get("List-Unsubscribe"), Precedence: get("Precedence"),
		AutoSubmitted: get("Auto-Submitted"), InReplyTo: get("In-Reply-To"),
	}
	precedence := strings.ToLower(strings.TrimSpace(h.Precedence))
	h.Bulk = h.ListID != "" || h.ListUnsubscribe != "" || precedence == "bulk" || precedence == "list" || precedence == "junk"
	return h
}

// ParsedEmail is a structured representation of an RFC 5322 email message.
type ParsedEmail struct {
	MessageID   string    `json:"messageId"`
	ThreadID    string    `json:"threadId"`
	From        string    `json:"from"`
	To          string    `json:"to"`
	Subject     string    `json:"subject"`
	Date        time.Time `json:"date"`
	BodyText    string    `json:"bodyText"`
	Attachments []string  `json:"attachments"`
}

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)
var spaceCollapseRe = regexp.MustCompile(`[ \t]+`)
var blankLinesRe = regexp.MustCompile(`\n{3,}`)

// ParseEmail parses a raw RFC 5322 .eml message into a ParsedEmail and canonical Record.
func ParseEmail(data []byte) (ParsedEmail, Record, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		return ParsedEmail{}, Record{}, fmt.Errorf("invalid_email: %w", err)
	}
	dec := new(mime.WordDecoder)
	decodeHeader := func(v string) string {
		if v == "" {
			return ""
		}
		if out, err := dec.DecodeHeader(v); err == nil {
			return strings.TrimSpace(out)
		}
		return strings.TrimSpace(v)
	}

	subject := decodeHeader(msg.Header.Get("Subject"))
	if subject == "" {
		subject = "(无主题邮件)"
	}
	from := decodeHeader(msg.Header.Get("From"))
	to := decodeHeader(msg.Header.Get("To"))
	msgID := strings.Trim(strings.TrimSpace(msg.Header.Get("Message-ID")), "<>")
	if msgID == "" {
		sum := sha256.Sum256(data)
		msgID = "eml-" + hex.EncodeToString(sum[:12])
	}
	threadID := msgID
	if refs := strings.Fields(msg.Header.Get("References")); len(refs) > 0 {
		threadID = strings.Trim(refs[0], "<>")
	} else if inReply := strings.Trim(strings.TrimSpace(msg.Header.Get("In-Reply-To")), "<>"); inReply != "" {
		threadID = inReply
	}

	sentAt := time.Now().UTC()
	if d, err := msg.Header.Date(); err == nil {
		sentAt = d.UTC()
	}

	bodyText, attachments := extractEmailBody(msg.Header, msg.Body, 0)
	bodyText = CleanEmailBodyURLs(strings.TrimSpace(bodyText))
	if bodyText == "" {
		bodyText = "[邮件正文为空]"
	}

	parsed := ParsedEmail{
		MessageID:   msgID,
		ThreadID:    threadID,
		From:        from,
		To:          to,
		Subject:     subject,
		Date:        sentAt,
		BodyText:    bodyText,
		Attachments: attachments,
	}

	var formatted strings.Builder
	fmt.Fprintf(&formatted, "主题：%s\n", parsed.Subject)
	if parsed.From != "" {
		fmt.Fprintf(&formatted, "发件人：%s\n", parsed.From)
	}
	if parsed.To != "" {
		fmt.Fprintf(&formatted, "收件人：%s\n", parsed.To)
	}
	fmt.Fprintf(&formatted, "时间：%s\n", parsed.Date.Format(time.RFC3339))
	if len(parsed.Attachments) > 0 {
		fmt.Fprintf(&formatted, "附件：%s\n", strings.Join(parsed.Attachments, "、"))
	}
	formatted.WriteString("\n")
	formatted.WriteString(parsed.BodyText)

	gaps := []string{}
	for _, att := range parsed.Attachments {
		gaps = append(gaps, fmt.Sprintf("邮件附件《%s》尚未自动下载解析", att))
	}
	rec := Record{
		Mail:               mailHeaders(msg.Header.Get),
		ID:                 "email:" + parsed.MessageID,
		Title:              parsed.Subject,
		Text:               formatted.String(),
		MediaType:          "message/rfc822",
		ExpressedAt:        &sentAt,
		ConversationID:     "email-thread:" + parsed.ThreadID,
		Role:               "email",
		EpisodeKey:         "email-thread:" + parsed.ThreadID,
		EpisodeTitle:       parsed.Subject,
		MissingAttachments: gaps,
	}
	return parsed, rec, nil
}

// Email metadata and CSS must not consume the visible body budget. The
// shared cleaner breaks block tags into lines and separates adjacent cells.
var emailHiddenBlocks = regexp.MustCompile(`(?is)<!--.*?-->|<head\b[^>]*>.*?</head\s*>|<style\b[^>]*>.*?</style\s*>|<script\b[^>]*>.*?</script\s*>`)

func cleanEmailHTML(raw string) string {
	text := stripHTMLClean(emailHiddenBlocks.ReplaceAllString(raw, " "))
	lines := strings.Split(text, "\n")
	out := lines[:0]
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// Prefer plain text unless it looks like a stub or boilerplate receipt.
// Count visible characters so tracking URLs and template whitespace do not win.
func chooseEmailBody(plain, rich string) string {
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return rich
	}
	if rich == "" {
		return plain
	}
	visible := func(text string) int {
		n := 0
		for _, r := range emailRawURLPattern.ReplaceAllString(text, "") {
			if !unicode.IsSpace(r) {
				n++
			}
		}
		return n
	}
	n := visible(plain)
	if n <= 800 {
		m := visible(rich)
		stub := n <= 180 && m >= 3*n && (m-n >= 200 || n <= 40 && m-n >= 40)
		if stub || m >= 2*n && m-n >= 240 {
			return rich
		}
	}
	return plain
}

const maxMIMEDepth = 16

func extractEmailBody(h mail.Header, body io.Reader, depth int) (string, []string) {
	if depth > maxMIMEDepth {
		return "", nil
	}
	ct := h.Get("Content-Type")
	if ct == "" {
		ct = "text/plain; charset=utf-8"
	}
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil {
		raw, _ := io.ReadAll(io.LimitReader(body, 512<<10))
		return decodeTransfer(raw, h.Get("Content-Transfer-Encoding")), nil
	}
	if strings.HasPrefix(mediaType, "multipart/") && params["boundary"] != "" {
		mr := multipart.NewReader(body, params["boundary"])
		var plainParts []string
		var htmlParts []string
		var attachments []string
		for i := 0; i < 64; i++ {
			part, err := mr.NextPart()
			if err != nil {
				break
			}
			fn := part.FileName()
			disp := strings.ToLower(part.Header.Get("Content-Disposition"))
			if fn != "" || strings.HasPrefix(disp, "attachment") {
				if fn == "" {
					fn = "unnamed-attachment"
				}
				attachments = append(attachments, fn)
				_, _ = io.Copy(io.Discard, io.LimitReader(part, 1<<20))
				part.Close()
				continue
			}
			pct := part.Header.Get("Content-Type")
			pmt, pparams, _ := mime.ParseMediaType(pct)
			if strings.HasPrefix(pmt, "multipart/") && pparams["boundary"] != "" {
				sub, subAtt := extractEmailBody(mail.Header(part.Header), part, depth+1)
				if sub != "" {
					plainParts = append(plainParts, sub)
				}
				attachments = append(attachments, subAtt...)
				part.Close()
				continue
			}
			raw, _ := io.ReadAll(io.LimitReader(part, 512<<10))
			part.Close()
			text := decodeTransfer(raw, part.Header.Get("Content-Transfer-Encoding"))
			if strings.HasPrefix(pmt, "text/html") {
				htmlParts = append(htmlParts, cleanEmailHTML(text))
			} else if pmt == "" || strings.HasPrefix(pmt, "text/plain") {
				plainParts = append(plainParts, text)
			}
		}
		return chooseEmailBody(strings.Join(plainParts, "\n\n"), strings.Join(htmlParts, "\n\n")), attachments
	}
	raw, _ := io.ReadAll(io.LimitReader(body, 512<<10))
	text := decodeTransfer(raw, h.Get("Content-Transfer-Encoding"))
	if strings.HasPrefix(mediaType, "text/html") {
		text = cleanEmailHTML(text)
	}
	return text, nil
}

func decodeTransfer(raw []byte, enc string) string {
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "base64":
		cleaned := bytes.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, raw)
		if dec, err := base64.StdEncoding.DecodeString(string(cleaned)); err == nil {
			return string(dec)
		}
	case "quoted-printable":
		if dec, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(raw))); err == nil {
			return string(dec)
		}
	}
	return string(raw)
}

func hasIMAPControl(s string) bool {
	return strings.ContainsAny(s, "\r\n\x00")
}

// syncIMAP connects over TLS to a configured IMAP server (RFC 3501) and pulls
// new messages incrementally by UID cursor. Password lives only in l.Connection.TokenEnv.
func syncIMAP(ctx context.Context, store SyncStore, l Lease) error {
	host, _ := l.Connection.Config["host"].(string)
	username, _ := l.Connection.Config["username"].(string)
	mailbox, _ := l.Connection.Config["mailbox"].(string)
	host = strings.TrimSpace(host)
	username = strings.TrimSpace(username)
	mailbox = strings.TrimSpace(mailbox)
	port := "993"
	if p, ok := l.Connection.Config["port"].(float64); ok && p > 0 && p < 65536 {
		port = strconv.Itoa(int(p))
	} else if ps, ok := l.Connection.Config["port"].(string); ok && strings.TrimSpace(ps) != "" {
		pn, perr := strconv.Atoi(strings.TrimSpace(ps))
		if perr != nil || pn <= 0 || pn >= 65536 {
			return memory.ErrInvalid
		}
		port = strconv.Itoa(pn)
	}
	if host == "" || username == "" || l.Connection.TokenEnv == "" || hasIMAPControl(host) || hasIMAPControl(username) || hasIMAPControl(mailbox) {
		return memory.ErrInvalid
	}
	if mailbox == "" {
		mailbox = "INBOX"
	}
	password := os.Getenv(l.Connection.TokenEnv)
	if password == "" || hasIMAPControl(password) {
		return memory.ErrForbidden
	}

	rawConn, err := safeDialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return memory.ErrUnavailable
	}
	tlsConn := tls.Client(rawConn, &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
	})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = rawConn.Close()
		return memory.ErrUnavailable
	}
	conn := tlsConn
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(45 * time.Second))
	}

	reader := bufio.NewReader(conn)
	if _, err := readIMAPLine(reader); err != nil { // greeting
		return memory.ErrUnavailable
	}
	tagNum := 0
	imapCmd := func(cmd string) ([]string, error) {
		tagNum++
		tag := fmt.Sprintf("A%04d", tagNum)
		if _, err := fmt.Fprintf(conn, "%s %s\r\n", tag, cmd); err != nil {
			return nil, memory.ErrUnavailable
		}
		lines := []string{}
		for {
			line, err := readIMAPLine(reader)
			if err != nil {
				return nil, memory.ErrUnavailable
			}
			line = strings.TrimRight(line, "\r\n")
			if strings.HasPrefix(line, tag+" ") {
				if !strings.HasPrefix(strings.ToUpper(line), tag+" OK") {
					if strings.Contains(strings.ToUpper(line), "AUTH") || strings.Contains(strings.ToUpper(line), "LOGIN") {
						return nil, memory.ErrForbidden
					}
					return nil, memory.ErrUnavailable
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

	if _, err := imapCmd("LOGIN " + quote(username) + " " + quote(password)); err != nil {
		return err
	}
	defer func() {
		if ctx.Err() == nil {
			_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
			_, _ = imapCmd("LOGOUT")
		}
	}()

	if _, err := imapCmd("SELECT " + quote(mailbox)); err != nil {
		return err
	}

	lastUID, _ := strconv.ParseInt(strings.TrimSpace(l.Cursor), 10, 64)
	searchCmd := "UID SEARCH ALL"
	if lastUID > 0 {
		searchCmd = fmt.Sprintf("UID SEARCH UID %d:*", lastUID+1)
	}
	searchLines, err := imapCmd(searchCmd)
	if err != nil {
		return err
	}

	var uids []int64
	for _, line := range searchLines {
		if strings.HasPrefix(strings.ToUpper(line), "* SEARCH") {
			fields := strings.Fields(line)[2:]
			for _, f := range fields {
				if uid, err := strconv.ParseInt(f, 10, 64); err == nil && uid > lastUID {
					uids = append(uids, uid)
				}
			}
		}
	}
	if len(uids) == 0 {
		return store.Finish(ctx, l, Batch{Records: []Record{}, NextCursor: l.Cursor}, "", nil)
	}
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })

	// Cap at 50 emails per poll cycle; HasMore=true immediately continues on next tick.
	hasMore := false
	if len(uids) > 50 {
		uids = uids[:50]
		hasMore = true
	}

	batch, parsedEmails := imapBatch(username, mailbox, lastUID, uids, hasMore, func(uid int64) ([]byte, error) {
		return fetchIMAPMessage(conn, reader, &tagNum, uid)
	})
	if len(batch.Records) > 0 {
		batch, err = Normalize(batch)
		if err != nil {
			return memory.ErrInvalid
		}
	}
	if err := store.Finish(ctx, l, batch, "", nil); err != nil {
		return err
	}
	if propStore, ok := store.(EmailProposalStore); ok && len(parsedEmails) > 0 {
		now := time.Now().UTC()
		for _, em := range parsedEmails {
			prop := AnalyzeEmailForStudio(em, now)
			if prop.Detected {
				_ = propStore.RecordEmailProposal(ctx, l, em, prop)
			}
		}
	}
	return nil
}

func imapBatch(username, mailbox string, lastUID int64, uids []int64, hasMore bool, fetch func(int64) ([]byte, error)) (Batch, []ParsedEmail) {
	batch := Batch{Records: []Record{}, Gaps: []string{}, HasMore: hasMore}
	var parsedEmails []ParsedEmail
	maxUID := lastUID
	advanceCursor := true
	for _, uid := range uids {
		rawMsg, err := fetch(uid)
		if err != nil {
			batch.Gaps = append(batch.Gaps, fmt.Sprintf("IMAP UID %d 拉取失败", uid))
			advanceCursor = false
			continue
		}
		// Even discarded noise must advance the cursor. Never cross a fetch gap.
		if advanceCursor && uid > maxUID {
			maxUID = uid
		}
		parsed, rec, err := ParseEmail(rawMsg)
		if err != nil {
			batch.Gaps = append(batch.Gaps, fmt.Sprintf("IMAP UID %d 格式解析失败", uid))
			continue
		}
		switch strings.ToLower(mailbox) {
		case "sent", "sent items", "sent mail", "[gmail]/sent mail":
			rec.Mail.Sent = true
		}
		if skipSyncedEmail(parsed, rec.Mail, nil) {
			continue
		}
		rec.Branch = username
		batch.Records = append(batch.Records, rec)
		parsedEmails = append(parsedEmails, parsed)
	}
	if maxUID > 0 {
		batch.NextCursor = strconv.FormatInt(maxUID, 10)
	}
	parsedEmails, batch.Records, _ = FoldCIMachineEmails(parsedEmails, batch.Records)
	return batch, parsedEmails
}

// EmailProposalStore is an optional SyncStore extension allowing IMAP connectors
// to emit proactive assignment suggestions when new emails match deliverable cues.
type EmailProposalStore interface {
	RecordEmailProposal(ctx context.Context, l Lease, em ParsedEmail, proposal StudioProposal) error
}

const maxIMAPLineBytes = 64 << 10

func readIMAPLine(r *bufio.Reader) (string, error) {
	var buf []byte
	for {
		part, isPrefix, err := r.ReadLine()
		if err != nil {
			return "", err
		}
		if len(buf)+len(part) > maxIMAPLineBytes {
			return "", memory.ErrInvalid
		}
		buf = append(buf, part...)
		if !isPrefix {
			return string(buf), nil
		}
	}
}

var imapLiteralRe = regexp.MustCompile(`\{(\d+)\}$`)

func fetchIMAPMessage(conn net.Conn, reader *bufio.Reader, tagNum *int, uid int64) ([]byte, error) {
	*tagNum++
	tag := fmt.Sprintf("A%04d", *tagNum)
	if _, err := fmt.Fprintf(conn, "%s UID FETCH %d (BODY.PEEK[])\r\n", tag, uid); err != nil {
		return nil, err
	}
	var payload []byte
	oversized := false
	for {
		line, err := readIMAPLine(reader)
		if err != nil {
			return nil, err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(trimmed, tag+" ") {
			if !strings.HasPrefix(strings.ToUpper(trimmed), tag+" OK") || oversized {
				return nil, memory.ErrUnavailable
			}
			return payload, nil
		}
		if m := imapLiteralRe.FindStringSubmatch(trimmed); len(m) == 2 {
			size, _ := strconv.Atoi(m[1])
			if size > 0 && size <= 8<<20 {
				buf := make([]byte, size)
				if _, err := io.ReadFull(reader, buf); err != nil {
					return nil, err
				}
				if len(payload) == 0 {
					payload = buf
				}
			} else if size > 8<<20 {
				// Drain oversized literal bytes cleanly so IMAP framing never desynchronizes.
				if _, err := io.CopyN(io.Discard, reader, int64(size)); err != nil {
					return nil, err
				}
				oversized = true
			}
		}
	}
}
