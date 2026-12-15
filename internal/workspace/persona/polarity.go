package persona

import "strings"

type Polarity string

const (
	PolarityPositive Polarity = "positive"
	PolarityNegative Polarity = "negative"
	PolarityNeutral  Polarity = "neutral"
)

func containsAny(s string, terms ...string) bool {
	for _, term := range terms {
		if strings.Contains(s, term) {
			return true
		}
	}
	return false
}

// DetectPolarity tests rejection before endorsement. Metadata is only a
// fallback when the wording supplies no directional signal.
func DetectPolarity(text, nature, category string) Polarity {
	if containsAny(text, "不喜欢", "不太喜欢", "讨厌", "反感", "最烦", "受不了", "抗拒", "拒绝", "危险", "太离谱", "不认可", "千万别", "不爱", "不欣赏", "不看重", "不偏好", "不想", "厌恶", "不倾向于", "不要", "不想要") {
		return PolarityNegative
	}
	positive := containsAny(text, "喜欢", "偏好", "欣赏", "看重", "热爱", "超爱", "倾向于", "决定", "钟爱")
	// Match whole English words so, for example, "glove" is neutral.
	var prev string
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r == '\'' || r == '’') }) {
		switch word {
		case "hate", "hates", "hated", "dislike", "dislikes", "avoid", "reject", "loathe":
			return PolarityNegative
		case "stand":
			if prev == "can't" || prev == "can’t" || prev == "cannot" {
				return PolarityNegative
			}
		case "want", "like", "prefer", "love", "admire", "enjoy", "appreciate":
			switch prev {
			case "not", "never", "don't", "don’t", "cannot", "can't", "can’t", "hardly", "doesn't", "doesn’t":
				return PolarityNegative
			}
			if word != "want" {
				positive = true
			}
		}
		prev = word
	}
	if positive || nature == "preference" || nature == "decision" || category == "taste" {
		return PolarityPositive
	}
	return PolarityNeutral
}
