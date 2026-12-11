package workspace

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
)

var selfSlug = map[string]struct {
	file  string
	title string
}{
	"self:rule":     {file: "rules.md", title: "对助手的要求"},
	"self:identity": {file: "identity.md", title: "身份与背景"},
	"self:taste":    {file: "preferences.md", title: "口味与偏好"},
	"self:goal":     {file: "goals.md", title: "目标与方向"},
}

var layerLabel = map[string]string{
	"semantic":  "语义状态",
	"episodic":  "情节经历",
	"reference": "参考资料",
}

func safeFilename(name string, fallback string) string {
	s := strings.TrimSpace(name)
	repl := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "", "\"", "", "<", "", ">", "", "|", "-", "\n", " ", "\r", " ")
	s = strings.TrimSpace(repl.Replace(s))
	if s == "" {
		return fallback
	}
	r := []rune(s)
	if len(r) > 48 {
		s = string(r[:48])
	}
	return s
}

func writeZipFile(zw *zip.Writer, path string, content string) error {
	w, err := zw.Create(path)
	if err != nil {
		return err
	}
	_, err = w.Write([]byte(content))
	return err
}

// ExportKnowledgeZip renders the virtual knowledge repository into a clean,
// Obsidian/GitHub-compatible Markdown folder archive (.zip).
func ExportKnowledgeZip(b KnowledgeExportBundle) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	root := "pcas-knowledge-repo/"

	// 1. Root README.md
	var readme strings.Builder
	readme.WriteString("# PCAS 个人知识仓库\n\n")
	if b.ExportedAt != "" {
		readme.WriteString(fmt.Sprintf("> 导出时间：%s（由 PCAS 网状记忆内核实时投影生成）\n\n", b.ExportedAt))
	}
	readme.WriteString("## 概览统计\n\n")
	readme.WriteString("| 维度 | 数量 |\n|---|---|\n")
	readme.WriteString(fmt.Sprintf("| 当前有效记忆 | %d |\n", b.Tree.Stats.TotalMemories))
	readme.WriteString(fmt.Sprintf("| 语义状态（Semantic） | %d |\n", b.Tree.Stats.SemanticCount))
	readme.WriteString(fmt.Sprintf("| 情节经历（Episodic） | %d |\n", b.Tree.Stats.EpisodicCount))
	readme.WriteString(fmt.Sprintf("| 参考资料（Reference） | %d |\n", b.Tree.Stats.ReferenceCount))
	readme.WriteString(fmt.Sprintf("| 项目 / 工作室 | %d |\n", b.Tree.Stats.ProjectCount))
	readme.WriteString(fmt.Sprintf("| 机构 / 公司 | %d |\n", b.Tree.Stats.OrganizationCount))
	readme.WriteString(fmt.Sprintf("| 人物 | %d |\n", b.Tree.Stats.PeopleCount))
	readme.WriteString(fmt.Sprintf("| 领域 | %d |\n", b.Tree.Stats.AreaCount))
	readme.WriteString(fmt.Sprintf("| 地点 | %d |\n", b.Tree.Stats.PlaceCount))
	readme.WriteString(fmt.Sprintf("| 话题 | %d |\n", b.Tree.Stats.TopicCount))
	readme.WriteString(fmt.Sprintf("| 期限与固定安排 | %d |\n", b.Tree.Stats.DeadlineCount))
	readme.WriteString(fmt.Sprintf("| 原始资料数 | %d |\n\n", b.Tree.Stats.SourceCount))

	readme.WriteString("## 目录导航\n\n")
	readme.WriteString("- `me/` — 交接说明、助手规则、身份、偏好、目标与日程\n")
	readme.WriteString("- `projects/` — 工作室与项目档案\n")
	readme.WriteString("- `organizations/` — 机构、公司与组织档案\n")
	readme.WriteString("- `people/` — 人物档案\n")
	readme.WriteString("- `areas/` — 生活与工作领域\n")
	readme.WriteString("- `places/` — 地点足迹\n")
	readme.WriteString("- `topics/` — 专题与话题档案\n")
	if err := writeZipFile(zw, root+"README.md", readme.String()); err != nil {
		return nil, err
	}

	// 2. me/handover.md
	var ho strings.Builder
	ho.WriteString("---\nkind: handover\n")
	if b.Handover.BuiltAt != "" {
		ho.WriteString(fmt.Sprintf("built_at: %s\n", b.Handover.BuiltAt))
	}
	ho.WriteString("---\n\n# 交接说明\n\n")
	if strings.TrimSpace(b.Handover.Body) != "" {
		ho.WriteString(b.Handover.Body)
		ho.WriteString("\n")
	} else {
		ho.WriteString("（暂无交接说明）\n")
	}
	if err := writeZipFile(zw, root+"me/handover.md", ho.String()); err != nil {
		return nil, err
	}

	// 3. me/schedule.md
	var sch strings.Builder
	sch.WriteString("---\nkind: schedule\n---\n\n# 期限与固定安排\n\n")
	if len(b.Deadlines) == 0 {
		sch.WriteString("（暂无期限或固定安排）\n")
	} else {
		for _, d := range b.Deadlines {
			when := d.Recurrence
			if when == "" && d.At != nil {
				when = *d.At
			}
			if when == "" {
				when = "日期未明确"
			}
			sch.WriteString(fmt.Sprintf("- **[%s]** %s — %s", d.DateStatus, when, d.Title))
			if d.TimeNote != "" {
				sch.WriteString(fmt.Sprintf("（%s）", d.TimeNote))
			}
			sch.WriteString("\n")
		}
	}
	if err := writeZipFile(zw, root+"me/schedule.md", sch.String()); err != nil {
		return nil, err
	}

	// 4. me/{rules,identity,preferences,goals}.md
	for _, entry := range b.Tree.Me {
		meta, ok := selfSlug[entry.Key]
		if !ok {
			continue
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("---\nkey: %s\ncount: %d\n---\n\n# %s\n\n", entry.Key, entry.Count, meta.title))
		if entry.Key == "self:rule" && len(b.Requirements) > 0 {
			for _, req := range b.Requirements {
				scopeText := "全局生效"
				if !req.Unrestricted && req.Scope != "" {
					scopeText = "适用范围：" + req.Scope
				}
				sb.WriteString(fmt.Sprintf("- %s *（%s）*\n", req.Text, scopeText))
			}
		} else {
			writeMemoryMarkdownList(&sb, b.NodeMemories[entry.Key])
		}
		if err := writeZipFile(zw, root+"me/"+meta.file, sb.String()); err != nil {
			return nil, err
		}
	}

	yamlQuote := func(s string) string {
		s = strings.ReplaceAll(s, `\`, `\\`)
		s = strings.ReplaceAll(s, `"`, `\"`)
		s = strings.ReplaceAll(s, "\n", " ")
		return `"` + s + `"`
	}

	// 5. Entity folders: projects/, people/, areas/, places/, topics/
	writeFolder := func(dir string, entries []KnowledgeTreeEntry) error {
		usedNames := map[string]bool{}
		for _, e := range entries {
			base := safeFilename(e.Name, e.EntityID)
			fname := base
			for suffix := 2; usedNames[fname]; suffix++ {
				fname = fmt.Sprintf("%s-%d", base, suffix)
			}
			usedNames[fname] = true
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("---\nkey: %s\nkind: %s\nmemory_count: %d\n", yamlQuote(e.Key), yamlQuote(e.Kind), e.Count))
			if e.EntityID != "" {
				sb.WriteString(fmt.Sprintf("entity_id: %s\n", yamlQuote(e.EntityID)))
			}
			if e.ProjectID != "" {
				sb.WriteString(fmt.Sprintf("work_item_id: %s\n", yamlQuote(e.ProjectID)))
			}
			if len(e.Aliases) > 0 {
				quoted := make([]string, len(e.Aliases))
				for i, al := range e.Aliases {
					quoted[i] = yamlQuote(al)
				}
				sb.WriteString(fmt.Sprintf("aliases: [%s]\n", strings.Join(quoted, ", ")))
			}
			if e.LatestAt != "" {
				sb.WriteString(fmt.Sprintf("latest_at: %s\n", yamlQuote(e.LatestAt)))
			}
			sb.WriteString("---\n\n")
			sb.WriteString(fmt.Sprintf("# %s\n\n", e.Name))
			if len(e.Children) > 0 {
				sb.WriteString("## 子主题\n\n")
				for _, ch := range e.Children {
					sb.WriteString(fmt.Sprintf("- %s（%d 条）\n", ch.Name, ch.Count))
				}
				sb.WriteString("\n")
			}
			sb.WriteString("## 相关记忆\n\n")
			writeMemoryMarkdownList(&sb, b.NodeMemories[e.Key])
			if err := writeZipFile(zw, root+dir+"/"+fname+".md", sb.String()); err != nil {
				return err
			}
		}
		return nil
	}

	if err := writeFolder("projects", b.Tree.Projects); err != nil {
		return nil, err
	}
	if err := writeFolder("organizations", b.Tree.Organizations); err != nil {
		return nil, err
	}
	if err := writeFolder("people", b.Tree.People); err != nil {
		return nil, err
	}
	if err := writeFolder("areas", b.Tree.Areas); err != nil {
		return nil, err
	}
	if err := writeFolder("places", b.Tree.Places); err != nil {
		return nil, err
	}
	if err := writeFolder("topics", b.Tree.Topics); err != nil {
		return nil, err
	}

	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeMemoryMarkdownList(sb *strings.Builder, items []KnowledgeMemoryItem) {
	if len(items) == 0 {
		sb.WriteString("（暂无记录）\n")
		return
	}
	for _, m := range items {
		layer := layerLabel[m.MemoryLayer]
		if layer == "" {
			layer = m.MemoryLayer
		}
		sb.WriteString(fmt.Sprintf("- %s", m.Text))
		var meta []string
		if layer != "" {
			meta = append(meta, layer)
		}
		if m.ExpressedAt != "" && len(m.ExpressedAt) >= 10 {
			meta = append(meta, m.ExpressedAt[:10])
		}
		if len(m.Mentions) > 0 {
			links := make([]string, 0, len(m.Mentions))
			for _, name := range m.Mentions {
				links = append(links, "[["+name+"]]")
			}
			meta = append(meta, strings.Join(links, " "))
		}
		if len(meta) > 0 {
			sb.WriteString(fmt.Sprintf(" *（%s）*", strings.Join(meta, " · ")))
		}
		sb.WriteString("\n")
	}
}
