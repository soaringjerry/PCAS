// Package activity puts background work into the owner's words: the jobs
// list of the library, the home page's "while you were away" lines, and
// the notes of the configured agents. The raw stage names and error codes
// stay in the database and the logs. Storage reads the rows.
package activity

import (
	"fmt"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/workspace"
)

// JobTitle is what a processing stage does, in the owner's words.
func JobTitle(stage string) string {
	switch strings.SplitN(stage, ":", 2)[0] {
	case "probe":
		return "连通性探针"
	case "web_search":
		return "外部联网搜索"
	case "source.parse":
		return "读取附件"
	case "source.chunk":
		return "切分原文"
	case "source.extract":
		return "从资料里读出要点"
	case "source.embed", "memory.embed":
		return "建立语义索引"
	case "source.tokenize", "memory.index":
		return "建立检索索引"
	case "memory.summary":
		return "更新摘要"
	case "memory.butler":
		return "邮件与账单巡查"
	case "memory.persona":
		return "更新深层画像"
	case "memory.graph_weave":
		return "编织关系图谱"
	case "memory.graph_detective":
		return "图谱线索巡查"
	}
	return "后台整理"
}

// JobProblem is why a job did not finish, in the owner's words.
func JobProblem(code string) string {
	switch code {
	case "provider_not_configured", "handler_not_configured":
		return "还没配置处理它的模型"
	case "provider_unavailable":
		return "模型通道暂时不可用；稍后会自动再试，若已停住请检查连接后点重试"
	case "provider_rate_limited":
		return "模型触发限流或配额保护，已自动冷却排队等待"
	case "interactive_busy":
		return "前台对话进行中，后台排队礼让"
	case "budget_deferred":
		return "今天的预算已用完，明天会继续；需要现在处理可提高每日预算"
	case "archive_redacted", "source_unavailable":
		return "原文已经删除"
	case "attempts_exhausted", "processing_failed":
		return "试了几次没成功"
	case "provider_recovery_exhausted":
		return "多次自动恢复仍未成功，已暂停等待处理"
	case "provider_recovery_budget_exhausted":
		return "自动恢复预算已耗尽，已暂停等待处理"
	case "file_parse_failed":
		return "附件或音频解析失败"
	case "dismissed_by_user":
		return "已手动忽略"
	case "model_call_failed":
		return "模型调用没成功"
	case "model_output_invalid":
		return "模型的输出没看懂"
	case "butler_output_invalid":
		return "管家草稿格式不符合要求"
	case "persona_output_invalid", "graph_weave_output_invalid", "graph_detective_output_invalid", "date_tidy_output_invalid", "topic_project_output_invalid":
		return "模型的输出格式不符合要求"
	case "vault_cloud_blocked":
		return "已由保险库隐私保护拦截（禁止发往云端）"
	}
	return "没做完"
}

// Job is one processing job as the library lists it. source is the title of
// its source, or empty. A blocked job says how it can go on.
func Job(id, stage, state, code, source string, created, next time.Time) workspace.Job {
	j := workspace.Job{ID: id, Title: JobTitle(stage), Trigger: "资料处理", CreatedAt: created.Format(time.RFC3339Nano)}
	j.Status = map[string]string{"done": "done", "queued": "queued", "leased": "running", "blocked": "failed", "failed": "failed"}[state]
	var detail []string
	if source != "" {
		detail = append(detail, "「"+source+"」")
	}
	if code != "" {
		detail = append(detail, JobProblem(code))
	}
	j.Detail = strings.Join(detail, " · ")
	if state == "queued" {
		j.NextRunAt = next.Format(time.RFC3339Nano)
	}
	if state == "blocked" {
		j.Recovery = "配置对应模型或处理器后重试"
		if code == "model_call_failed" || strings.HasSuffix(code, "_output_invalid") {
			j.Recovery = "可以直接重试"
		} else if code == "provider_recovery_exhausted" || code == "provider_recovery_budget_exhausted" {
			j.Recovery = "通道恢复后可直接点重试，不需要的话也可点忽略"
		} else if code == "vault_cloud_blocked" {
			j.Recovery = "仅允许本地模型处理；可在资料库调整隐私抽屉、配置本地模型，或直接忽略报错"
		}
	}
	return j
}

// NoticeJob is a reminder that was made, as the library lists it.
func NoticeJob(id, reason string, created time.Time) workspace.Job {
	return workspace.Job{ID: id, Title: "事项提醒", Trigger: "条件与时间", Status: "done", Detail: reason, CreatedAt: created.Format(time.RFC3339Nano)}
}

// ReviewJob is a daily review, as the library lists it.
func ReviewJob(id string, pending int, created time.Time) workspace.Job {
	return workspace.Job{ID: id, Title: "每日整理", Trigger: "定时检查", Status: "done", Detail: fmt.Sprintf("有 %d 条拿不准的等你确认", pending), CreatedAt: created.Format(time.RFC3339Nano)}
}

// AgentNote is the line under a configured agent: its channel and model.
func AgentNote(protocol, model string) string {
	switch protocol {
	case "codex":
		return "ChatGPT 订阅 · " + model
	case "siwc":
		return ""
	}
	return "通用 API · " + model
}

// SourcesFinished is the line of the sources finished on one day.
func SourcesFinished(day string, at time.Time, count int, title string) workspace.Activity {
	text := "整理好了「" + title + "」"
	if count > 1 {
		text = fmt.Sprintf("整理好了「%s」等 %d 份资料", title, count)
	}
	return workspace.Activity{ID: "sources:" + day, At: at.UTC().Format(time.RFC3339Nano), Text: text, To: "/library?tab=sources"}
}

