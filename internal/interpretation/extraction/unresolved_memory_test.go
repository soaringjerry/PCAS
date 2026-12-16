package extraction

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestExtractionSkipsUnresolvedMemoriesAndKeepsQualifiedStatements(t *testing.T) {
	items := []Item{
		{Kind: "memory", Text: "我打算下周去墨尔本，具体日期待定", Qualification: "tentative"},
		{Kind: "memory", Text: "小林说周末可能值班", Qualification: "quoted"},
		{Kind: "task", Text: "核对这笔款项，扣款方未明确"},
		{Kind: "idea", Text: "具体对象未明确"},
	}
	keep := len(items)
	for _, phrase := range []string{"具体服务或商家未明确", "具体商家未明确", "具体服务未明确", "扣款方未明确", "收款方未明确", "具体对象未明确", "指代对象未明确", "扣款方　未明\n确"} {
		items = append(items, Item{Kind: "memory", Text: "发生扣款（" + phrase + "）。", Nature: "fact"})
	}
	raw, err := json.Marshal(Output{Items: items})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []*fake{{source: source("capture", "原文", nil)}, conversationFake()} {
		f.answer = string(raw)
		if f.imported {
			var seg ConversationOutput
			for _, it := range items {
				seg.Items = append(seg.Items, ConversationItem{Item: it, MessageIndex: 1})
			}
			raw, err := json.Marshal(seg)
			if err != nil {
				t.Fatal(err)
			}
			f.answer = string(raw)
		}
		if err := run(f, job); err != nil {
			t.Fatal(err)
		}
		var got []Item
		if f.imported {
			for _, it := range f.segment.Items {
				got = append(got, it.Item)
			}
		} else {
			got = f.result.Output.Items
		}
		if !slices.EqualFunc(got, items[:keep], func(a, b Item) bool {
			return a.Kind == b.Kind && a.Text == b.Text && a.Qualification == b.Qualification
		}) {
			t.Fatalf("imported=%v retained %+v", f.imported, got)
		}
	}
}
