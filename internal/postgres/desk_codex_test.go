package postgres

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/testsupport"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestCodexSecretaryAndLegacyFormats(t *testing.T) {
	dir := t.TempDir()
	binary := writePostgresCodexHelper(t, dir, "fake-codex", "secretary-formats", map[string]string{
		"due": testsupport.DateFromToday(t, "Asia/Shanghai", 1, 15, 0).Format("2006-01-02T15:04"),
	})
	exerciseCodexFormats(t, binary, filepath.Join(dir, "home"), false)
}

// Explicit opt-in only: use a disposable Codex home with a developer's login
// and PCAS_TEST_DATABASE_URL pointing to a disposable database. All input is synthetic.
func TestLiveCodexSecretaryAndLegacyFormats(t *testing.T) {
	home := os.Getenv("PCAS_LIVE_CODEX_HOME")
	if home == "" {
		t.Skip("requires a dedicated PCAS_LIVE_CODEX_HOME")
	}
	exerciseCodexFormats(t, os.Getenv("PCAS_LIVE_CODEX_BINARY"), home, true)
}

func exerciseCodexFormats(t *testing.T, binary, home string, live bool) {
	t.Helper()
	s := testStore(t)
	scope := owner()
	c, err := ai.NewCodex(binary, home)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	models, err := ai.Load("", c)
	if err != nil {
		t.Fatal(err)
	}
	models.Config.Extraction = "chatgpt"
	s.SetModels(models)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	workspaceCommand(t, s, scope, workspace.Command{Type: "updateSettings", Patch: kernel.JSON(map[string]string{"timezone": "Asia/Shanghai", "city": "上海"})})
	req := turnRequest("明天下午三点给张三回邮件")
	req.AgentID = "chatgpt"
	expected := testsupport.DateFromToday(t, "Asia/Shanghai", 1, 15, 0)
	if live {
		var prompt string
		err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			context, err := s.SecretaryContextTx(ctx, tx, scope, req, string(memory.NewID()))
			if err != nil {
				return err
			}
			prompt, _, err = s.SecretaryPrompt(ctx, tx, scope, req, &context, s.Recall)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		raw, err := models.GenerateWithSearchSchema(ctx, "chatgpt", prompts.Must("secretary").Text(), prompt, prompts.MustSchema("secretary-output").Bytes())
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := secretary.ParseOutput(raw.Text)
		if !json.Valid([]byte(raw.Text)) || err != nil || len(parsed.Actions) != 1 || parsed.Actions[0].Op != "create_task" {
			t.Fatal("live output was not a JSON task")
		}
		t.Logf("raw secretary: valid_json=true create_task=1 seconds=%.1f", time.Since(start).Seconds())
	}
	start := time.Now()
	out, err := s.DeskTurn(ctx, scope, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.State.Tasks) != 1 || len(out.Turn.Receipts) != 1 || out.Turn.Receipts[0].Op != "create_task" || out.Turn.Receipts[0].Status != "done" {
		t.Fatal("Codex task did not execute")
	}
	task := out.State.Tasks[0]
	due, err := time.Parse(time.RFC3339, task.Due)
	if err != nil || !due.Equal(expected) || !strings.Contains(task.Title, "张三") {
		t.Fatal("wrong task or local due time")
	}
	if len(task.Triggers) != 1 || task.Triggers[0].Offset != "-30m" || task.Triggers[0].NextAt != expected.Add(-30*time.Minute).UTC().Format(time.RFC3339) || !task.Triggers[0].Active {
		t.Fatal("missing default reminder")
	}
	t.Logf("DeskTurn: create_task=done due=%s reminder=%s seconds=%.1f", task.Due, task.Triggers[0].NextAt, time.Since(start).Seconds())
	if live {
		start = time.Now()
		weatherReq := turnRequest("今天天气怎么样")
		weatherReq.AgentID = "chatgpt"
		weather, err := s.DeskTurn(ctx, scope, weatherReq)
		if err != nil || strings.TrimSpace(weather.Turn.Reply) == "" || len(weather.Turn.Receipts) != 0 || strings.Contains(weather.Turn.Reply, "模型没有响应") || json.Valid([]byte(weather.Turn.Reply)) {
			t.Fatal("weather did not return a normal reply")
		}
		t.Logf("weather: reply_nonempty=true actions=0 capture=0 seconds=%.1f", time.Since(start).Seconds())
	}
	for _, format := range []string{"纯文本", "JSON 对象，包含 draft 字符串字段"} {
		st := workspaceCommand(t, s, scope, workspace.Command{Type: "requestRun", ThingID: task.ID, AgentID: "chatgpt", Kind: "draft", Prompt: "起草一句礼貌邮件，只输出" + format})
		runID := st.Runs[0].ID
		if err := s.runAgentOnce(ctx); err != nil {
			t.Fatal(err)
		}
		st, err = s.Snapshot(ctx, scope)
		if err != nil {
			t.Fatal(err)
		}
		var run workspace.Run
		for _, candidate := range st.Runs {
			if candidate.ID == runID {
				run = candidate
			}
		}
		if run.Status != "done" || run.Output == "" {
			t.Fatal("Codex run did not complete")
		}
		wantJSON := strings.HasPrefix(format, "JSON")
		if json.Valid([]byte(run.Output)) != wantJSON {
			t.Fatal("run output did not follow requested format")
		}
		t.Logf("assistant run: status=done json=%t", wantJSON)
	}
}
