package tghtml

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func assertBalancedHTML(t *testing.T, s string) {
	t.Helper()
	if !utf8.ValidString(s) {
		t.Fatalf("invalid UTF-8 in HTML: %q", s)
	}
	var stack []string
	i := 0
	for i < len(s) {
		if s[i] == '<' {
			end := strings.IndexByte(s[i:], '>')
			if end < 0 {
				t.Fatalf("unclosed '<' at offset %d in:\n%s", i, s)
			}
			name, closing := parseTagName(s[i+1 : i+end])
			if name == "" {
				t.Fatalf("empty tag at offset %d in:\n%s", i, s)
			}
			if closing {
				if len(stack) == 0 || stack[len(stack)-1] != name {
					t.Fatalf("mismatched closing </%s> (stack=%v) in:\n%s", name, stack, s)
				}
				stack = stack[:len(stack)-1]
			} else {
				// Enforce Telegram's strict no-nested-blockquote rule.
				if name == "blockquote" {
					for _, open := range stack {
						if open == "blockquote" {
							t.Fatalf("nested <blockquote> is forbidden by Telegram in:\n%s", s)
						}
					}
				}
				// Enforce Telegram's rule that bold/italic/s/u/tg-spoiler never wrap code/pre.
				if name == "code" || name == "pre" {
					for _, open := range stack {
						if open == "b" || open == "i" || open == "s" || open == "u" || open == "tg-spoiler" {
							t.Fatalf("style tag <%s> cannot wrap <%s> in Telegram HTML:\n%s", open, name, s)
						}
					}
				}
				stack = append(stack, name)
			}
			i += end + 1
			continue
		}
		i++
	}
	if len(stack) != 0 {
		t.Fatalf("unclosed tags %v in:\n%s", stack, s)
	}
}

func TestMarkdownToHTMLFormatsRichElementsSafely(t *testing.T) {
	md := strings.Join([]string{
		"# 今日总结与 `pcas` 状态",
		"",
		"这是一段包含 **粗体**、*斜体*、***粗斜体***、~~删除线~~、||剧透|| 和 `inline_code` 的正文。",
		"变量名 snake_case_name 和 __init__ 以及 3 * 4 * 5 不应被误格式化，HTML <script>&\"test\"</script> 必须转义。",
		"",
		"- [x] 完成 `tghtml` 模块",
		"- [ ] 查看 [Go 文档 (Wiki)](https://en.wikipedia.org/wiki/Go_(programming_language)) 与 [危险链接](javascript:alert(1))",
		"  - 子条目一",
		"1. 第一步",
		"2. 第二步",
		"",
		"> 这是一条简短引用",
		"> > 嵌套引用安全拍平",
		"",
		"---",
		"",
		"```go",
		"if a < b && b > 0 { fmt.Println(\"ok\") }",
		"```",
	}, "\n")

	got := MarkdownToHTML(md)
	assertBalancedHTML(t, got)

	wants := []string{
		"<b>今日总结与 </b><code>pcas</code><b> 状态</b>",
		"<b>粗体</b>",
		"<i>斜体</i>",
		"<b><i>粗斜体</i></b>",
		"<s>删除线</s>",
		"<tg-spoiler>剧透</tg-spoiler>",
		"<code>inline_code</code>",
		"snake_case_name",
		"__init__",
		"3 * 4 * 5",
		"&lt;script&gt;&amp;\"test\"&lt;/script&gt;",
		"☑ 完成 <code>tghtml</code> 模块",
		`☐ 查看 <a href="https://en.wikipedia.org/wiki/Go_(programming_language)">Go 文档 (Wiki)</a>`,
		"  ◦ 子条目一",
		"<b>1.</b> 第一步",
		"<blockquote>这是一条简短引用\n↳ 嵌套引用安全拍平</blockquote>",
		"──────────",
		`<pre><code class="language-go">if a &lt; b &amp;&amp; b &gt; 0 { fmt.Println(&#34;ok&#34;) }</code></pre>`,
	}
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, `href="javascript:`) {
		t.Fatalf("unsafe javascript link allowed:\n%s", got)
	}
}

