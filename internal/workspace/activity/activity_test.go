package activity

import (
	"testing"
	"time"
)

var at = time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)

func TestFailuresAreOneLineForEachReason(t *testing.T) {
	lines := Problems([]Failure{{Code: "provider_not_configured", Count: 2, At: at}, {Code: "handler_not_configured", Count: 1, At: at.Add(time.Hour)}, {Code: "model_call_failed", Count: 1, At: at}})
	if len(lines) != 2 {
		t.Fatalf("%+v", lines)
	}
	for _, line := range lines {
		if line.ID == "problem:还没配置处理它的模型" && (line.Text != "有 3 项整理没做完：还没配置处理它的模型" || line.At != at.Add(time.Hour).Format(time.RFC3339Nano)) {
			t.Fatalf("%+v", line)
		}
	}
}

func TestAJobSaysWhatItDoesAndHowABlockedOneGoesOn(t *testing.T) {
	j := Job("j", "source.extract:12", "blocked", "model_output_invalid", "周报", at, at)
	if j.Title != "从资料里读出要点" || j.Status != "failed" || j.Detail != "「周报」 · 模型的输出没看懂" || j.Recovery != "可以直接重试" || j.NextRunAt != "" {
		t.Fatalf("%+v", j)
	}
	if q := Job("q", "memory.summary", "queued", "", "", at, at.Add(time.Hour)); q.Status != "queued" || q.NextRunAt == "" || q.Detail != "" {
		t.Fatalf("%+v", q)
	}
}

func TestBlockedJobsIdentifyTheStageAndOfferRetryForInvalidOutput(t *testing.T) {
	for _, tc := range []struct{ stage, code, title, problem string }{
		{"memory.butler:mail", "butler_output_invalid", "邮件与账单巡查", "管家草稿格式不符合要求"},
		{"memory.persona:refresh", "persona_output_invalid", "更新深层画像", "模型的输出格式不符合要求"},
		{"memory.graph_weave:2:batch", "graph_weave_output_invalid", "编织关系图谱", "模型的输出格式不符合要求"},
		{"memory.graph_detective:batch", "graph_detective_output_invalid", "图谱线索巡查", "模型的输出格式不符合要求"},
		{"memory.date_tidy", "date_tidy_output_invalid", "后台整理", "模型的输出格式不符合要求"},
		{"memory.topic_project", "topic_project_output_invalid", "后台整理", "模型的输出格式不符合要求"},
	} {
		j := Job("j", tc.stage, "blocked", tc.code, "", at, at)
		if j.Title != tc.title || j.Detail != tc.problem || j.Recovery != "可以直接重试" {
			t.Errorf("%s: %+v", tc.stage, j)
		}
	}
	if j := Job("j", "memory.butler:mail", "blocked", "provider_not_configured", "", at, at); j.Recovery != "配置对应模型或处理器后重试" {
		t.Fatal(j)
	}
	if j := Job("j", "source.embed", "blocked", "vault_cloud_blocked", "重要通知", at, at); j.Detail != "「重要通知」 · 已由保险库隐私保护拦截（禁止发往云端）" || j.Recovery != "仅允许本地模型处理；可在资料库调整隐私抽屉、配置本地模型，或直接忽略报错" {
		t.Fatalf("unexpected vault_cloud_blocked job copy: %+v", j)
	}
}

func TestTheLinesOfAwayTimeNameWhatHappened(t *testing.T) {
	if a := SourcesFinished("2026-03-01", at, 3, "合同"); a.Text != "整理好了「合同」等 3 份资料" || a.ID != "sources:2026-03-01" {
		t.Fatalf("%+v", a)
	}
	if a := SourcesFinished("2026-03-01", at, 1, "合同"); a.Text != "整理好了「合同」" {
		t.Fatalf("%+v", a)
	}
	if a := Reminded("t", "due", at, "交房租", "到期了", at); a.To != "/t/t" || a.Text != "提醒了你「交房租」：到期了" {
		t.Fatalf("%+v", a)
	}
	if AgentNote("codex", "gpt") != "ChatGPT 订阅 · gpt" || AgentNote("siwc", "x") != "" || AgentNote("openai", "m") != "通用 API · m" {
		t.Fatal("agent notes")
	}
}

func TestTheLibraryNamesWhereMaterialCameFrom(t *testing.T) {
	if s := SourceGroup("import:a", "", "", 40, at, false, true); s.Name != "导入的聊天记录" || s.Status != "connected" {
		t.Fatalf("%+v", s)
	}
	if s := SourceGroup("f", " ", "", 1, at, false, true); s.Name != "没有标题的资料" || s.Status != "syncing" || !s.Single {
		t.Fatalf("%+v", s)
	}
	if s := SourceGroup("said", "", "", 9, at, true, false); s.Kind != "said" || s.Status != "failed" {
		t.Fatalf("%+v", s)
	}
}
