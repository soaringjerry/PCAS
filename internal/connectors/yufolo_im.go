package connectors

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ParseYufoloOrTranscript decodes Yufolo continuous transcript JSON or SRT/VTT subtitles
// into speaker-attributed episode records.
func ParseYufoloOrTranscript(name string, data []byte) (Batch, bool, error) {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".srt" || ext == ".vtt" {
		b, err := parseSubtitleTranscript(name, data)
		return b, true, err
	}
	if ext == ".json" {
		var raw map[string]any
		if json.Unmarshal(data, &raw) == nil {
			// Detect Yufolo transcript structure: {session_id / title, segments / utterances: [{speaker, text, start}]}
			if segs, ok := firstSlice(raw, "segments", "utterances", "transcript"); ok {
				b, err := parseYufoloJSON(name, raw, segs)
				return b, true, err
			}
		}
	}
	return Batch{}, false, nil
}

func firstSlice(m map[string]any, keys ...string) ([]any, bool) {
	for _, k := range keys {
		if s, ok := m[k].([]any); ok && len(s) > 0 {
			return s, true
		}
	}
	return nil, false
}

func parseYufoloJSON(name string, raw map[string]any, segs []any) (Batch, error) {
	sessionID := str(raw["session_id"])
	if sessionID == "" {
		sessionID = str(raw["id"])
	}
	if sessionID == "" {
		sum := sha256.Sum256(dataBytes(raw))
		sessionID = "yufolo-" + hex.EncodeToString(sum[:8])
	}
	title := str(raw["title"])
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	}
	baseTime := parseFlexibleTime(raw["started_at"])
	if baseTime == nil {
		baseTime = parseFlexibleTime(raw["created_at"])
	}

	out := Batch{Records: []Record{}, Gaps: []string{}}
	// Group consecutive utterances into crisp ~1500-char turns to keep extraction high-signal and low-cost.
	var chunkLines []string
	chunkIdx := 0
	var chunkStart *time.Time

	flush := func() {
		if len(chunkLines) == 0 {
			return
		}
		chunkIdx++
		text := strings.Join(chunkLines, "\n")
		out.Records = append(out.Records, Record{
			ID:             fmt.Sprintf("yufolo:%s:part-%03d", sessionID, chunkIdx),
			Title:          title,
			Text:           text,
			MediaType:      "text/plain",
			ExpressedAt:    chunkStart,
			ConversationID: "yufolo:" + sessionID,
			Role:           "transcript",
			EpisodeKey:     "yufolo:" + sessionID,
			EpisodeTitle:   title,
		})
		chunkLines = nil
		chunkStart = nil
	}

	for _, item := range segs {
		seg, ok := item.(map[string]any)
		if !ok {
			continue
		}
		txt := strings.TrimSpace(str(seg["text"]))
		if txt == "" {
			continue
		}
		speaker := strings.TrimSpace(str(seg["speaker"]))
		if speaker == "" {
			speaker = strings.TrimSpace(str(seg["role"]))
		}
		if speaker == "" {
			speaker = "说话人"
		}
		if chunkStart == nil {
			if st := parseFlexibleTime(seg["timestamp"]); st != nil {
				chunkStart = st
			} else if baseTime != nil {
				tCopy := *baseTime
				if sec, ok := seg["start"].(float64); ok && sec > 0 {
					tCopy = tCopy.Add(time.Duration(sec * float64(time.Second)))
				}
				chunkStart = &tCopy
			}
		}
		chunkLines = append(chunkLines, fmt.Sprintf("%s：%s", speaker, txt))
		if len(strings.Join(chunkLines, "\n")) >= 1600 {
			flush()
		}
	}
	flush()
	if len(out.Records) == 0 {
		return out, fmt.Errorf("empty_yufolo_transcript")
	}
	return finishBatch(out)
}

