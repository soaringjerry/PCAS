package secretary

import (
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
)

func TestReplyStreamExtractorDecodesJSONReplyIncrementallyWithoutLeakingSyntax(t *testing.T) {
	raw := "```json\n" + `{"used":["M1"],"reply":"查到啦！\n包裹预计\"明天\"送达 🚀","actions":[{"op":"create_task","title":"收快递"}]}` + "\n```"

	var snapshots []string
	ext := newReplyStreamExtractor(func(preview string) {
		snapshots = append(snapshots, preview)
	})

	// Feed byte-by-byte (including splitting multi-byte UTF-8 characters and \n / \" escapes!)
	// to verify incomplete runes or trailing backslashes never leak broken characters.
	ext.OnDelta(ai.TextDelta{Round: 0, Reset: true, Delta: "先帮你翻一下快递邮件…"})
	ext.OnDelta(ai.TextDelta{Round: 1, Reset: true})
	for i := 0; i < len(raw); i++ {
		ext.OnDelta(ai.TextDelta{Round: 1, Delta: raw[i : i+1]})
	}

	if len(snapshots) < 5 {
		t.Fatalf("expected progressive snapshots, got %v", snapshots)
	}
	if snapshots[0] != "先帮你翻一下快递邮件…" {
		t.Fatalf("expected round 0 preamble first, got %q", snapshots[0])
	}
	wantFinal := "查到啦！\n包裹预计\"明天\"送达 🚀"
	if got := snapshots[len(snapshots)-1]; got != wantFinal {
		t.Fatalf("unexpected final preview: got %q want %q", got, wantFinal)
	}
	for _, snap := range snapshots {
		if strings.Contains(snap, `{"used"`) || strings.Contains(snap, `"actions"`) || strings.Contains(snap, "```") || strings.ContainsRune(snap, '\uFFFD') {
			t.Fatalf("leaked raw JSON syntax or invalid UTF-8 in snapshot: %q", snap)
		}
	}
}

func TestReplyStreamExtractorFallsBackToBubblesOrAskQuestion(t *testing.T) {
	var gotBubbles string
	extBubbles := newReplyStreamExtractor(func(preview string) { gotBubbles = preview })
	extBubbles.OnDelta(ai.TextDelta{Round: 0, Reset: true, Delta: `{"reply":"","bubbles":["第一句结论。","第二句补充明细。"]}`})
	if gotBubbles != "第一句结论。\n\n第二句补充明细。" {
		t.Fatalf("expected joined bubbles fallback, got %q", gotBubbles)
	}

	var gotAsk string
	extAsk := newReplyStreamExtractor(func(preview string) { gotAsk = preview })
	extAsk.OnDelta(ai.TextDelta{Round: 0, Reset: true, Delta: `{"reply":"","ask":{"question":"你要改哪一天的安排？","options":["周一","周二"]}`})
	if gotAsk != "你要改哪一天的安排？" {
		t.Fatalf("expected ask.question fallback, got %q", gotAsk)
	}
}
