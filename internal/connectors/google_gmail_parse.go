package connectors

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// GmailAttachmentRef describes a downloadable Gmail MIME attachment part.
type GmailAttachmentRef struct {
	MessageID    string `json:"messageId"`
	AttachmentID string `json:"attachmentId"`
	Filename     string `json:"filename"`
	MimeType     string `json:"mimeType"`
	Size         int    `json:"size"`
}

type gmailMessagePart struct {
	MimeType string `json:"mimeType"`
	Filename string `json:"filename"`
	Headers  []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"headers"`
	Body struct {
		AttachmentID string `json:"attachmentId"`
		Size         int    `json:"size"`
		Data         string `json:"data"`
	} `json:"body"`
	Parts []gmailMessagePart `json:"parts"`
}

type gmailMessageResp struct {
	LabelIDs     []string         `json:"labelIds"`
	ID           string           `json:"id"`
	ThreadID     string           `json:"threadId"`
	Snippet      string           `json:"snippet"`
	InternalDate string           `json:"internalDate"`
	Payload      gmailMessagePart `json:"payload"`
}

// FetchGmailAttachment downloads a single Gmail attachment payload (bounded to MaxGmailAttachmentBytes).
func (m *GoogleGmailManager) FetchGmailAttachment(ctx context.Context, accessToken, msgID, attachmentID string) ([]byte, error) {
	if strings.TrimSpace(msgID) == "" || strings.TrimSpace(attachmentID) == "" {
		return nil, errors.New("gmail_attachment_invalid_id")
	}
	attURL := fmt.Sprintf("%s/gmail/v1/users/me/messages/%s/attachments/%s",
		m.gmailBase(), url.PathEscape(msgID), url.PathEscape(attachmentID))
	// Base64 expands raw bytes by ~4/3, so cap JSON response around 21 MiB.
	body, status, err := m.doGoogleGetWithRetry(ctx, accessToken, attURL, 21<<20)
	if err != nil {
		if status > 0 {
			return nil, fmt.Errorf("gmail_attachment_failed: status=%d", status)
		}
		return nil, err
	}
	var payload struct {
		Size int    `json:"size"`
		Data string `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if payload.Data == "" {
		return nil, errors.New("gmail_attachment_empty")
	}
	raw, err := decodeGmailBase64Bytes(payload.Data)
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxGmailAttachmentBytes {
		return nil, fmt.Errorf("gmail_attachment_too_large: %d bytes", len(raw))
	}
	return raw, nil
}

// IsSupportedGmailAttachment returns true when the attachment can be parsed into memories
// (PDF, images, audio, calendar ICS, or plain/markdown/CSV documents).
func IsSupportedGmailAttachment(filename, mimeType string) bool {
	mt := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	switch {
	case mt == "application/pdf" || ext == ".pdf":
		return true
	case strings.HasPrefix(mt, "image/") || ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".webp" || ext == ".gif":
		return true
	case strings.HasPrefix(mt, "audio/") || ext == ".mp3" || ext == ".wav" || ext == ".m4a" || ext == ".ogg" || ext == ".webm" || ext == ".aac" || ext == ".flac":
		return true
	case mt == "text/calendar" || ext == ".ics":
		return true
	case mt == "text/plain" || mt == "text/markdown" || mt == "text/csv" || ext == ".txt" || ext == ".md" || ext == ".csv":
		return true
	default:
		return false
	}
}

func cleanSubjectForEpisode(subject string) string {
	s := strings.TrimSpace(reReplyPrefix.ReplaceAllString(strings.TrimSpace(subject), ""))
	if s == "" {
		return strings.TrimSpace(subject)
	}
	return s
}

func gmailRespToParsed(gm gmailMessageResp) (ParsedEmail, Record) {
	parsed, rec, _ := gmailRespToParsedWithAccount(gm, "")
	return parsed, rec
}

func gmailRespToParsedWithAccount(gm gmailMessageResp, accountEmail string) (ParsedEmail, Record, []GmailAttachmentRef) {
	parsed, rec, atts, _ := gmailRespToParsedWithAccountChecked(gm, accountEmail, false)
	return parsed, rec, atts
}