// Failure is the count of jobs that stopped with one code.
type Failure struct {
	Code  string
	Count int
	At    time.Time
}

// Problems are the lines of the jobs that stopped, one for each reason.
// Several codes share a reason.
func Problems(failures []Failure) []workspace.Activity {
	latest := map[string]time.Time{}
	counts := map[string]int{}
	for _, f := range failures {
		reason := JobProblem(f.Code)
		counts[reason] += f.Count
		if f.At.After(latest[reason]) {
			latest[reason] = f.At
		}
	}
	out := []workspace.Activity{}
	for reason, at := range latest {
		out = append(out, workspace.Activity{ID: "problem:" + reason, At: at.UTC().Format(time.RFC3339Nano), Text: fmt.Sprintf("有 %d 项整理没做完：%s", counts[reason], reason), To: "/library?tab=sources", Failed: true})
	}
	return out
}

// Reminded is the line of a reminder of a task.
func Reminded(thing, trigger string, due time.Time, title, reason string, at time.Time) workspace.Activity {
	return workspace.Activity{ID: "notice:" + thing + ":" + trigger + ":" + due.UTC().Format(time.RFC3339), At: at.UTC().Format(time.RFC3339Nano), Text: "提醒了你「" + title + "」：" + reason, To: "/t/" + thing}
}

// Reviewed is the line of a daily review that left memories to confirm.
func Reviewed(due time.Time, pending int, at time.Time) workspace.Activity {
	return workspace.Activity{ID: "review:" + due.UTC().Format(time.RFC3339), At: at.UTC().Format(time.RFC3339Nano), Text: fmt.Sprintf("每日整理：有 %d 条拿不准的等你确认", pending)}
}

// SourceGroup is one entry of the library's list of where material came
// from: an import, what was said to the secretary, written notes, quick
// notes, Telegram, or a single document. Background work on some of many
// originals says nothing about the entry; only a single document reports
// it. A stopped job reports its gap.
func SourceGroup(id, title, archive string, items int, at time.Time, blocked, pending bool) workspace.Source {
	source := workspace.Source{ID: id, ItemCount: items, Status: "connected", LastSyncAt: at.UTC().Format(time.RFC3339Nano)}
	switch {
	case strings.HasPrefix(id, "import:"):
		source.Kind, source.Name = "import", archive
		if source.Name == "" {
			source.Name = "导入的聊天记录"
		}
	case id == "said":
		source.Kind, source.Name = "said", "跟秘书说的话"
	case id == "memory-input":
		source.Kind, source.Name = "note", "添加记忆时写的话"
	case id == "capture":
		source.Kind, source.Name = "capture", "快速记录"
	case id == "telegram":
		source.Kind, source.Name = "telegram", "从 Telegram 发来的"
	case id == "gmail":
		source.Kind, source.Name = "email", "Gmail 同步邮件"
	case id == "email-import":
		source.Kind, source.Name = "email", "导入的邮件"
	case strings.HasPrefix(id, "connection:"):
		source.Kind, source.Name = "connector", strings.TrimSpace(archive)
		if source.Name == "" {
			source.Name = "实时接入通道"
		}
	default:
		source.Kind, source.Name, source.Single = "file", title, true
		if strings.TrimSpace(source.Name) == "" {
			source.Name = "没有标题的资料"
		}
	}
	if pending && source.Single {
		source.Status, source.Note = "syncing", "原文可读，还在处理"
	}
	if blocked {
		source.Status, source.Note = "failed", "原文可读，部分处理未完成；展开后台任务查看缺口"
	}
	return source
}

// EnrichChannelSource parses structured email metadata headers (if present),
// builds a clean body-first excerpt, and maps raw job error codes to owner words.
func EnrichChannelSource(item *workspace.ChannelSourceItem, rawBody string) {
	if item.JobError != "" {
		item.JobError = JobProblem(item.JobError)
	}
	lines := strings.Split(strings.ReplaceAll(rawBody, "\r\n", "\n"), "\n")
	var bodyLines []string
	inHeader := true
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if inHeader {
			switch {
			case strings.HasPrefix(line, "主题："):
				continue
			case strings.HasPrefix(line, "发件人："):
				if item.From == "" {
					item.From = strings.TrimSpace(strings.TrimPrefix(line, "发件人："))
				}
				continue
			case strings.HasPrefix(line, "收件人："):
				if item.To == "" {
					item.To = strings.TrimSpace(strings.TrimPrefix(line, "收件人："))
				}
				continue
			case strings.HasPrefix(line, "时间："):
				continue
			case strings.HasPrefix(line, "附件："):
				rawAtt := strings.TrimSpace(strings.TrimPrefix(line, "附件："))
				if rawAtt != "" && len(item.Attachments) == 0 {
					for _, part := range strings.Split(rawAtt, ",") {
						if p := strings.TrimSpace(part); p != "" {
							item.Attachments = append(item.Attachments, p)
						}
					}
				}
				continue
			case line == "":
				inHeader = false
				continue
			default:
				inHeader = false
			}
		}
		if line != "" {
			bodyLines = append(bodyLines, line)
		}
	}
	excerpt := strings.Join(bodyLines, " ")
	if excerpt == "" {
		excerpt = strings.TrimSpace(rawBody)
	}
	excerpt = strings.Join(strings.Fields(excerpt), " ")
	if runes := []rune(excerpt); len(runes) > 220 {
		excerpt = string(runes[:220]) + "…"
	}
	item.Excerpt = excerpt
}
