package extraction

import (
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestXReferenceRejectsOwnerActionsAndFirstPersonAttribution(t *testing.T) {
	src := ownerSource()
	src.Source.Connector = "x"
	src.Source.Text = "我跑完了东京马拉松"
	src.Context = &memory.SourceContext{Role: "x_reference"}
	facts := Facts{Source: src, Location: time.UTC}
	item := Item{Kind: "memory", Subject: "我", Text: src.Source.Text, Quote: src.Source.Text, Nature: "fact", Confidence: 1, Explicit: true, Acquisition: "direct", MemoryLayer: "semantic"}
	for _, subject := range []string{"我", "self", "owner"} {
		item.Subject = subject
		d := Decide(item, facts)
		if d.Action != Remember || d.Item.MemoryLayer != "reference" || d.Item.Acquisition != "reported" || d.SubjectType == "self" || d.Subject == subject || d.Item.Explicit {
			t.Fatalf("%+v", d)
		}
	}
	for _, kind := range []string{"task", "idea", "unknown"} {
		item.Kind = kind
		if d := Decide(item, facts); d.Action != Skip {
			t.Fatalf("%+v", d)
		}
	}
	if len(UsableSignals(Output{Signals: []Signal{{}}}, src, false)) != 0 {
		t.Fatal("wake signal escaped")
	}
	src.Context.Role = "user"
	item.Kind, item.Subject = "memory", "我"
	if d := Decide(item, facts); d.SubjectType != "self" || d.Item.MemoryLayer != "semantic" {
		t.Fatalf("%+v", d)
	}
}
