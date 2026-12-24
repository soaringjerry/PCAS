package selfmemory

import (
	"strings"
	"time"
	"unicode/utf8"
)

const (
	OwnerArchiveBoxHeading = "【关于主人的客观真实档案（严禁脑补篡改）】"
	SelfMemoryBoxHeading   = "【属于我自己的亲历记忆与挂念（第一人称视角）】"
)

type Concern struct {
	Text      string `json:"text"`
	ProjectID string `json:"projectId,omitempty"`
}
type Opinion struct {
	Topic  string `json:"topic,omitempty"`
	Stance string `json:"stance,omitempty"`
	Text   string `json:"text,omitempty"`
}
type StateCard struct {
	Mood           string     `json:"mood"`
	Concerns       []Concern  `json:"concerns"`
	ActiveOpinions []Opinion  `json:"activeOpinions"`
	RecentSpark    string     `json:"recentSpark"`
	BucketSummary  string     `json:"bucketSummary"`
	BucketFrozenAt *time.Time `json:"bucketFrozenAt"`
	UpdatedAt      *time.Time `json:"updatedAt"`
}

func (c StateCard) Valid() bool {
	return utf8.RuneCountInString(c.Mood) <= 240 && utf8.RuneCountInString(c.RecentSpark) <= 320 && utf8.RuneCountInString(c.BucketSummary) <= 1000
}
func BucketFloor(now time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	t := now.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour()/6*6, 0, 0, 0, loc)
}
func ShouldRefreshBucket(frozenAt *time.Time, now time.Time, loc *time.Location) bool {
	return frozenAt == nil || !BucketFloor(*frozenAt, loc).Equal(BucketFloor(now, loc))
}

// Freeze preserves the previous summary until the next local six-hour boundary.
func (c StateCard) Freeze(previous StateCard, now time.Time, loc *time.Location) StateCard {
	requested := strings.TrimSpace(c.BucketSummary)
	prevSummary := strings.TrimSpace(previous.BucketSummary)
	c.BucketSummary, c.BucketFrozenAt = previous.BucketSummary, previous.BucketFrozenAt
	if ShouldRefreshBucket(previous.BucketFrozenAt, now, loc) {
		if requested != "" && requested != prevSummary {
			r := []rune(requested)
			c.BucketSummary = string(r[:min(len(r), 1000)])
		} else {
			c.BucketSummary = RenderBucketSummary(c)
		}
		c.BucketFrozenAt = &now
	}
	return c
}

func RenderBucketSummary(card StateCard) string {
	var lines []string
	add := func(label, text string) {
		if text = strings.TrimSpace(text); text != "" {
			lines = append(lines, label+" · "+text)
		}
	}
	add("心情", card.Mood)
	for _, c := range card.Concerns {
		add("挂念", c.Text)
	}
	for _, o := range card.ActiveOpinions {
		text := strings.TrimSpace(o.Text)
		if text == "" {
			topic, stance := strings.TrimSpace(o.Topic), strings.TrimSpace(o.Stance)
			if topic != "" && stance != "" {
				text = topic + "：" + stance
			} else if stance != "" {
				text = stance
			} else {
				text = topic
			}
		}
		add("看法", text)
	}
	add("最近的灵感", card.RecentSpark)
	r := []rune(strings.Join(lines, "\n"))
	return string(r[:min(len(r), 1000)])
}

func FormatSelfTailBox(card StateCard) string {
	return FormatSelfTailWithNotes(card, nil)
}

func FormatSelfTailWithNotes(card StateCard, entityNotes []string) string {
	summary := strings.TrimSpace(card.BucketSummary)
	var cleanNotes []string
	for _, n := range entityNotes {
		if t := strings.TrimSpace(n); t != "" {
			cleanNotes = append(cleanNotes, t)
		}
	}
	if summary == "" && len(cleanNotes) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(SelfMemoryBoxHeading)
	if summary != "" {
		b.WriteString("\n")
		b.WriteString(summary)
	}
	if len(cleanNotes) > 0 {
		b.WriteString("\n顺着当前聊到的人与事，我想起几条自己的私房记忆（一跳即止，仅供我自己参考语气与默契，不可当作主人客观事实引用）：")
		for _, n := range cleanNotes {
			b.WriteString("\n- ")
			b.WriteString(n)
		}
	}
	return b.String()
}
