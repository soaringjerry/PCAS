package teamtools

import (
	"fmt"
	"strings"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// FormatProgressStatus turns a live ToolProgress event into a warm, human-like
// Chinese status update suitable for Telegram and Web while the agent is
// actively searching, discovering clues, or consulting teammates.
func FormatProgressStatus(p ai.ToolProgress) string {
	if len(p.Calls) == 0 {
		return ""
	}
	if p.Phase == "done" {
		var highlights []string
		seen := map[string]bool{}
		for _, c := range p.Calls {
			if c.Error != "" || c.Summary == "" || c.Summary == "跳过重复查询" {
				continue
			}
			line := roleDisplayName(c.Role) + strings.TrimPrefix(c.Summary, roleDisplayName(c.Role))
			if !seen[line] {
				seen[line] = true
				highlights = append(highlights, clipRunes(line, 44))
			}
			if len(highlights) >= 2 {
				break
			}
		}
		if len(highlights) == 0 {
			return ""
		}
		return fmt.Sprintf("🔍 第 %d 轮进展：%s，正在交叉核对…", max(p.Round, 1), strings.Join(highlights, "；"))
	}
	if p.Phase != "calling" {
		return ""
	}
	if pre := strings.TrimSpace(p.Preamble); pre != "" {
		return "🔍 " + pre
	}
	var actions []string
	seen := map[string]bool{}
	add := func(label string) {
		if label != "" && !seen[label] {
			seen[label] = true
			actions = append(actions, label)
		}
	}
	for _, c := range p.Calls {
		switch c.Tool {
		case "archivist_read_evidence":
			add("让司卷翻看原始邮件/原话")
		case "archivist_search_memories":
			add("让司卷深查记忆库")
		case "archivist_browse_group":
			if c.Query != "" {
				add("让司卷翻看「" + clipRunes(c.Query, 12) + "」分组")
			} else {
				add("让司卷翻看记忆分组")
			}
		case "archivist_search_sources":
			add("让司卷全文搜原始资料")
		case "archivist_scan_sources":
			if strings.EqualFold(c.Query, "files") {
				add("让司卷盘点所有截图与附件")
			} else {
				add("让司卷全库盘点各渠道记录与邮件")
			}
		case "archivist_deep_research":
			add("让司卷深度盘点档案并交叉核对")
		case "archivist_read_persona":
			add("让司卷核对偏好与行为证据")
		case "scout_check_x":
			add("让驿使核对 X 动态")
		case "archivist_investigate_graph":
			add("让司卷在关系图谱上排查多跳暗线与洞察")
		case "self_read_diary":
			add("翻看自己的第一人称日记")
		case "scout_check_gmail":
			add("让驿使去查 Gmail 邮箱")
		case "scout_web_search", "web_search":
			add("让驿使联网查公开资料")
		case "scout_fetch_webpage":
			add("让驿使实时读取公开网页")
		case "butler_check_schedule":
			add("让度支核对日程与冲突")
		case "butler_check_context":
			add("让度支查看现场信号与建议")
		case "shopkeeper_inspect":
			add("向项目掌门调取进展与文档")
		case "consult_specialist":
			add("在后台做专项核查")
		default:
			add("正在查证相关资料")
		}
	}
	if len(actions) == 0 {
		return "🔍 我先去查一下相关资料，稍等我几秒～"
	}
	if len(actions) > 3 {
		actions = actions[:3]
	}
	if p.Round <= 1 {
		return "🔍 我先" + strings.Join(actions, "、") + "，稍等我几秒～"
	}
	return fmt.Sprintf("🔍 第 %d 轮继续查证：%s…", p.Round, strings.Join(actions, "、"))
}

// BuildTeamSummary distills raw multi-turn tool traces into one compact
// collapsible Chinese collaboration line (for Telegram & Web footers) plus
// structured TeamStep rows persisted with the turn for /observe & details view.
func BuildTeamSummary(traces []ai.ToolTrace) (string, []workspace.TeamStep) {
	if len(traces) == 0 {
		return "", nil
	}
	steps := make([]workspace.TeamStep, 0, len(traces))

	archRead, archMem, archGrp, archSrc, archScan, archDeep, archGraph := 0, 0, 0, 0, 0, 0, 0
	selfDiaryReads := 0
	scoutGmailLive, scoutGmailLocal, scoutGmailNew, scoutWeb, scoutFetch := 0, 0, 0, 0, 0
	butlerCount, shopCount := 0, 0
	var readPersona, checkedX bool
	consultRoles := []string{}
	seenConsult := map[string]bool{}

	for _, tr := range traces {
		if tr.Summary == "跳过重复查询" {
			continue
		}
		roleName := roleDisplayName(tr.Role)
		step := workspace.TeamStep{
			Round:       tr.Round,
			Role:        tr.Role,
			RoleName:    roleName,
			Tool:        tr.Tool,
			Reason:      tr.Reason,
			Summary:     tr.Summary,
			Count:       tr.Count,
			DurationMS:  tr.DurationMS,
			Error:       tr.Error,
			ErrorDetail: tr.ErrorDetail,
		}
		steps = append(steps, step)

		switch tr.Tool {
		case "archivist_read_evidence":
			archRead += max(tr.Count, 1)
		case "archivist_search_memories":
			archMem++
		case "archivist_browse_group":
			archGrp++
		case "archivist_search_sources":
			archSrc++
		case "archivist_scan_sources":
			archScan++
		case "archivist_deep_research":
			archDeep++
		case "archivist_read_persona":
			readPersona = true
		case "scout_check_x":
			checkedX = true
		case "archivist_investigate_graph":
			archGraph++
		case "scout_check_gmail":
			if strings.Contains(tr.Summary, "实时") {
				scoutGmailLive++
			} else {
				scoutGmailLocal++
			}
			if idx := strings.Index(tr.Summary, "新入库 "); idx >= 0 {
				var n int
				_, _ = fmt.Sscanf(tr.Summary[idx+len("新入库 "):], "%d", &n)
				scoutGmailNew += n
			}
		case "scout_web_search", "web_search":
			scoutWeb++
		case "scout_fetch_webpage":
			scoutFetch++
		case "butler_check_schedule", "butler_check_context":
			butlerCount++
		case "self_read_diary":
			selfDiaryReads++
		case "shopkeeper_inspect":
			shopCount++
		case "consult_specialist":
			if tr.Error == "" && !seenConsult[roleName] {
				seenConsult[roleName] = true
				consultRoles = append(consultRoles, roleName)
			}
		}
	}
	if len(steps) == 0 {
		return "", nil
	}

	var parts []string
	var archParts []string
	if readPersona {
		archParts = append(archParts, "核对了偏好与行为证据")
	}
	if archDeep > 0 {
		archParts = append(archParts, fmt.Sprintf("深度研判了 %d 次档案", archDeep))
	}
	if archGraph > 0 {
		archParts = append(archParts, fmt.Sprintf("查了 %d 次关系图谱", archGraph))
	}
	if archScan > 0 {
		archParts = append(archParts, fmt.Sprintf("全库盘点了 %d 次", archScan))
	}
	if archRead > 0 {
		archParts = append(archParts, fmt.Sprintf("翻看了 %d 份原文", archRead))
	}
	if archSrc > 0 {
		archParts = append(archParts, fmt.Sprintf("全文搜了 %d 次资料", archSrc))
	}
	if archGrp > 0 {
		archParts = append(archParts, fmt.Sprintf("翻了 %d 个分组", archGrp))
	}
	if archMem > 0 {
		archParts = append(archParts, fmt.Sprintf("检索了 %d 次记忆", archMem))
	}
	if len(archParts) > 0 {
		parts = append(parts, "司卷"+strings.Join(archParts, "、"))
	}

	var scoutParts []string
	if checkedX {
		scoutParts = append(scoutParts, "查了 X 动态")
	}
	if scoutGmailLive > 0 {
		if scoutGmailNew > 0 {
			scoutParts = append(scoutParts, fmt.Sprintf("实时查了 Gmail（新入库 %d 封）", scoutGmailNew))
		} else {
			scoutParts = append(scoutParts, "实时查了 Gmail")
		}
	} else if scoutGmailLocal > 0 {
		scoutParts = append(scoutParts, "查了已同步 Gmail")
	}
	if scoutWeb > 0 {
		scoutParts = append(scoutParts, fmt.Sprintf("联网查了 %d 次公开资料", scoutWeb))
	}
	if scoutFetch > 0 {
		scoutParts = append(scoutParts, fmt.Sprintf("实时读取了 %d 个公开网页", scoutFetch))
	}
	if len(scoutParts) > 0 {
		parts = append(parts, "驿使"+strings.Join(scoutParts, "、"))
	}

	if butlerCount > 0 {
		parts = append(parts, "度支核对了日程与现场")
	}
	if shopCount > 0 {
		parts = append(parts, fmt.Sprintf("调取了 %d 个项目掌门资料", shopCount))
	}
	if selfDiaryReads > 0 {
		parts = append(parts, "翻看了个人日记")
	}
	if len(consultRoles) > 0 {
		parts = append(parts, strings.Join(consultRoles, "/")+"已完成后台专项核查")
	}
	if len(parts) == 0 {
		return "", steps
	}
	return "🤝 本轮协作：" + strings.Join(parts, " · "), steps
}
