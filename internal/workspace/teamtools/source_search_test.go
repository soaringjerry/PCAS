package teamtools

import (
	"encoding/json"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
)

func TestSourceSearchInfersXOnlyForChannelStreamPairs(t *testing.T) {
	for _, tc := range []struct{ query, connector, want, channel string }{
		{"X 点赞", "", "点赞", "x"}, {"推特 收藏 项目", "", "收藏 项目", "x"},
		{"twitter likes", "", "点赞", "x"}, {"Twitter bookmarks", "x", "收藏", "x"},
		{"X 转推", "", "转推", "x"}, {"推文 x", "", "推文", "x"},
		{"project X", "", "project X", ""}, {"X 点赞", "gmail", "X 点赞", "gmail"},
		{"likes", "", "likes", ""},
	} {
		q, c := NormalizeSourceSearchQuery(tc.query, tc.connector)
		if q != tc.want || c != tc.channel {
			t.Errorf("%+v got %q %q", tc, q, c)
		}
	}
}

func TestArchivistXSearchExcludesUnrelatedChannels(t *testing.T) {
	store := &fakeToolsStore{searchSrc: []SourceDetail{
		{ID: "post", Connector: "x", Title: "X 点赞 example"},
		{ID: "mail", Connector: "gmail", Title: "X 点赞 example"},
		{ID: "other", Connector: "x", Title: "X 收藏 example"},
	}}
	for _, tool := range []string{"archivist_scan_sources", "archivist_search_sources", "archivist_deep_research"} {
		s := NewSession(SessionConfig{Deps: Dependencies{Store: store}})
		out, tr := s.Execute(t.Context(), ai.ToolCall{Name: tool, Arguments: json.RawMessage(`{"query":"X 点赞","queries":["X 点赞"]}`)})
		if tr.Error != "" || len(s.cfg.Sources) != 1 || s.cfg.Sources["S1"].SourceID != "post" {
			t.Error(tool, tr, out)
		}
	}
}

func TestRestrictedOrWeakArchiveMissCannotHideLaterSourceResults(t *testing.T) {
	s := NewSession(SessionConfig{Deps: Dependencies{Store: &fakeToolsStore{}}})
	for _, query := range []string{"X 点赞", "ad invoice"} {
		raw, _ := json.Marshal(map[string]string{"question": query})
		s.Execute(t.Context(), ai.ToolCall{Name: "archivist_deep_research", Arguments: raw})
	}
	if s.archiveAlreadyEmpty("点赞") || s.archiveAlreadyEmpty("ad") || !s.archiveAlreadyEmpty("invoice") {
		t.Fatal("invalid coverage for partial matches")
	}
}
