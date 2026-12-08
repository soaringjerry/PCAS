package connectors

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/worker"
)

// conversationStage starts the stage of a conversation's extraction job.
const conversationStage = "source.extract:conversation:"

// Describe sets what an import is doing now and its error in the owner's
// words. stage is the stage of a running job of the import, or empty;
// budgetWait is true when its organizing waits for the next budget day.
func Describe(b *ImportBatch, stage string, budgetWait bool) {
	if b.ErrorCode != "" {
		b.Error = ImportError(b.ErrorCode)
	}
	switch {
	case b.State == "paused":
		b.Activity = "paused"
	case b.State == "failed":
		b.Activity = "failed"
	case b.State == "importing":
		b.Activity = "storing"
	case strings.HasPrefix(stage, conversationStage):
		b.Activity = "organizing"
	case stage == "source.chunk":
		b.Activity = "preparing"
	case stage == "source.embed":
		b.Activity = "vectorizing"
	case stage == "source.tokenize" || stage == "memory.summary":
		b.Activity = "indexing"
	case b.Prepared < b.Stored:
		b.Activity = "preparing"
	case b.OrganizeLater:
		b.Activity = "held"
	case b.OrganizingFailed > 0:
		b.Activity = "organizing_failed"
	case budgetWait && b.Organized < b.Total:
		b.Activity = "budget_wait"
	case b.Organized < b.Total:
		b.Activity = "queued"
	case b.Indexed < b.Total:
		b.Activity = "indexing"
	case b.Vectorized < b.Total:
		b.Activity = "vectorizing"
	default:
		b.Activity = "complete"
	}
}

// ImportError is the error of an import in the owner's words.
func ImportError(code string) string {
	switch code {
	case "import_storage_failed":
		return "保存中断了，已存好的记录仍在，请点继续重试。"
	case "import_source_missing":
		return "原始文件已不可用，请重新上传导出文件。"
	}
	return (&ArchiveError{Code: code}).Message()
}

// ErrImportNotActive is a pause of an import that is not storing, or a
// resume of one that is neither paused nor failed.
var ErrImportNotActive = &ArchiveError{Code: "import_not_active"}

// ChangeImport checks a pause or a resume of an import in its state and
// returns the state it goes to.
func ChangeImport(state string, pause bool) (string, error) {
	if pause {
		if state != "importing" {
			return "", ErrImportNotActive
		}
		return "paused", nil
	}
	if state != "paused" && state != "failed" {
		return "", ErrImportNotActive
	}
	return "importing", nil
}

// FailureCode names the failure of an archive import. failed is false when
// the import did not fail: it lost its lease, or its own context ended. A
// stopped worker ends the context, and the database driver can then return
// an error that does not wrap the context's error. Such an import is tried
// again; it is not a storage failure.
func FailureCode(contextErr, err error) (code string, failed bool) {
	if err == nil || contextErr != nil || errors.Is(err, worker.ErrLeaseLost) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "", false
	}
	code = "import_storage_failed"
	var failure *ArchiveError
	if errors.As(err, &failure) {
		code = failure.Code
	}
	if errors.Is(err, memory.ErrNotFound) {
		code = "import_source_missing"
	}
	return code, true
}

// CheckConfiguration checks a connection: a name, a known kind, a sync
// interval from 15 seconds to a day, a plain web address for HTTP/ICS/Yufolo poll
// connectors, host/username for IMAP, and a token named in a PCAS_CONNECTOR_ env var.
func CheckConfiguration(in ConfigureRequest) error {
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 200 || in.IntervalSeconds < 15 || in.IntervalSeconds > 86400 {
		return memory.ErrInvalid
	}
	switch in.Kind {
	case "webhook", "im", "phone":
		if in.URL != "" || in.TokenEnv != "" {
			return memory.ErrInvalid
		}
	case "folder":
		if in.URL != "" || in.TokenEnv != "" {
			return memory.ErrInvalid
		}
	case "poll", "calendar_ics":
		raw := in.URL
		if in.Kind == "calendar_ics" && strings.HasPrefix(strings.ToLower(raw), "webcal://") {
			raw = "https://" + raw[len("webcal://"):]
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Fragment != "" || len(in.URL) > 4096 {
			return memory.ErrInvalid
		}
	case "yufolo":
		if in.URL != "" {
			u, err := url.Parse(in.URL)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Fragment != "" || len(in.URL) > 4096 {
				return memory.ErrInvalid
			}
		} else if in.TokenEnv != "" {
			return memory.ErrInvalid
		}
	case "email_imap":
		host, _ := in.Config["host"].(string)
		username, _ := in.Config["username"].(string)
		mailbox, _ := in.Config["mailbox"].(string)
		if strings.TrimSpace(host) == "" || strings.TrimSpace(username) == "" || strings.TrimSpace(in.TokenEnv) == "" {
			return memory.ErrInvalid
		}
		if hasIMAPControl(host) || hasIMAPControl(username) || hasIMAPControl(mailbox) || isBlockedHostLiteral(host) {
			return memory.ErrInvalid
		}
		if ps, ok := in.Config["port"].(string); ok && strings.TrimSpace(ps) != "" {
			if pn, err := strconv.Atoi(strings.TrimSpace(ps)); err != nil || pn <= 0 || pn >= 65536 {
				return memory.ErrInvalid
			}
		} else if pf, ok := in.Config["port"].(float64); ok && (pf <= 0 || pf >= 65536) {
			return memory.ErrInvalid
		}
		if in.URL != "" {
			return memory.ErrInvalid
		}
	default:
		return memory.ErrInvalid
	}
	if in.TokenEnv != "" && (!strings.HasPrefix(in.TokenEnv, "PCAS_CONNECTOR_") || strings.ContainsAny(in.TokenEnv, " \n\r=\x00")) {
		return memory.ErrInvalid
	}
	return nil
}

// What an import says about its records, in the owner's words.
const (
	GapParsing     = "原始归档已保留，记录正在后台解析；处理进度可在来源中查看"
	GapBlocked     = "已删除的来源被阻止重新导入"
	GapArchiveGone = "原始归档因包含已删除内容而清理；其余独立记录可展开"
)
