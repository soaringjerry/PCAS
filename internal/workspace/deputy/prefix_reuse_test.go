package deputy

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

type sharedProjectStore struct{ *requestStore }

func (s *sharedProjectStore) Documents(_ context.Context, item workspace.Item, _ string) ([]workspace.Doc, []memory.Ref, error) {
	return []workspace.Doc{{ID: "doc", Title: "参考资料", Body: "正文" + item.Title, Version: 1}}, nil, nil
}

func (s *sharedProjectStore) StartUse(context.Context) (contextbuilder.UseContext, error) {
	return contextbuilder.UseContext{Ready: true, Rules: []workspace.Memory{supplemental("rule", "共同规则")}, Handover: workspace.Handover{Body: "共同交接"}}, nil
}

func (s *sharedProjectStore) ContextAnchor(context.Context, string, workspace.Agent, *string) (roles.ContextAnchor, error) {
	return roles.ContextAnchor{PersonaBrief: "共享画像", LatestPlace: "当前位置"}, nil
}

func TestDeputyAnswerReusesProjectPrefixAcrossTasks(t *testing.T) {
	s := &sharedProjectStore{newRequestStore()}
	s.items["project"] = workspace.Item{ID: "project", Kind: "project", Name: "示例项目"}
	var previous string
	for _, title := range []string{"甲任务", "乙任务", "改写任务"} {
		s.items[title] = workspace.Item{ID: title, Title: title, ProjectID: "project", Kind: "task"}
		now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
		cmd := workspace.Command{ThingID: title, AgentID: "a", Kind: "draft", Prompt: "写初稿"}
		if title == "改写任务" {
			cmd.Kind, cmd.DocumentID, cmd.BaseVersion = "revise", "22222222-2222-4222-8222-222222222222", 2
			s.docs[cmd.DocumentID] = workspace.Doc{ID: cmd.DocumentID, ThingID: title, Version: 3}
		}
		if err := Request(t.Context(), s, cmd, nil, now, now); err != nil {
			t.Fatal(err)
		}
		run := *s.inserted
		answer := AnswerRequest("owner", "token", Snapshot{Run: run, RawPrompt: run.Brief})
		prefix := answer.ModelInput[:answer.CachePrefixBytes]
		if !strings.Contains(prefix, "共同规则") || !strings.Contains(prefix, "共同交接") || strings.Contains(prefix, title) {
			t.Errorf("invalid cross-task prefix (%d bytes)", len(prefix))
		}
		if previous != "" && prefix != previous {
			t.Error("prefix changed between tasks")
		}
		if !strings.Contains(prefix, "共享画像") || !strings.Contains(run.Brief[run.CachePrefixBytes:], "当前位置") {
			t.Fatal("anchor on wrong side of boundary")
		}
		previous = prefix
		task := HeavyTask(run)
		if cmd.Kind == "revise" && (!strings.Contains(task, "旧的正文") || strings.Contains(prefix, "旧的正文")) {
			t.Fatal("revision base missing from task or in prefix")
		}
		if !strings.Contains(task, "正文"+title) || strings.Contains(task, "共同交接") {
			t.Fatal("reader lost task or included memory")
		}
		use, _ := s.StartUse(t.Context())
		RefreshMemory(&run, use)
		if run.Brief != answer.ModelInput || run.CachePrefixBytes != answer.CachePrefixBytes {
			t.Fatal("unchanged memory altered the brief")
		}
		use.Handover.Body = "更新后的交接"
		use.Supplemental = []workspace.Memory{supplemental("extra", "动态资料")}
		RefreshMemory(&run, use)
		if run.MemoryContextRange == nil || !strings.Contains(run.Brief[:run.CachePrefixBytes], use.Handover.Body) || !strings.Contains(run.Brief[run.CachePrefixBytes:run.MemoryContextRange[1]], "动态资料") || HeavyTask(run) != task {
			t.Fatal("refresh lost task or used stale memory offsets")
		}
	}
}

func TestNewlyAvailableMemoryPrecedesQueuedTask(t *testing.T) {
	s := newRequestStore()
	if err := runRequest(s, workspace.Command{Kind: "draft", Prompt: "写初稿"}); err != nil {
		t.Fatal(err)
	}
	run := s.inserted
	task := HeavyTask(*run)
	if !strings.Contains(task, s.items[requestItem].Title) {
		t.Fatal("reader lost task in fallback mode")
	}
	RefreshMemory(run, contextbuilder.UseContext{Ready: true, Handover: workspace.Handover{Body: "新交接"}})
	prefix := run.Brief[:run.CachePrefixBytes]
	if !strings.Contains(prefix, "新交接") || strings.Contains(prefix, s.items[requestItem].Title) || task != HeavyTask(*run) {
		t.Fatal("refresh failed to insert the current state before the task")
	}
}
