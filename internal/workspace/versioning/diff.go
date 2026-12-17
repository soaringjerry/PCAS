package versioning

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/soaringjerry/PCAS/internal/workspace"
)

func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
}

func DiffText(before, after string) []DiffChange {
	return DiffLines(lines(before), lines(after), true)
}

func RenderSnapshot(kind ObjectKind, snap json.RawMessage) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(snap, &fields) != nil {
		return ""
	}
	if kind == GlobalHandover || kind == ProjectHandover {
		var text string
		if json.Unmarshal(fields["body"], &text) == nil {
			return text
		}
		var h workspace.ProjectHandover
		if json.Unmarshal(fields["body"], &h) == nil {
			var out []string
			for i, section := range [][]workspace.ProjectSentence{h.Conclusion, h.Blockers, h.NextSteps} {
				out = append(out, []string{"## 结论", "## 阻碍", "## 下一步"}[i])
				for _, s := range section {
					out = append(out, s.Text)
				}
			}
			return strings.Join(out, "\n")
		}
	}
	labels := map[string]string{"title": "标题", "notes": "说明", "body": "内容", "status": "状态", "due": "截止时间", "scheduled": "安排时间", "urgent": "紧急", "projectId": "所属项目", "estimatedHours": "预计小时", "goal": "目标", "name": "名称", "entityType": "类型", "disambiguation": "消歧信息", "predicate": "属性", "value": "内容", "category": "分类", "durable": "长期有效", "memoryLayer": "记忆层", "retired": "退役状态", "retiredReason": "退役原因", "retiredBy": "后续记忆", "checklist": "子步骤"}
	keys := []string{}
	for k, v := range fields {
		switch k {
		case "bucketFrozenAt", "recordVersion", "updatedAt", "createdAt", "history", "evolution", "sources", "projectHandover", "hasRetainedWriting", "id", "kind", "itemKind", "creation":
			continue
		}
		if string(v) != "null" && string(v) != `""` && string(v) != "[]" && string(v) != "{}" {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var out []string
	for _, k := range keys {
		label := labels[k]
		if label == "" {
			label = k
		}
		if k == "checklist" {
			var checks []workspace.Check
			if json.Unmarshal(fields[k], &checks) == nil {
				for _, c := range checks {
					mark := " "
					if c.Done {
						mark = "x"
					}
					out = append(out, fmt.Sprintf("%s [%s] %s", label, mark, c.Text))
				}
				continue
			}
		}
		var text string
		if json.Unmarshal(fields[k], &text) != nil {
			text = string(fields[k])
		}
		out = append(out, label+" · "+text)
	}
	return strings.Join(out, "\n")
}

// Linear-space LCS (Hirschberg) avoids a quadratic allocation for long writing.
// It compares literal paragraphs; no semantic judgment is made here.
type paragraphPair struct{ a, b int }

func lcsRow(a, b []string) []int {
	row := make([]int, len(b)+1)
	for _, x := range a {
		prev := 0
		for j, y := range b {
			old := row[j+1]
			if x == y {
				row[j+1] = prev + 1
			} else {
				row[j+1] = max(row[j], row[j+1])
			}
			prev = old
		}
	}
	return row
}

func reverseStrings(a []string) []string {
	b := make([]string, len(a))
	for i := range a {
		b[len(a)-1-i] = a[i]
	}
	return b
}

func paragraphPairs(a, b []string, ai, bi int) []paragraphPair {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	if len(a) == 1 {
		for j := range b {
			if a[0] == b[j] {
				return []paragraphPair{{ai, bi + j}}
			}
		}
		return nil
	}
	half := len(a) / 2
	left := lcsRow(a[:half], b)
	right := lcsRow(reverseStrings(a[half:]), reverseStrings(b))
	split, best := 0, -1
	for j := 0; j <= len(b); j++ {
		n := left[j] + right[len(b)-j]
		if n > best {
			split, best = j, n
		}
	}
	return append(paragraphPairs(a[:half], b[:split], ai, bi), paragraphPairs(a[half:], b[split:], ai+half, bi+split)...)
}

// Trim identical edges before computing an LCS. For exceptionally large
// unmatched regions use positional matches to keep request work bounded.
// This can show a larger diff but still includes both complete texts.
func linePairs(a, b []string) []paragraphPair {
	var pairs []paragraphPair
	i := 0
	for i < min(len(a), len(b)) && a[i] == b[i] {
		pairs = append(pairs, paragraphPair{i, i})
		i++
	}
	m, n := len(a), len(b)
	for m > i && n > i && a[m-1] == b[n-1] {
		m--
		n--
	}
	if int64(m-i)*int64(n-i) > 4_000_000 {
		for j := i; j < min(m, n); j++ {
			if a[j] == b[j] {
				pairs = append(pairs, paragraphPair{j, j})
			}
		}
	} else {
		pairs = append(pairs, paragraphPairs(a[i:m], b[i:n], i, i)...)
	}
	for m < len(a) {
		pairs = append(pairs, paragraphPair{m, n})
		m++
		n++
	}
	return pairs
}

// DiffLines aligns literal lines or document paragraphs.
func DiffLines(a, b []string, equal bool) []DiffChange {
	out := []workspace.ParagraphChange{}
	var pairs []paragraphPair
	if equal {
		pairs = linePairs(a, b)
	} else {
		pairs = paragraphPairs(a, b, 0, 0)
	}
	pairs = append(pairs, paragraphPair{len(a), len(b)})
	i, j := 0, 0
	for _, p := range pairs {
		for i < p.a || j < p.b {
			c := workspace.ParagraphChange{}
			if i < p.a && j < p.b {
				x, y := i, j
				c.Kind = "change"
				c.BeforeIndex, c.AfterIndex = &x, &y
				c.Before, c.After = a[i], b[j]
				i++
				j++
			} else if i < p.a {
				x := i
				c.Kind = "delete"
				c.BeforeIndex = &x
				c.Before = a[i]
				i++
			} else {
				y := j
				c.Kind = "add"
				c.AfterIndex = &y
				c.After = b[j]
				j++
			}
			out = append(out, c)
		}
		if equal && p.a < len(a) {
			x, y := p.a, p.b
			out = append(out, DiffChange{Kind: "equal", BeforeIndex: &x, AfterIndex: &y, Before: a[x], After: b[y]})
		}
		i, j = p.a+1, p.b+1
	}
	return out
}
