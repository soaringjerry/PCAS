package secretary

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

type anchoredReview struct{ *reviewUnit }

func (a anchoredReview) ContextAnchor(context.Context, string, workspace.Agent, *string) (roles.ContextAnchor, error) {
	return roles.ContextAnchor{Pin: roles.SituationPin{IdentitySummary: "固定身份", FocusPin: "实时目标"}, PersonaBrief: "固定画像", DynamicCues: []string{"动态线索"}}, nil
}

func composeCacheSample(t *testing.T, c Context, use contextbuilder.UseContext, now time.Time) (string, string) {
	t.Helper()
	recall := func(context.Context, memory.Scope, memory.RecallRequest) (memory.RecallResult, error) {
		return memory.RecallResult{}, nil
	}
	input, _, err := Compose(t.Context(), anchoredReview{&reviewUnit{use: use}}, workspace.DeskTurnRequest{Text: "查看状态"}, &c, recall, now)
	if err != nil {
		t.Fatal(err)
	}
	prefix, tail := input[:c.CachePrefixBytes], input[c.CachePrefixBytes:]
	if !strings.Contains(prefix, "固定身份") || !strings.Contains(prefix, "固定画像") || !strings.Contains(tail, "实时目标") || !strings.Contains(tail, "动态线索") {
		t.Fatal("anchor crossed cache boundary")
	}
	return prefix, tail
}

func TestSecretaryPrefixIgnoresLiveChanges(t *testing.T) {
	now := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	stamp := now.Format(time.RFC3339)
	for _, change := range []string{"clock", "global", "project", "count", "deadline", "task", "update"} {
		t.Run(change, func(t *testing.T) {
			c := Context{History: []workspace.SecretaryTurn{{Text: "上次", Reply: "收到"}}}
			use := contextbuilder.UseContext{
				Ready: true, Handover: workspace.Handover{BuiltAt: stamp, Body: "样例交接"},
				ProjectHandover: &workspace.ProjectHandover{WrittenAt: &stamp},
				Index:           []workspace.StatusCardRef{{Key: "project", Kind: "project", Name: "示例", Count: 3}},
				Deadlines:       []workspace.Deadline{{ID: "d", Title: "提交报告", At: &stamp, Kind: "deadline"}},
				DeadlineStates:  map[string]string{"d": "upcoming"},
			}
			if change == "update" {
				c.Tasks = []workspace.Item{{Title: "示例任务", Status: "todo"}}
			}
			before, _ := composeCacheSample(t, c, use, now)
			switch change {
			case "global":
				use.Handover.Stale = true
			case "project":
				use.ProjectHandover.Stale = true
			case "count":
				use.Index[0].Count++
			case "deadline":
				use.DeadlineStates["d"] = "expired_unknown"
			case "update":
				c.Tasks[0].Status = "doing"
			case "task":
				c.Tasks = []workspace.Item{{Title: "新任务", Status: "todo"}}
			}
			after, tail := composeCacheSample(t, c, use, now.Add(time.Hour))
			want := map[string]string{"global": "过期=true", "project": "过期=true", "deadline": "expired_unknown", "task": "新任务", "update": "doing"}[change]
			if want != "" && (!strings.Contains(tail, want) || strings.Contains(after, want)) {
				t.Errorf("misplaced live data %q", want)
			}
			if before != after {
				t.Errorf("prefix changed (%d -> %d bytes)", len(before), len(after))
			}
			if !strings.Contains(tail, "09:00") {
				t.Error("live time missing")
			}
		})
	}
}

type historyStore struct {
	*contextStore
	history []workspace.SecretaryTurn
}

func (s *historyStore) Turns(_ context.Context, _ string, limit int, _ string, _ *string, _ *[]memory.Ref) ([]workspace.SecretaryTurn, error) {
	return s.history[max(0, len(s.history)-limit):], nil
}

func TestSecretaryHistoryGrowsBetweenEvictions(t *testing.T) {
	s := &historyStore{contextStore: newContextStore()}
	var last string
	for n := 1; n <= 18; n++ {
		s.history = append(s.history, workspace.SecretaryTurn{Text: fmt.Sprintf("问题%d", n), Reply: "答复"})
		s.turns = n
		c, err := Gather(t.Context(), s, workspace.DeskTurnRequest{Text: "继续"}, "conversation")
		if err != nil {
			t.Fatal(err)
		}
		prefix, _ := composeCacheSample(t, c, contextbuilder.UseContext{Ready: true}, time.Time{})
		if n == 11 || n == 15 {
			if len(c.History) != 7 {
				t.Errorf("turn %d: expected 7, got %d", n, len(c.History))
			}
		} else if !strings.HasPrefix(prefix, last) || len(prefix) <= len(last) {
			t.Errorf("turn %d: previous prefix lost", n)
		}
		last = prefix
	}
}

type unpinnedReview struct {
	*reviewUnit
	situation roles.Situation
}

func (u unpinnedReview) ContextAnchor(context.Context, string, workspace.Agent, *string) (roles.ContextAnchor, error) {
	return roles.ContextAnchor{Pin: u.situation.Pin, CustomName: "desk role", Rules: []string{"standing preference"}}, nil
}

func TestSecretaryUnpinnedSituationKeepsRoleWithoutInferredIdentityOrFocus(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	situation := roles.SynthesizeSituation(roles.RawSituation{IdentityClaims: []string{"portal fragment"}, ActiveFocusItems: []string{"old task"}}, now)
	u := unpinnedReview{reviewUnit: &reviewUnit{use: contextbuilder.UseContext{Ready: true}}, situation: situation}
	recall := func(context.Context, memory.Scope, memory.RecallRequest) (memory.RecallResult, error) {
		return memory.RecallResult{}, nil
	}
	c := Context{}
	input, _, err := Compose(t.Context(), u, workspace.DeskTurnRequest{Text: "status"}, &c, recall, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(input[:c.StaticPrefixBytes], "desk role") || !strings.Contains(input[:c.StaticPrefixBytes], "standing preference") || strings.Contains(input, "portal fragment") || strings.Contains(input, "old task") {
		t.Fatal("unexpected unpinned situation content")
	}
}
