// Package selfmemory describes the assistant's private memories and state.
package selfmemory

import (
	"context"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
)

const (
	OriginOwner      = "owner"
	OriginExternal   = "external"
	OriginSystemSelf = "system_self"
)

func SourceOrigin(connector string) string {
	switch connector {
	case "x", "curiosity", "web", "rss":
		return OriginExternal
	}
	return OriginOwner
}

func ClaimOrigin(supports []string) string {
	if len(supports) == 0 {
		return OriginOwner
	}
	for _, origin := range supports {
		if origin != OriginExternal {
			return OriginOwner
		}
	}
	return OriginExternal
}

type SelfKind string

const (
	SharedExperience SelfKind = "shared_experience"
	FeedbackTaste    SelfKind = "feedback_taste"
	IndependentView  SelfKind = "independent_view"
	DreamJournal     SelfKind = "dream_journal"
	CuriosityNote    SelfKind = "curiosity_note"
)

func (k SelfKind) Valid() bool {
	switch k {
	case SharedExperience, FeedbackTaste, IndependentView, DreamJournal, CuriosityNote:
		return true
	}
	return false
}

type SelfEntityTag struct {
	ID   memory.ID `json:"id"`
	Name string    `json:"name"`
	Kind string    `json:"kind,omitempty"`
}

type SelfMemory struct {
	ID                 memory.ID       `json:"id"`
	Version            int             `json:"version"`
	Kind               SelfKind        `json:"kind"`
	Text               string          `json:"text"`
	DraftExcerpt       string          `json:"draftExcerpt,omitempty"`
	OwnerRevision      string          `json:"ownerRevision,omitempty"`
	Lesson             string          `json:"lesson,omitempty"`
	SourceURL          string          `json:"sourceUrl,omitempty"`
	SourceTitle        string          `json:"sourceTitle,omitempty"`
	Sanitized          bool            `json:"sanitized"`
	WorldlineProjectID memory.ID       `json:"worldlineProjectId,omitempty"`
	EntityIDs          []memory.ID     `json:"entityIds,omitempty"`
	Entities           []SelfEntityTag `json:"entities,omitempty"`
	TasteKey           string          `json:"-"`
	CreatedAt          time.Time       `json:"createdAt"`
	UpdatedAt          time.Time       `json:"updatedAt"`
}

func (m SelfMemory) Valid() bool {
	if !m.Kind.Valid() || strings.TrimSpace(m.Text) == "" || (m.WorldlineProjectID != "" && !m.WorldlineProjectID.Valid()) {
		return false
	}
	for _, id := range m.EntityIDs {
		if !id.Valid() {
			return false
		}
	}
	return true
}

type Query struct {
	Text                string
	Kind                SelfKind
	EntityID, ProjectID memory.ID
	Since               *time.Time
	Embedding           memory.Embedding
	Limit               int
}

func (q Query) Valid() bool {
	if q.Kind != "" && !q.Kind.Valid() || q.EntityID != "" && !q.EntityID.Valid() || q.ProjectID != "" && !q.ProjectID.Valid() || q.Limit < 0 || q.Limit > 500 {
		return false
	}
	if len(q.Embedding.Values) == 0 {
		return true
	}
	positive := false
	for _, v := range q.Embedding.Values {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return false
		}
		positive = positive || v != 0
	}
	return positive && q.Embedding.Model != ""
}

type SelfSettings struct {
	MoodTailEnabled      bool              `json:"moodTailEnabled"`
	DreamEnabled         bool              `json:"dreamEnabled"`
	DreamHour            int               `json:"dreamHour"`
	CuriosityEnabled     bool              `json:"curiosityEnabled"`
	CuriosityDailyBudget float64           `json:"curiosityDailyBudget"`
	CuriosityMaxRuns     int               `json:"curiosityMaxRuns"`
	ActiveSkinID         string            `json:"activeSkinId"`
	WorldlineSkins       map[string]string `json:"worldlineSkins"`
}