func dataBytes(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

var srtTimeRe = regexp.MustCompile(`^(?:\d{2}:)?\d{2}:\d{2}[,.]\d{3}\s+-->\s+`)

func parseSubtitleTranscript(name string, data []byte) (Batch, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 2<<20)
	var rawLines []string
	for scanner.Scan() {
		rawLines = append(rawLines, strings.TrimSpace(scanner.Text()))
	}
	if err := scanner.Err(); err != nil {
		return Batch{}, err
	}
	var lines []string
	inMetaBlock := false
	for i, line := range rawLines {
		if line == "" {
			inMetaBlock = false
			continue
		}
		upper := strings.ToUpper(line)
		if upper == "WEBVTT" || strings.HasPrefix(upper, "WEBVTT ") || strings.HasPrefix(upper, "WEBVTT\t") {
			continue
		}
		if strings.HasPrefix(upper, "NOTE") || strings.HasPrefix(upper, "STYLE") || strings.HasPrefix(upper, "REGION") {
			inMetaBlock = true
			continue
		}
		if inMetaBlock {
			continue
		}
		if srtTimeRe.MatchString(line) {
			continue
		}
		if isAllDigits(line) && i+1 < len(rawLines) && srtTimeRe.MatchString(rawLines[i+1]) {
			continue
		}
		lines = append(lines, line)
	}
	title := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	sum := sha256.Sum256(data)
	id := "transcript:" + hex.EncodeToString(sum[:10])
	text := strings.Join(lines, "\n")
	if strings.TrimSpace(text) == "" {
		return Batch{}, fmt.Errorf("empty_transcript")
	}
	return finishBatch(Batch{
		Records: []Record{{
			ID:           id,
			Title:        title,
			Text:         text,
			MediaType:    "text/plain",
			Role:         "transcript",
			EpisodeKey:   id,
			EpisodeTitle: title,
		}},
		Gaps: []string{},
	})
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ParseIMArchive decodes common IM chat exports:
// - Telegram Desktop JSON export (result.json with "messages" array)
// - WhatsApp _chat.txt export ([YYYY/MM/DD, HH:MM:SS] Sender: text)
func ParseIMArchive(name string, data []byte) (Batch, bool, error) {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".json" {
		var raw map[string]any
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if dec.Decode(&raw) == nil {
			if msgs, ok := raw["messages"].([]any); ok && (raw["type"] != nil || raw["chats"] != nil || raw["id"] != nil) {
				b, err := parseTelegramJSON(name, raw, msgs)
				return b, true, err
			}
		}
	}
	if ext == ".txt" && looksLikeWhatsApp(data) {
		b, err := parseWhatsAppTXT(name, data)
		return b, true, err
	}
	return Batch{}, false, nil
}

func formatJSONID(v any) string {
	switch x := v.(type) {
	case json.Number:
		return x.String()
	case string:
		return strings.TrimSpace(x)
	case float64:
		return fmt.Sprintf("%.0f", x)
	case int64:
		return fmt.Sprintf("%d", x)
	case int:
		return fmt.Sprintf("%d", x)
	default:
		return ""
	}
}

func parseTelegramJSON(name string, raw map[string]any, msgs []any) (Batch, error) {
	chatID := formatJSONID(raw["id"])
	if chatID == "" {
		sum := sha256.Sum256([]byte(name))
		chatID = hex.EncodeToString(sum[:8])
	}
	chatName := strings.TrimSpace(str(raw["name"]))
	if chatName == "" {
		chatName = filepath.Base(name)
	}
	out := Batch{Records: []Record{}, Gaps: []string{}}
	for idx, entry := range msgs {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if typ := str(m["type"]); typ != "" && typ != "message" {
			continue
		}
		text := flattenTelegramText(m["text"])
		var gaps []string
		if media := str(m["media_type"]); media != "" {
			gaps = append(gaps, fmt.Sprintf("IM 媒体(%s)未解析", media))
		}
		if photo := str(m["photo"]); photo != "" {
			gaps = append(gaps, "IM 图片未解析")
		}
		if strings.TrimSpace(text) == "" {
			if len(gaps) == 0 {
				continue
			}
			text = "[仅含非文本媒体消息]"
		}
		sender := strings.TrimSpace(str(m["from"]))
		if sender == "" {
			sender = "联系人"
		}
		msgID := formatJSONID(m["id"])
		if msgID == "" {
			msgID = fmt.Sprintf("m%d", idx+1)
		}
		t := parseFlexibleTime(m["date"])
		out.Records = append(out.Records, Record{
			ID:                 fmt.Sprintf("tg:%s:%s", chatID, msgID),
			Title:              chatName,
			Text:               fmt.Sprintf("%s：%s", sender, text),
			MediaType:          "text/plain",
			ExpressedAt:        t,
			ConversationID:     "tg:" + chatID,
			Role:               "im",
			EpisodeKey:         "tg:" + chatID,
			EpisodeTitle:       chatName,
			MissingAttachments: gaps,
		})
	}
	if len(out.Records) == 0 {
		return out, fmt.Errorf("empty_im_archive")
	}
	return finishBatch(out)
}

func flattenTelegramText(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case []any:
		var parts []string
		for _, item := range x {
			switch it := item.(type) {
			case string:
				parts = append(parts, it)
			case map[string]any:
				if t := str(it["text"]); t != "" {
					parts = append(parts, t)
				}
			}
		}
		return strings.TrimSpace(strings.Join(parts, ""))
	default:
		return ""
	}
}

