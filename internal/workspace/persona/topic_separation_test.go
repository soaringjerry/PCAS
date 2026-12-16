package persona

import (
	"math"
	"slices"
	"testing"
	"time"
)

func TestOppositeAttitudesNeverShareATopic(t *testing.T) {
	for _, s := range []string{"我极度讨厌极简性冷淡风", "不喜欢", "反感", "最烦", "受不了", "抗拒", "拒绝", "危险", "太离谱", "不认可", "千万别", "hate", "DISLIKE", "can't stand", "avoid", "never want", "I don't love this", "do not prefer"} {
		if DetectPolarity(s, "preference", "taste") != PolarityNegative {
			t.Errorf("missed rejection %q", s)
		}
	}
	for _, s := range []string{"我超爱极简设计", "喜欢", "偏好", "欣赏", "看重", "热爱", "倾向于", "决定", "prefer", "love", "admire", "enjoy"} {
		if DetectPolarity(s, "", "") != PolarityPositive {
			t.Errorf("missed affinity %q", s)
		}
	}
	if DetectPolarity("glove box", "fact", "event") != PolarityNeutral {
		t.Fatal("English substring match")
	}
	rs := []ObservationRecord{
		{Ref: ref(1), Text: "我喜欢极简设计", Vector: []float32{1, 0}},
		{Ref: ref(2), Text: "我不喜欢极简设计", Vector: []float32{1, 0}},
		{Ref: ref(3), Text: "我喜欢极简设计", Vector: []float32{1, 0}},
		{Ref: ref(4), Text: "公园", Vector: []float32{0, 1}},
	}
	got := ClusterTopics(Dataset{Records: rs})
	if len(got) != 3 || got[0].Polarity != PolarityPositive || !slices.Equal(got[0].Indices, []int{0, 2}) || got[1].Polarity != PolarityNegative {
		t.Fatalf("unexpected topics %+v", got)
	}
}

func TestDominantSpaceRetainsOtherRecordsForLexicalAnalysis(t *testing.T) {
	var rs []ObservationRecord
	for i, d := range []int{768, 1536, 512, 1536, 768, 768, 0, 3072} {
		rs = append(rs, ObservationRecord{Ref: ref(i), EmbeddingModel: "a", Text: "solar power", Vector: make([]float32, d)})
	}
	rs[1].EmbeddingModel = "b"
	for model, want := range map[string][]int{"": {0, 4, 5}, "a": {0, 4, 5}, "b": {1}, "absent": {}} {
		filtered := FilterDominantSpace(rs, model)
		if len(filtered) != len(rs) {
			t.Fatal("lost records")
		}
		for i, r := range filtered {
			if r.Text != "solar power" || (len(r.Vector) > 0) != slices.Contains(want, i) {
				t.Fatalf("model %q row %d has dimension %d", model, i, len(r.Vector))
			}
		}
		cs := ClusterTopics(Dataset{Records: rs, ActiveEmbeddingModel: model})
		if len(cs) != 1 || len(cs[0].Indices) != len(rs) {
			t.Errorf("fallback dropped rows %+v", cs)
		}
	}
}

func TestChannelAndModalityBiasIsRemovedBeforeCosineAssignment(t *testing.T) {
	var rs []ObservationRecord
	for _, b := range []struct {
		modality, connector string
		x, y                float32
	}{{"image", "photo-album", 5, 0}, {"text", "x", 0, 5}, {"text", "gmail", 0, -5}, {"image", "x", 5, 5}} {
		for _, topic := range []float32{-1, 1, -1, 1} {
			rs = append(rs, ObservationRecord{Ref: ref(len(rs)), Modality: b.modality, Connector: b.connector, SubKind: "bookmark", Vector: []float32{b.x, b.y, topic, topic}})
		}
	}
	centered := CenterVectorsByBucket(rs)
	for i, r := range centered {
		if r.Vector[0] != 0 || r.Vector[1] != 0 || math.Abs(float64(r.Vector[2])*math.Sqrt2-float64(rs[i].Vector[2])) > 1e-6 {
			t.Fatalf("residual bias %v", r.Vector)
		}
	}
	cs := ClusterTopics(Dataset{Records: rs})
	if len(cs) != 2 {
		t.Fatalf("expected two cross-channel topics %+v", cs)
	}
	for j, c := range cs {
		if len(c.Indices) != 8 {
			t.Fatal(c)
		}
		for _, i := range c.Indices {
			if i%2 != j {
				t.Fatalf("mixed topic %+v", c)
			}
		}
	}
	if rs[0].Vector[0] != 5 {
		t.Fatal("mutated input")
	}
}

func TestSmallBucketsUseGlobalMean(t *testing.T) {
	rs := []ObservationRecord{{Connector: "x", Vector: []float32{1, 2}}, {Connector: "gmail", Vector: []float32{1, 4}}}
	got := CenterVectorsByBucket(rs)
	if !slices.Equal(got[0].Vector, []float32{0, -1}) || !slices.Equal(got[1].Vector, []float32{0, 1}) {
		t.Fatal(got)
	}
}

func TestMacroTopicsDropIsolatedRemarksAndRetainPinnedRules(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	var rs []ObservationRecord
	for i := range 32 {
		rs = append(rs, ObservationRecord{Ref: ref(i), Connector: "desk", Text: "爵士钢琴练习", At: now.AddDate(0, 0, -i)})
	}
	rs[0].Text = "我学的是建筑学而不是土木工程"
	rs[1].Text = "海报用 Helvetica"
	rs[2].Text = "keep weekends free"
	rs[2].Pinned = true
	rs[2].Category = "rule"
	rs[3].Text = "室内攀岩"
	rs[4].Text = "室内攀岩"
	got := ClusterTopics(Dataset{Records: rs})
	if len(got) != 3 || got[0].DistinctDays != 27 || got[1].DistinctDays != 2 || !got[2].Pinned {
		t.Fatal(got)
	}
	for _, c := range got {
		for _, i := range c.Indices {
			if i < 2 {
				t.Fatal("singleton survived")
			}
		}
	}
}
