package extraction

import (
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestPassiveSourcesFinishEmptyBeforeProviderAndConversationWork(t *testing.T) {
	for _, tc := range []struct{ connector, role, title string }{
		{"x", "x_reference", "X 点赞 example"}, {"x", "x_reference", "X 收藏 example"},
		{"x", "", "X 转推 example"}, {"x", "", "X 公开推文 example"},
		{"photo-album", "album_asset", ""}, {"gps", "", ""}, {"chat", "group_bystander", ""},
		{"actions", "", ""}, {"corrections", "", ""}, {"memory-input", "", ""},
	} {
		f := &fake{source: source(tc.connector, "example", &memory.SourceContext{Role: tc.role, Conversation: "thread"}), imported: true, notConfigured: true}
		f.source.Source.Title = tc.title
		if err := run(f, job); err != nil || !slices.Equal(f.log, []string{"empty"}) {
			t.Errorf("%+v: %v %v", tc, err, f.log)
		}
	}
}

func TestOwnerXPostStillCallsExtraction(t *testing.T) {
	f := &fake{source: source("x", "my post", &memory.SourceContext{Role: "user", Branch: "owner"}), answer: `{"signals":[],"items":[]}`}
	if err := run(f, job); err != nil || !slices.Equal(f.log, []string{"call extraction", "applied"}) {
		t.Fatal(err, f.log)
	}
}
