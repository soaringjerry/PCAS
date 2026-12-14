package organize

import (
	"context"
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type xDateStore struct {
	applyStore
	dates int
}

func (s *xDateStore) Dates(_ context.Context, _ Memory, d []Deadline, _ string) (int, error) {
	s.dates += len(d)
	return 0, nil
}

func TestXReferencesCannotBecomePersonalRulesOrDeadlines(t *testing.T) {
	for _, title := range []string{"X 收藏 · 原作者 @a", "X 点赞 · 原作者 @b", "X 转推 · 原作者 @c", "", "X 推文 (@me): hello"} {
		s := &xDateStore{}
		_, err := Apply(context.Background(), s, Result{Memories: []Memory{{N: 1, SourceTitle: title, SourceConnector: "x", Ref: memory.Ref{ID: "x"}}}, Items: map[int]Item{1: {Category: "rule", MemoryLayer: "semantic", Deadlines: []Deadline{{}}}}})
		own := title == "X 推文 (@me): hello"
		if err != nil || slices.Contains(s.log, "layer x reference") == own || slices.Contains(s.log, "rule x") != own || (s.dates > 0) != own {
			t.Fatalf("%s: %v %v %d", title, err, s.log, s.dates)
		}
	}
}