func DefaultSettings() SelfSettings {
	return SelfSettings{DreamEnabled: true, DreamHour: 3, CuriosityEnabled: true, CuriosityDailyBudget: 0.05, CuriosityMaxRuns: 2, ActiveSkinID: "default-minimal", WorldlineSkins: map[string]string{}}
}

func clipSelfRunes(s string, limit int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit]) + "…"
}

// MatchEntityTerm checks whether an entity name or alias (>= 2 runes) appears
// in haystack, requiring word boundaries for pure ASCII terms so short names do
// not match inside unrelated words.
func MatchEntityTerm(haystack, term string) bool {
	haystack = strings.ToLower(strings.TrimSpace(haystack))
	term = strings.ToLower(strings.TrimSpace(term))
	if haystack == "" || utf8.RuneCountInString(term) < 2 {
		return false
	}
	asciiOnly := true
	for _, r := range term {
		if r > unicode.MaxASCII {
			asciiOnly = false
			break
		}
	}
	if !asciiOnly {
		return strings.Contains(haystack, term)
	}
	isWordByte := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
	}
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], term)
		if idx < 0 {
			return false
		}
		pos := offset + idx
		end := pos + len(term)
		leftOK := pos == 0 || !isWordByte(haystack[pos-1])
		rightOK := end == len(haystack) || !isWordByte(haystack[end])
		if leftOK && rightOK {
			return true
		}
		offset = pos + 1
	}
}

func diffSnippetPair(before, after string, limit int) (string, string) {
	bLines := strings.Split(strings.TrimSpace(before), "\n")
	aLines := strings.Split(strings.TrimSpace(after), "\n")
	i := 0
	for i < len(bLines) && i < len(aLines) && strings.TrimSpace(bLines[i]) == strings.TrimSpace(aLines[i]) {
		i++
	}
	bRest := strings.Join(bLines[min(i, len(bLines)):], " ")
	aRest := strings.Join(aLines[min(i, len(aLines)):], " ")
	if strings.TrimSpace(bRest) == "" {
		bRest = before
	}
	if strings.TrimSpace(aRest) == "" {
		aRest = after
	}
	return clipSelfRunes(strings.Join(strings.Fields(bRest), " "), limit), clipSelfRunes(strings.Join(strings.Fields(aRest), " "), limit)
}

func BuildDocumentTasteNote(docID, title, draftBody, revisedBody string, projectID memory.ID) (SelfMemory, bool) {
	draftBody = strings.TrimSpace(draftBody)
	revisedBody = strings.TrimSpace(revisedBody)
	if draftBody == "" || revisedBody == "" || draftBody == revisedBody {
		return SelfMemory{}, false
	}
	draftSnip, revSnip := diffSnippetPair(draftBody, revisedBody, 220)
	if draftSnip == revSnip {
		return SelfMemory{}, false
	}
	docLabel := clipSelfRunes(title, 48)
	if docLabel == "" {
		docLabel = "未命名文稿"
	}
	lesson := "对比《" + docLabel + "》的手改痕迹：留意他删掉了哪些铺垫、把哪句判断提到了前面。"
	if utf8.RuneCountInString(revisedBody)*10 < utf8.RuneCountInString(draftBody)*8 {
		lesson = "《" + docLabel + "》被他大刀阔斧砍瘦了一截——少绕弯子，直奔要害。"
	}
	m := SelfMemory{
		Kind:          FeedbackTaste,
		Text:          "刚起草的《" + docLabel + "》被顺手改了一版，记一笔他真实的落笔手感。",
		DraftExcerpt:  draftSnip,
		OwnerRevision: revSnip,
		Lesson:        lesson,
		SourceTitle:   docLabel,
		TasteKey:      "doc:" + docID,
	}
	if projectID.Valid() {
		m.WorldlineProjectID = projectID
	}
	return m, true
}

