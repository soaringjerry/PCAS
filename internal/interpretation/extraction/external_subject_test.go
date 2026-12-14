package extraction

import (
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestExternalSubjectsRequireGroundedTypedMentions(t *testing.T) {
	text := "陈松在杭州联系了 GoDaddy 和 Speechmatics。"
	for _, tc := range []struct{ subject, name, kind string }{
		{" godaddy ", "GoDaddy", "organization"},
		{"陈松", "陈松", "person"},
		{"杭州", "杭州", "place"},
		{"Speechmatics", "Speechmatics", ""},
		{"不存在的机构", "不存在的机构", ""},
	} {
		for _, role := range []string{"email", "external", "calendar"} {
			facts := Facts{Source: source("connector", text, &memory.SourceContext{Role: role}), MentionText: text}
			item := Item{Kind: "memory", Nature: "fact", Text: text, Quote: text, Subject: tc.subject,
				People: []string{"陈松"}, Places: []string{"杭州"}, Organizations: []string{"GoDaddy", "不存在的机构"}}
			d := Decide(item, facts)
			if d.Action != Remember || d.SubjectType != tc.kind || d.Subject != tc.name || d.Confirmation != "candidate" {
				t.Fatalf("%s %s: %+v", role, tc.subject, d)
			}
		}
	}
}

func TestExternalSpeakersNeverBecomeTheOwner(t *testing.T) {
	for _, name := range []string{"我", "我们", "本人", "用户", "用户本人", "self", "I", "那位同事"} {
		text := name + "喜欢茶"
		item := Item{Kind: "memory", Nature: "fact", Text: text, Quote: text, Subject: name, People: []string{name}, Organizations: []string{name}}
		for _, src := range []memory.SourceResult{
			source("gmail", text, nil), source("email-import", text, &memory.SourceContext{Role: "user"}),
			source("capture", text, &memory.SourceContext{Role: "email"}), source("external", text, nil),
			source("desk", text, &memory.SourceContext{Role: "assistant"}),
		} {
			if d := Decide(item, Facts{Source: src, MentionText: text}); d.Action != Remember || d.SubjectType != "" || len(d.Mentions) != 0 {
				t.Fatalf("%s: %+v", name, d)
			}
		}
	}
}
