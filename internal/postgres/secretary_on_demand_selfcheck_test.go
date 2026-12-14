package postgres_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMediumPromotionSkipsRedundantSelfcheckAndRecordsMediumTier(t *testing.T) {
	for _, tc := range []struct {
		name      string
		withCards bool
		missing   bool
		tier      string
		question  string
	}{
		{name: "cards_medium_answer", withCards: true, question: "仔细查一下"},
		{name: "cards_missing_info_without_actions", withCards: true, missing: true, question: "处理"},
		{name: "no_cards_keyword", withCards: false, question: "仔细处理虚构事项"},
		{name: "no_cards_missing_without_actions", withCards: false, missing: true, question: "处理虚构事项"},
		{name: "no_cards_forced_medium", withCards: false, tier: "medium", question: "处理虚构事项"},
		{name: "no_cards_heavy_falls_back_to_medium", withCards: false, tier: "heavy", question: "处理虚构事项"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := phase25B234NewFixture(t)
			question := tc.question
			if tc.withCards {
				g, refs := f.cardGroup(t, 3)
				f.card(t, g, refs, false)
				question += g.Name
				defer f.assertRevisions(t, refs...)
			}
			model := f.model(t, func(_ *http.Request, n int, _ phase25B234ModelRequest) phase25B234ModelReply {
				if n == 1 {
					return phase25B4ReplyJSON(phase25B4Reply{text: "虚构初稿。", missingKeyInformation: tc.missing, depth: "medium"}, false)
				}
				return phase25B4ReplyJSON(phase25B4Reply{text: "不应触发的自查。"}, true)
			})
			turn := f.secretaryTurn(t, question, tc.tier)
			if len(model.calls()) != 1 {
				t.Errorf("medium non-risky calls=%d want 1", len(model.calls()))
			}
			if turn.Turn.Reply != "虚构初稿。" {
				t.Errorf("reply=%q want draft", turn.Turn.Reply)
			}
			f.tierUsage(t, "medium", map[string]int{"secretary": 1, "selfcheck": 0})
		})
	}
}

func TestTriggeredSelfcheckReceivesSameMemoryContextAndBillsSelfcheck(t *testing.T) {
	f := phase25B234NewFixture(t)
	g, refs := f.cardGroup(t, 3)
	f.card(t, g, refs, false)
	originals := make([]string, len(refs))
	for i, r := range refs {
		originals[i] = refsText(t, f, r)
	}
	var first string
	var firstMu sync.Mutex
	task := json.RawMessage(`{"op":"create_task","title":"虚构待核事项"}`)
	model := f.model(t, func(_ *http.Request, n int, r phase25B234ModelRequest) phase25B234ModelReply {
		p := phase25B4Prompt(r)
		if n == 1 {
			time.Sleep(50 * time.Millisecond)
			firstMu.Lock()
			first = p
			firstMu.Unlock()
			return phase25B4ReplyJSON(phase25B4Reply{text: "虚构初稿。", missingKeyInformation: true, depth: "medium", actions: []json.RawMessage{task}}, false)
		}
		firstMu.Lock()
		initial := first
		firstMu.Unlock()
		for i, ref := range refs {
			s := originals[i]
			if strings.Contains(initial, s) && !strings.Contains(p, s) {
				t.Errorf("selfcheck lacks original memory %s", ref.ID)
			}
		}
		return phase25B4ReplyJSON(phase25B4Reply{text: "虚构检查后的回复。", actions: []json.RawMessage{task}}, true)
	})
	turn := f.secretaryTurn(t, "处理"+g.Name, "")
	if len(model.calls()) != 2 {
		t.Errorf("triggered selfcheck calls=%d want 2", len(model.calls()))
	}
	if turn.Turn.Reply != "虚构检查后的回复。" {
		t.Errorf("checked reply=%q", turn.Turn.Reply)
	}
	f.tierUsage(t, "medium", map[string]int{"secretary": 1, "selfcheck": 1})
	f.assertRevisions(t, refs...)
}