func BuildButlerTasteNote(actionID, subject, beforeBody, afterBody, rewriteReq, state string) (SelfMemory, bool) {
	label := clipSelfRunes(subject, 48)
	if label == "" {
		label = "外联草稿"
	}
	rewriteReq = strings.TrimSpace(rewriteReq)
	if rewriteReq != "" {
		return SelfMemory{
			Kind:          FeedbackTaste,
			Text:          "给「" + label + "」拟的草稿被打回来重改了，他直接点名了要调整的口径。",
			DraftExcerpt:  clipSelfRunes(strings.Join(strings.Fields(beforeBody), " "), 220),
			OwnerRevision: clipSelfRunes(rewriteReq, 220),
			Lesson:        "外联口径偏好：" + clipSelfRunes(rewriteReq, 140),
			SourceTitle:   label,
			TasteKey:      "butler:" + actionID + ":rewrite",
		}, true
	}
	if state == "ignored" && strings.TrimSpace(beforeBody) != "" {
		return SelfMemory{
			Kind:          FeedbackTaste,
			Text:          "「" + label + "」这封代拟草稿直接被他划掉不发了，八成没必要回或时机不对。",
			DraftExcerpt:  clipSelfRunes(strings.Join(strings.Fields(beforeBody), " "), 200),
			OwnerRevision: "（直接搁置不发）",
			Lesson:        "类似「" + label + "」的信件别急着替他寒暄，先克制少打扰。",
			SourceTitle:   label,
			TasteKey:      "butler:" + actionID + ":ignored",
		}, true
	}
	if strings.TrimSpace(beforeBody) != "" && strings.TrimSpace(afterBody) != "" && strings.TrimSpace(beforeBody) != strings.TrimSpace(afterBody) {
		dSnip, rSnip := diffSnippetPair(beforeBody, afterBody, 220)
		return SelfMemory{
			Kind:          FeedbackTaste,
			Text:          "发出「" + label + "」前他亲手改了几句措辞，这才是他对外说话的分寸。",
			DraftExcerpt:  dSnip,
			OwnerRevision: rSnip,
			Lesson:        "对外邮件少用模板客套，贴近他亲手改后的语气分寸。",
			SourceTitle:   label,
			TasteKey:      "butler:" + actionID + ":edit",
		}, true
	}
	return SelfMemory{}, false
}

func BuildUndoTasteNote(actionID, summary string) (SelfMemory, bool) {
	summary = clipSelfRunes(summary, 120)
	if summary == "" {
		return SelfMemory{}, false
	}
	return SelfMemory{
		Kind:          FeedbackTaste,
		Text:          "刚才顺手帮他做的「" + summary + "」被撤回了——这步迈得有点自作主张。",
		DraftExcerpt:  summary,
		OwnerRevision: "（撤回该自动操作）",
		Lesson:        "涉及「" + summary + "」这类动作别抢跑，先问一句或留给他自己拍板。",
		TasteKey:      "undo:" + actionID,
	}, true
}
func (s SelfSettings) Valid() bool {
	return s.DreamHour >= 0 && s.DreamHour <= 23 && s.CuriosityMaxRuns >= 0 && s.CuriosityMaxRuns <= 10 && s.CuriosityDailyBudget >= 0 && s.CuriosityDailyBudget <= 2 && strings.TrimSpace(s.ActiveSkinID) != "" && utf8.RuneCountInString(s.ActiveSkinID) <= 80
}

type ResetResult struct {
	Withdrawn       int64 `json:"withdrawn"`
	RestoredVersion int   `json:"restoredVersion"`
}

func ValidReset(mode string, since *time.Time) bool {
	return mode == "all" || mode == "since" && since != nil && !since.IsZero()
}

type API interface {
	CreateSelfMemory(context.Context, memory.Scope, SelfMemory) (SelfMemory, error)
	SearchSelfMemories(context.Context, memory.Scope, Query) ([]SelfMemory, error)
	GetStateCard(context.Context, memory.Scope) (StateCard, error)
	UpsertStateCard(context.Context, memory.Scope, StateCard) (StateCard, error)
	GetSelfSettings(context.Context, memory.Scope) (SelfSettings, error)
	UpsertSelfSettings(context.Context, memory.Scope, SelfSettings) (SelfSettings, error)
	ResetSelfMemory(context.Context, memory.Scope, string, *time.Time) (ResetResult, error)
}