func gmailRespToParsedWithAccountChecked(gm gmailMessageResp, accountEmail string, fullBackfill bool) (ParsedEmail, Record, []GmailAttachmentRef, bool) {
	header := func(name string) string {
		for _, h := range gm.Payload.Headers {
			if strings.EqualFold(h.Name, name) {
				return strings.TrimSpace(h.Value)
			}
		}
		return ""
	}
	subject := header("Subject")
	if subject == "" {
		subject = "(无主题邮件)"
	}
	from := header("From")
	to := header("To")

	var sentAt time.Time
	if rawDate := header("Date"); rawDate != "" {
		if parsedDate, err := mail.ParseDate(rawDate); err == nil {
			sentAt = parsedDate.UTC()
		}
	}
	if sentAt.IsZero() {
		if ms, err := strconv.ParseInt(strings.TrimSpace(gm.InternalDate), 10, 64); err == nil && ms > 0 {
			sentAt = time.UnixMilli(ms).UTC()
		}
	}
	if sentAt.IsZero() {
		sentAt = time.Now().UTC()
	}

	var plainParts []string
	var htmlParts []string
	var attachments []string
	var attRefs []GmailAttachmentRef
	var unsupportedAtts []string

	var walk func(part gmailMessagePart)
	walk = func(part gmailMessagePart) {
		if part.Filename != "" {
			attachments = append(attachments, part.Filename)
			if part.Body.AttachmentID != "" {
				if part.Body.Size > MaxGmailAttachmentBytes {
					unsupportedAtts = append(unsupportedAtts, fmt.Sprintf("%s (exceeds 15MB)", part.Filename))
				} else if IsSupportedGmailAttachment(part.Filename, part.MimeType) {
					attRefs = append(attRefs, GmailAttachmentRef{
						MessageID:    gm.ID,
						AttachmentID: part.Body.AttachmentID,
						Filename:     part.Filename,
						MimeType:     part.MimeType,
						Size:         part.Body.Size,
					})
				} else {
					unsupportedAtts = append(unsupportedAtts, part.Filename)
				}
			}
		}
		if part.Body.Data != "" && part.Filename == "" {
			if decoded, err := decodeGmailBase64(part.Body.Data); err == nil {
				trimmed := strings.TrimSpace(decoded)
				if trimmed != "" {
					switch strings.ToLower(strings.TrimSpace(strings.Split(part.MimeType, ";")[0])) {
					case "text/plain", "":
						plainParts = append(plainParts, trimmed)
					case "text/html":
						htmlParts = append(htmlParts, cleanEmailHTML(trimmed))
					}
				}
			}
		}
		for _, child := range part.Parts {
			walk(child)
		}
	}
	walk(gm.Payload)

	bodyText := chooseEmailBody(strings.Join(plainParts, "\n\n"), strings.Join(htmlParts, "\n\n"))
	if bodyText == "" {
		bodyText = strings.TrimSpace(gm.Snippet)
	}
	if bodyText == "" {
		bodyText = "[邮件正文为空]"
	}
	bodyText = CleanEmailBodyURLs(bodyText)
	if r := []rune(bodyText); len(r) > 12000 {
		bodyText = string(r[:12000]) + "\n…(已截断)"
	}

	parsed := ParsedEmail{
		MessageID:   gm.ID,
		ThreadID:    gm.ThreadID,
		From:        from,
		To:          to,
		Subject:     subject,
		Date:        sentAt,
		BodyText:    bodyText,
		Attachments: attachments,
	}

	var formatted strings.Builder
	fmt.Fprintf(&formatted, "主题：%s\n发件人：%s\n", subject, from)
	if to != "" {
		fmt.Fprintf(&formatted, "收件人：%s\n", to)
	}
	fmt.Fprintf(&formatted, "时间：%s\n", sentAt.Format(time.RFC3339))
	if len(attachments) > 0 {
		fmt.Fprintf(&formatted, "附件：%s\n", strings.Join(attachments, ", "))
	}
	formatted.WriteString("\n")
	formatted.WriteString(bodyText)

	convID := ""
	episodeKey := ""
	if strings.TrimSpace(gm.ThreadID) != "" {
		convID = "gmail-thread:" + gm.ThreadID
		episodeKey = convID
	}
	headers := mailHeaders(header)
	for _, label := range gm.LabelIDs {
		if label == "SENT" || label == "DRAFT" {
			headers.Sent = true
		}
	}
	rec := Record{
		Mail:               headers,
		ID:                 "gmail:" + gm.ID,
		Title:              subject,
		Text:               formatted.String(),
		MediaType:          "message/rfc822",
		ExpressedAt:        &sentAt,
		ConversationID:     convID,
		Role:               "email",
		Branch:             strings.TrimSpace(accountEmail),
		EpisodeKey:         episodeKey,
		EpisodeTitle:       cleanSubjectForEpisode(subject),
		MissingAttachments: unsupportedAtts,
	}
	value := ClassifyEmailValue(parsed, EmailSignals{
		Labels: gm.LabelIDs, ListUnsubscribe: header("List-Unsubscribe"), Precedence: header("Precedence"),
		InReplyTo: header("In-Reply-To"), References: header("References"),
	})
	if fullBackfill {
		return parsed, rec, attRefs, value == EmailBulkNoise
	}
	social := IsAutomatedSocialNoise(from, subject, header("Auto-Submitted"), header("Precedence"), header("List-Id"))
	return parsed, rec, attRefs, social && value != EmailHighValue
}

func decodeGmailBase64Bytes(data string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(data); err == nil {
		return b, nil
	}
	if b, err := base64.URLEncoding.DecodeString(data); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(data)
}

func decodeGmailBase64(data string) (string, error) {
	b, err := decodeGmailBase64Bytes(data)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ClassifyGmailAttachment selects the ingestion path and normalizes the media type.
// Some downloadable parts have no supported ingestion path.
func ClassifyGmailAttachment(filename, mimeType string) (kind string, normalizedMime string) {
	mt := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	switch {
	case mt == "text/calendar" || ext == ".ics":
		return "ics", "text/calendar"
	case mt == "application/pdf" || ext == ".pdf":
		return "binary", "application/pdf"
	case mt == "image/png" || ext == ".png":
		return "binary", "image/png"
	case mt == "image/jpeg" || mt == "image/jpg" || ext == ".jpg" || ext == ".jpeg":
		return "binary", "image/jpeg"
	case mt == "image/webp" || ext == ".webp":
		return "binary", "image/webp"
	case mt == "image/tiff" || ext == ".tif" || ext == ".tiff":
		return "binary", "image/tiff"
	case mt == "audio/mpeg" || ext == ".mp3":
		return "binary", "audio/mpeg"
	case mt == "audio/wav" || mt == "audio/x-wav" || ext == ".wav":
		return "binary", "audio/wav"
	case mt == "audio/mp4" || mt == "audio/x-m4a" || mt == "audio/m4a" || ext == ".m4a":
		return "binary", "audio/mp4"
	case mt == "audio/ogg" || ext == ".ogg":
		return "binary", "audio/ogg"
	case mt == "text/plain" || mt == "text/markdown" || mt == "text/csv" || ext == ".txt" || ext == ".md" || ext == ".csv":
		if mt == "" || mt == "application/octet-stream" {
			mt = "text/plain"
		}
		return "text", mt
	default:
		return "skip", mt
	}
}