func TestTriggeredSelfcheckFailureKeepsDraftWithoutRetry(t *testing.T) {
	f := phase25B234NewFixture(t)
	g, refs := f.cardGroup(t, 3)
	f.card(t, g, refs, false)
	task := json.RawMessage(`{"op":"create_task","title":"虚构待核事项"}`)
	model := f.model(t, func(_ *http.Request, n int, _ phase25B234ModelRequest) phase25B234ModelReply {
		if n == 1 {
			time.Sleep(50 * time.Millisecond)
			return phase25B4ReplyJSON(phase25B4Reply{text: "虚构可用初稿。", missingKeyInformation: true, depth: "medium", actions: []json.RawMessage{task}}, false)
		}
		return phase25B234ModelReply{status: 503}
	})
	turn := f.secretaryTurn(t, "认真检查虚构事项", "")
	if turn.Turn.Reply != "虚构可用初稿。" {
		t.Errorf("failure lost draft=%q", turn.Turn.Reply)
	}
	if len(model.calls()) != 2 {
		t.Errorf("selfcheck retried calls=%d", len(model.calls()))
	}
}

func TestTriggeredSelfcheckCannotAddActions(t *testing.T) {
	original := json.RawMessage(`{"op":"create_task","title":"虚构原有事项"}`)
	extra := json.RawMessage(`{"op":"create_task","title":"虚构额外事项"}`)
	for _, tc := range []struct {
		name                    string
		triggerCheck            bool
		draft, checked          []json.RawMessage
		wantOriginal, wantExtra int
	}{
		{"valid_actions_without_selfcheck", false, []json.RawMessage{original, extra}, nil, 1, 1},
		{"original_action_unchanged", true, []json.RawMessage{original}, []json.RawMessage{original}, 1, 0},
		{"original_and_invented_action", true, []json.RawMessage{original}, []json.RawMessage{original, extra}, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := phase25B234NewFixture(t)
			g, refs := f.cardGroup(t, 3)
			f.card(t, g, refs, false)
			tier := "light"
			if tc.triggerCheck {
				tier = "medium"
			}
			model := f.model(t, func(_ *http.Request, n int, _ phase25B234ModelRequest) phase25B234ModelReply {
				if n == 1 {
					time.Sleep(50 * time.Millisecond)
					return phase25B4ReplyJSON(phase25B4Reply{text: "虚构初稿。", missingKeyInformation: tc.triggerCheck, depth: tier, actions: tc.draft}, false)
				}
				return phase25B4ReplyJSON(phase25B4Reply{text: "虚构检查稿。", actions: tc.checked}, true)
			})
			question := "新建虚构原有事项"
			if !tc.triggerCheck {
				question += "和虚构额外事项"
			}
			turn := f.secretaryTurn(t, question, tier)
			wantCalls, wantReply := 2, "虚构检查稿。"
			wantUsage := map[string]int{"secretary": 1, "selfcheck": 1}
			if !tc.triggerCheck {
				wantCalls, wantReply = 1, "虚构初稿。"
				wantUsage["selfcheck"] = 0
			}
			if len(model.calls()) != wantCalls || turn.Turn.Reply != wantReply {
				t.Errorf("calls=%d reply=%q want %d/%q", len(model.calls()), turn.Turn.Reply, wantCalls, wantReply)
			}
			for _, item := range []struct {
				title string
				want  int
			}{{"虚构原有事项", tc.wantOriginal}, {"虚构额外事项", tc.wantExtra}} {
				var count int
				if err := f.db.QueryRow(f.ctx, `SELECT count(*) FROM work_items WHERE owner_id=$1 AND kind='task' AND title=$2`, f.scope.OwnerID, item.title).Scan(&count); err != nil {
					t.Fatal(err)
				}
				if count != item.want {
					t.Errorf("task %q count=%d want %d", item.title, count, item.want)
				}
			}
			f.tierUsage(t, tier, wantUsage)
			f.assertRevisions(t, refs...)
		})
	}
}