func TestMarkdownToHTMLAutoExpandsLongBlockquotesAndRendersTables(t *testing.T) {
	longQuote := strings.Join([]string{
		"> 第一行引用内容",
		"> 第二行引用内容",
		"> 第三行引用内容",
		"> 第四行引用内容",
		"> 第五行引用内容，应该自动折叠",
	}, "\n")
	gotQuote := MarkdownToHTML(longQuote)
	assertBalancedHTML(t, gotQuote)
	if !strings.HasPrefix(gotQuote, "<blockquote expandable>") {
		t.Fatalf("expected long blockquote to auto-expand, got:\n%s", gotQuote)
	}

	// Compact numeric table -> monospace <pre> grid.
	narrowTable := "| Key | Val |\n| --- | --- |\n| CPU | 12% |\n| RAM | 48% |"
	gotNarrow := MarkdownToHTML(narrowTable)
	assertBalancedHTML(t, gotNarrow)
	if !strings.HasPrefix(gotNarrow, "<pre>") || !strings.Contains(gotNarrow, "CPU │ 12%") {
		t.Fatalf("expected narrow table in <pre>, got:\n%s", gotNarrow)
	}

	// Wide rich table -> mobile-friendly blockquote cards.
	wideTable := "| 项目 | 负责人 | 截止日期 | 状态与说明 |\n| --- | --- | --- | --- |\n| **PCAS** | `阿序` | 2026-12-10 | 进展顺利，详见 [仓库](https://github.com/soaringjerry/PCAS) |"
	gotWide := MarkdownToHTML(wideTable)
	assertBalancedHTML(t, gotWide)
	if !strings.Contains(gotWide, "<blockquote>") || strings.Contains(gotWide, "| ---") {
		t.Fatalf("expected wide table as clean blockquote cards, got:\n%s", gotWide)
	}
	if !strings.Contains(gotWide, `<a href="https://github.com/soaringjerry/PCAS">仓库</a>`) {
		t.Fatalf("expected clickable link inside rendered table, got:\n%s", gotWide)
	}
}

func TestStyleWrappingAroundLinksWithCodeStaysBalanced(t *testing.T) {
	md := "### 查看 [`pcas` 架构](https://example.com/arch) 说明"
	got := MarkdownToHTML(md)
	assertBalancedHTML(t, got)
	if !strings.Contains(got, `<code>pcas</code>`) || !strings.Contains(got, `href="https://example.com/arch"`) {
		t.Fatalf("unexpected heading render:\n%s", got)
	}
}

func TestClipHTMLAndSplitHTMLKeepTagsBalancedAndRespectUTF16Limits(t *testing.T) {
	rich := "<b>标题</b>\n\n" +
		`<pre><code class="language-go">` + strings.Repeat("fmt.Println(\"📚 &amp; &lt;ok&gt;\")\n", 40) + "</code></pre>\n\n" +
		"<blockquote expandable>" + strings.Repeat("这是一段带有 📚 表情和 &amp; 符号的长引用内容。\n", 25) + "</blockquote>"

	clipped := ClipHTML(rich, 300)
	assertBalancedHTML(t, clipped)
	if VisibleUTF16Len(clipped) > 300 {
		t.Fatalf("ClipHTML exceeded visible UTF-16 limit: got %d > 300", VisibleUTF16Len(clipped))
	}

	chunks := SplitHTML(rich, 400)
	if len(chunks) < 3 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i, ch := range chunks {
		assertBalancedHTML(t, ch)
		if VisibleUTF16Len(ch) > 400 {
			t.Errorf("chunk #%d exceeded visible limit: %d > 400", i, VisibleUTF16Len(ch))
		}
		if strings.Contains(ch, "<blockquote></blockquote>") || strings.Contains(ch, "<blockquote expandable></blockquote>") || strings.Contains(ch, "<pre></pre>") {
			t.Errorf("chunk #%d contains empty reopened tag wrapper:\n%s", i, ch)
		}
	}
}

func TestStripToPlainUnescapesEntitiesAndMarksQuotes(t *testing.T) {
	raw := "<b>A &amp; B</b>\n<blockquote expandable>第一行 &lt;1&gt;\n第二行</blockquote>"
	plain := StripToPlain(raw)
	if strings.Contains(plain, "&amp;") || strings.Contains(plain, "&lt;") || strings.Contains(plain, "<b>") {
		t.Fatalf("raw HTML/entities leaked into plain fallback:\n%s", plain)
	}
	if !strings.Contains(plain, "A & B") || !strings.Contains(plain, "▎ 第一行 <1>") || !strings.Contains(plain, "▎ 第二行") {
		t.Fatalf("unexpected plain rendering:\n%s", plain)
	}
}

func TestTelegramButtonURLValidation(t *testing.T) {
	good := []string{"https://pcas.example.com/t/123", "http://my-pcas.dev/settings"}
	for _, u := range good {
		if !IsTelegramButtonURL(u) {
			t.Errorf("expected %q to be valid Telegram button URL", u)
		}
	}
	bad := []string{"", "http://127.0.0.1:12352/t/1", "http://localhost:8090/t/1", "http://192.168.1.10/t/1", "http://api:8090/t/1", "javascript:alert(1)", "ftp://example.com/a"}
	for _, u := range bad {
		if IsTelegramButtonURL(u) {
			t.Errorf("expected %q to be rejected for Telegram button URL", u)
		}
	}
}
