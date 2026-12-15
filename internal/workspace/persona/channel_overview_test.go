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
	if len(out.Clusters) < 6 || len(out.Clusters) > 8 {
		t.Fatal(out)
	}
	var total int
	for _, c := range out.Clusters {
		if c.Trend != map[string]string{"jazz": "rising", "opera": "cooling"}[c.Label] || len(c.Samples) < 2 {
			t.Fatal(c)
		}
		total += c.Count
	}
	if total != len(rs) {
		t.Fatal(total)
	}
}