func TestTriggeredSelfcheckUsesActualDraftDurationAndKeepsDraft(t *testing.T) {
	f := phase25B234NewFixture(t)
	g, refs := f.cardGroup(t, 3)
	f.card(t, g, refs, false)
	task := json.RawMessage(`{"op":"create_task","title":"虚构待核事项"}`)
	model := f.model(t, func(r *http.Request, n int, _ phase25B234ModelRequest) phase25B234ModelReply {
		if n == 1 {
			select {
			case <-time.After(150 * time.Millisecond):
			case <-r.Context().Done():
			}
			return phase25B4ReplyJSON(phase25B4Reply{text: "虚构快速初稿。", missingKeyInformation: true, depth: "medium", actions: []json.RawMessage{task}}, false)
		}
		select {
		case <-r.Context().Done():
			return phase25B234ModelReply{status: 503}
		case <-time.After(5 * time.Second):
			t.Error("selfcheck ignored actual draft-duration budget")
			return phase25B4ReplyJSON(phase25B4Reply{text: "虚构迟到修订。"}, true)
		}
	})
	start := time.Now()
	turn := f.secretaryTurn(t, "仔细看看虚构事项", "")
	if time.Since(start) > 2*time.Second {
		t.Errorf("selfcheck timeout too long: %s", time.Since(start))
	}
	if len(model.calls()) != 2 {
		t.Errorf("selfcheck attempts=%d", len(model.calls()))
	}
	if turn.Turn.Reply != "虚构快速初稿。" {
		t.Errorf("timeout lost draft=%s", turn.Turn.Reply)
	}
}

func TestTriggeredSelfcheckSkipRemovesOriginalAction(t *testing.T) {
	f := phase25B234NewFixture(t)
	g, refs := f.cardGroup(t, 3)
	f.card(t, g, refs, false)

	control := f.model(t, func(_ *http.Request, _ int, _ phase25B234ModelRequest) phase25B234ModelReply {
		return phase25B4ReplyJSON(phase25B4Reply{text: "虚构新建正控制。", actions: []json.RawMessage{json.RawMessage(`{"op":"create_task","title":"虚构动作正控制"}`)}}, false)
	})
	f.secretaryTurn(t, "新建虚构动作正控制", "light")
	var created int
	if err := f.db.QueryRow(f.ctx, `SELECT count(*) FROM work_items WHERE owner_id=$1 AND title='虚构动作正控制'`, f.scope.OwnerID).Scan(&created); err != nil {
		t.Fatal(err)
	}
	if created != 1 || len(control.calls()) != 1 {
		t.Fatalf("original create action not valid: count=%d calls=%d", created, len(control.calls()))
	}
	model := f.model(t, func(_ *http.Request, n int, _ phase25B234ModelRequest) phase25B234ModelReply {
		if n == 1 {
			time.Sleep(50 * time.Millisecond)
			return phase25B4ReplyJSON(phase25B4Reply{text: "虚构初稿。", missingKeyInformation: true, depth: "medium", actions: []json.RawMessage{json.RawMessage(`{"op":"create_task","title":"虚构应被撤掉的事项"}`)}}, false)
		}
		return phase25B4ReplyJSON(phase25B4Reply{text: "虚构撤掉动作。", actions: []json.RawMessage{json.RawMessage(`{"op":"skip"}`)}}, true)
	})
	turn := f.secretaryTurn(t, "认真处理虚构事项", "")
	if len(model.calls()) != 2 || turn.Turn.Reply != "虚构撤掉动作。" {
		t.Errorf("skip selfcheck not applied: calls=%d reply=%s", len(model.calls()), turn.Turn.Reply)
	}
	var count int
	if err := f.db.QueryRow(f.ctx, `SELECT count(*) FROM work_items WHERE owner_id=$1 AND title='虚构应被撤掉的事项'`, f.scope.OwnerID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Error("skipped original action executed")
	}
}