var whatsAppLineRe = regexp.MustCompile(`^\[?(\d{4}[-/]\d{1,2}[-/]\d{1,2}|\d{1,2}[-/]\d{1,2}[-/]\d{2,4}),?\s+(\d{1,2}:\d{2}(?::\d{2})?(?:\s?[APap][Mm])?)\]?(?:\s*-\s*|\s+)([^:]+):\s*(.*)$`)

func looksLikeWhatsApp(data []byte) bool {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	matches := 0
	for i := 0; i < 20 && scanner.Scan(); i++ {
		if whatsAppLineRe.MatchString(strings.TrimSpace(scanner.Text())) {
			matches++
		}
	}
	return matches >= 2
}

func parseWhatsAppTXT(name string, data []byte) (Batch, error) {
	title := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	hashSample := data
	if len(hashSample) > 4096 {
		hashSample = hashSample[:4096]
	}
	h := sha256.New()
	_, _ = h.Write([]byte(filepath.Base(name)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(hashSample)
	convID := "wa:" + hex.EncodeToString(h.Sum(nil)[:8])
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 2<<20)
	out := Batch{Records: []Record{}, Gaps: []string{}}
	idx := 0
	for scanner.Scan() {
		rawLine := scanner.Text()
		line := strings.TrimSpace(rawLine)
		m := whatsAppLineRe.FindStringSubmatch(line)
		if len(m) != 5 {
			// Append continuation lines to the previous WhatsApp message instead of dropping them.
			if line != "" && len(out.Records) > 0 {
				out.Records[len(out.Records)-1].Text += "\n" + line
			}
			continue
		}
		idx++
		sender := strings.TrimSpace(m[3])
		body := strings.TrimSpace(m[4])
		if body == "" {
			continue
		}
		var gaps []string
		if strings.Contains(strings.ToLower(body), "omitted") {
			gaps = append(gaps, "WhatsApp 媒体附件未包含在导出文本中")
		}
		ts := parseFlexibleTime(m[1] + " " + m[2])
		out.Records = append(out.Records, Record{
			ID:                 fmt.Sprintf("%s:%05d", convID, idx),
			Title:              title,
			Text:               fmt.Sprintf("%s：%s", sender, body),
			MediaType:          "text/plain",
			ExpressedAt:        ts,
			ConversationID:     convID,
			Role:               "im",
			EpisodeKey:         convID,
			EpisodeTitle:       title,
			MissingAttachments: gaps,
		})
	}
	if err := scanner.Err(); err != nil {
		return out, err
	}
	if len(out.Records) == 0 {
		return out, fmt.Errorf("empty_whatsapp_archive")
	}
	return finishBatch(out)
}

func parseFlexibleTime(v any) *time.Time {
	switch x := v.(type) {
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return nil
		}
		layouts := []string{
			time.RFC3339,
			"2006-01-02T15:04:05",
			"2006-01-02 15:04:05",
			"2006-01-02 15:04",
			"2006/01/02 15:04:05",
			"2006/01/02 15:04",
			"2006/1/2 15:04:05",
			"2006/1/2 15:04",
			"1/2/06 3:04:05 PM",
			"1/2/06 3:04 PM",
			"1/2/2006 3:04:05 PM",
			"1/2/2006 3:04 PM",
			"1/2/06 15:04:05",
			"1/2/06 15:04",
			"2/1/2006 15:04:05",
			"2/1/2006 15:04",
			"2006-01-02",
		}
		for _, layout := range layouts {
			if t, err := time.Parse(layout, s); err == nil {
				u := t.UTC()
				return &u
			}
		}
	case json.Number:
		if f, err := x.Float64(); err == nil && f > 1e9 {
			t := time.Unix(int64(f), 0).UTC()
			return &t
		}
	case float64:
		if x > 1e9 {
			t := time.Unix(int64(x), 0).UTC()
			return &t
		}
	}
	return nil
}
