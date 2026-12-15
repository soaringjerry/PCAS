package persona

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func ref(i int) memory.Ref {
	return memory.Ref{ID: memory.ID(fmt.Sprintf("%05d", i)), Kind: memory.SourceKind, Version: 1}
}

func archive(n, d int) []ObservationRecord {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	topics := []string{"爵士钢琴", "森林徒步", "夜景摄影", "游戏设计", "solar power", "tasty noodles", "science fiction", "mountain biking"}
	rs := make([]ObservationRecord, n)
	for i := range rs {
		j := i % len(topics)
		r := ObservationRecord{Ref: ref(i), Connector: "x", SubKind: "bookmark", AuthorOrPeer: "@" + strconv.Itoa(j), Text: topics[j], At: now.AddDate(0, 0, -i%100)}
		if d > 0 {
			r.Vector = make([]float32, d)
			for k := range r.Vector {
				r.Vector[k] = float32((k*13+i*7)%97) / float32(d*16)
			}
			r.Vector[d-j-1] += 1
		}
		rs[i] = r
	}
	return rs
}

func TestChannelOverviewCountsTopicsWithAndWithoutEmbeddings(t *testing.T) {
	for _, d := range []int{0, 512} {
		rs := archive(800, d)
		rs[0].Modality = "image"
		rs[1].SubKind = "like"
		rs = append(rs, ObservationRecord{Connector: "gmail"})
		got := BuildChannelOverview(rs, OverviewOptions{Connector: "x"})
		if got.TotalCount != 800 || got.BySubKind["like"] != 1 || got.ByModality["text"] != 799 || got.Last7dCount != 64 || got.Last30dCount != 248 || len(got.TopAuthors) != 8 || got.TopAuthors[0].SampleRef != ref(0) || !got.EarliestAt.Equal(rs[99].At) || !got.LatestAt.Equal(rs[0].At) {
			t.Fatalf("incorrect stream totals %+v", got)
		}
		if len(got.Clusters) != 8 {
			t.Fatalf("dim %d clusters %+v", d, got.Clusters)
		}
		for _, c := range got.Clusters {
			if c.Count != 100 || len(c.Samples) != 3 || c.Label == "" || c.SharePct != 12.5 || c.Samples[0].Excerpt != c.Samples[1].Excerpt {
				t.Fatalf("dim %d: %+v", d, c)
			}
		}
	}
}

func TestConcurrentOverviewsShareReadOnlyInput(t *testing.T) {
	rs := archive(600, 512)
	before := archive(600, 512)
	want := BuildChannelOverview(rs, OverviewOptions{})
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if got := BuildChannelOverview(rs, OverviewOptions{}); !reflect.DeepEqual(want, got) {
				t.Error("unstable overview")
			}
		})
	}
	wg.Wait()
	if !reflect.DeepEqual(rs, before) {
		t.Error("input changed")
	}
}

func BenchmarkChannelOverview(b *testing.B) {
	for _, d := range []int{0, 512, 768, 1536, 3072} {
		b.Run(strconv.Itoa(d), func(b *testing.B) {
			rs := archive(10000, d)
			for b.Loop() {
				BuildChannelOverview(rs, OverviewOptions{Connector: "x"})
			}
		})
	}
}

func BenchmarkOverviewDistinctCaptions(b *testing.B) {
	rs := archive(10000, 3072)
	for i := range rs {
		rs[i].Text += " " + strconv.Itoa(i)
	}
	for b.Loop() {
		BuildChannelOverview(rs, OverviewOptions{})
	}
}
func BenchmarkConceptualizationDossier(b *testing.B) {
	rs := archive(10000, 3072)
	for i := range rs {
		rs[i].Text += " " + strconv.Itoa(i)
	}
	for b.Loop() {
		BuildConceptualizationDossier(Dataset{Records: rs})
	}
}

func TestPhotoOverviewUsesEntitiesAndSurvivesPeriodicInputOrder(t *testing.T) {
	rs := archive(768, 0)
	for i := range rs {
		rs[i].Connector = "photo-album"
		rs[i].Modality = "image"
		rs[i].Text = ""
		rs[i].SubKind = "photo"
		rs[i].Entities = []EntityTag{{Name: "place" + strconv.Itoa(i%8), Kind: "place"}}
	}
	want := BuildChannelOverview(rs, OverviewOptions{})
	if len(want.Clusters) != 8 || want.ByModality["image"] != 768 {
		t.Fatal(want)
	}
	for _, c := range want.Clusters {
		if c.Count != 96 || len(c.Samples) != 3 {
			t.Fatal(c)
		}
	}
	slices.Reverse(rs)
	if got := BuildChannelOverview(rs, OverviewOptions{}); !reflect.DeepEqual(got, want) {
		t.Fatal("input order changed overview")
	}
}

func TestConcentratedStreamPreservesCountsAndTrends(t *testing.T) {
	rs := archive(120, 0)
	now := rs[0].At
	for i := range rs {
		rs[i].Text = "jazz"
		rs[i].At = now
		if i%2 == 1 {
			rs[i].Text = "opera"
			rs[i].At = now.AddDate(0, 0, -15)
		}
	}
	out := BuildChannelOverview(rs, OverviewOptions{})
	if len(out.Clusters) != 2 || out.Clusters[0].Label == out.Clusters[1].Label {
		t.Fatal(out)
	}
	var total int
	for _, c := range out.Clusters {
		if c.Count != 60 || c.Trend != map[string]string{"jazz": "rising", "opera": "cooling"}[c.Label] || len(c.Samples) < 2 {
			t.Fatal(c)
		}
		total += c.Count
	}
	if total != len(rs) {
		t.Fatal(total)
	}
}

func TestXOverviewOmitsConnectorAndURLBoilerplate(t *testing.T) {
	rs := []ObservationRecord{{
		Ref: ref(1), Connector: "x", Title: "X 点赞 (@handle): 爵士钢琴",
		Text: "【X 点赞 · 原作者 @handle】\n发布时间：2026-12-15\n爵士钢琴\nhttps://x.com/i/status/12345",
	}}
	out := BuildChannelOverview(rs, OverviewOptions{})
	if len(out.Clusters) != 1 || !slices.Equal(out.Clusters[0].Keywords, []string{"士钢", "爵士", "钢琴"}) {
		t.Fatal(out.Clusters)
	}
	if got := keywords("点赞 收藏 推文 转推 公开推文 原作者 发布时间 关联原帖 媒体", "http https www com org net status"); len(got) != 0 {
		t.Fatalf("metadata leaked into topics: %v", got)
	}
}

func TestOverviewUsesDistinctSecondaryKeywordsWithoutReorderingInput(t *testing.T) {
	rs := archive(120, 0)
	for i := range rs {
		rs[i].Text = "alpha beta gamma delta echo foxtrot golf " + []string{"violin", "zither"}[i%2]
	}
	out := BuildChannelOverview(rs, OverviewOptions{})
	if len(out.Clusters) != 2 || out.Clusters[0].Count != 60 || out.Clusters[1].Count != 60 ||
		overlap(out.Clusters[0].Keywords, out.Clusters[1].Keywords) != 0 || !slices.Contains(out.Clusters[1].Keywords, "zither") {
		t.Fatal(out.Clusters)
	}
	fs := describe(rs, "")
	ids := []int{0, 1, 2, 3}
	got := overviewGroups(rs, fs, []TopicCluster{{Indices: ids}})
	if len(got) != 2 || !slices.Equal(ids, []int{0, 1, 2, 3}) {
		t.Fatalf("split %v, original indices %v", got, ids)
	}
	if small := overviewGroups(rs, fs, []TopicCluster{{Indices: ids[:3]}}); len(small) != 1 {
		t.Fatalf("split a small topic: %v", small)
	}
	for _, i := range []int{1, 3} {
		rs[i].Text = "alpha beta gamma delta echo foxtrot golf"
	}
	got = overviewGroups(rs, describe(rs, ""), []TopicCluster{{Indices: ids}})
	if len(got) != 2 || !slices.Contains(got[0].Keywords, "violin") {
		t.Fatalf("missed distinguishing terms in first half: %v", got)
	}
}

func TestOverviewCombinesIndistinguishableMedoids(t *testing.T) {
	rs := []ObservationRecord{
		{Ref: ref(0), Text: "jazz", Vector: []float32{1, 0}},
		{Ref: ref(1), Text: "jazz", Vector: []float32{0, 1}},
	}
	got := BuildChannelOverview(rs, OverviewOptions{}).Clusters
	if len(got) != 1 || got[0].Count != 2 || got[0].Label != "jazz" {
		t.Fatal(got)
	}
}

func TestOverviewKeepsDistinctLabelsForOppositeAttitudes(t *testing.T) {
	rs := []ObservationRecord{
		{Ref: ref(0), Text: "jazz", Polarity: PolarityPositive},
		{Ref: ref(1), Text: "jazz", Polarity: PolarityNegative},
	}
	got := BuildChannelOverview(rs, OverviewOptions{}).Clusters
	if len(got) != 2 || got[0].Label == got[1].Label || got[0].Polarity == got[1].Polarity {
		t.Fatal(got)
	}
}
