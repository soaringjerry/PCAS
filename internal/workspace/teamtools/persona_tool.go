package teamtools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
)

var personaCitation = regexp.MustCompile(`\bE[0-9]+\b`)

func (s *Session) execReadPersona(ctx context.Context) (string, ai.ToolTrace) {
	tr := ai.ToolTrace{Tool: "archivist_read_persona", Role: "archivist"}
	data, err := s.cfg.Deps.Store.ReadPersonaForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing)
	if err != nil {
		s.failTrace(ctx, &tr, "persona_read_failed", err)
		return marshalToolJSON(map[string]string{"error": tr.Error}), tr
	}
	result := map[string]any{"notice": untrustedDataNotice, "ready": data.Mirror != nil}
	if data.Mirror != nil {
		result["mirror"] = data.Mirror
	} else {
		d := persona.BuildConceptualizationDossier(data.Dataset)
		result["dossier"] = d
		byRef := map[memory.Ref]*persona.ObservationRecord{}
		for i := range data.Dataset.Records {
			r := &data.Dataset.Records[i]
			byRef[r.Ref] = r
		}
		for i := 1; i <= len(d.EvidenceMap); i++ {
			alias := "E" + strconv.Itoa(i)
			r := byRef[d.EvidenceMap[alias]]
			data.Evidence = append(data.Evidence, persona.PersonaEvidencePreview{Alias: alias, Ref: r.Ref, At: &r.At, Excerpt: r.Text, Title: r.Title, Connector: r.Connector, Current: true})
		}
	}
	aliases := map[string]string{}
	quotes := map[string]string{}
	for _, e := range data.Evidence {
		if !e.Current {
			return `{"error":"stale_evidence"}`, tr
		}
		var alias string
		if e.Ref.Kind == memory.ClaimKind {
			m, ok := data.Memories[e.Ref]
			if !ok {
				return `{"error":"unavailable_evidence"}`, tr
			}
			alias = s.registerMemory(m)
		} else {
			alias = s.registerSource(SourceDetail{ID: string(e.Ref.ID), Version: e.Ref.Version, Connector: e.Connector, Title: e.Title, Body: e.Excerpt, ExpressedAt: e.At})
		}
		aliases[e.Alias] = alias
		quotes[alias] = clipRunes(hideUUIDs(e.Excerpt), 96)
	}
	tr.Count = len(aliases)
	tr.Summary = fmt.Sprintf("画像与行为统计，%d 条依据", tr.Count)
	// Map both structured citations and inline references in the headline
	// and advice. Keep verbatim quotes out of alias replacement.
	raw, _ := json.Marshal(result)
	mapped := personaCitation.ReplaceAllStringFunc(hideUUIDs(string(raw)), func(id string) string {
		if alias, ok := aliases[id]; ok {
			return alias
		}
		return id
	})
	result = nil
	if json.Unmarshal([]byte(mapped), &result) != nil {
		return `{"error":"invalid_persona"}`, tr
	}
	result["evidence"] = quotes
	return boundedPersonaJSON(result), tr
}

// Reduce excerpts first, then shorten prose and rankings. Never cut JSON
// bytes or remove the first citation from a retained observation.
func boundedPersonaJSON(result map[string]any) string {
	for _, width := range []int{0, 160, 100, 80, 60, 40, 20} {
		if width > 0 {
			if quotes, ok := result["evidence"].(map[string]string); ok {
				for alias, excerpt := range quotes {
					quotes[alias] = clipRunes(excerpt, width/2)
				}
			}
			if width == 20 {
				delete(result, "evidence")
			}
			result["clipped"] = true
			compactPersona(result, width)
		}
		b, err := json.Marshal(result)
		if err == nil && len(b) <= MaxToolOutputBytes {
			return string(b)
		}
	}
	return `{"error":"persona_too_large"}`
}

func compactPersona(obj map[string]any, width int) {
	for k, v := range obj {
		switch x := v.(type) {
		case string:
			obj[k] = clipRunes(x, width)
		case map[string]any:
			compactPersona(x, width)
		case []any:
			if len(x) > width/20 {
				x = x[:width/20]
				obj[k] = x
			}
			for i, y := range x {
				switch z := y.(type) {
				case map[string]any:
					compactPersona(z, width)
				case string:
					x[i] = clipRunes(z, width)
				}
			}
		}
	}
}

func (s *Session) xOverview(ctx context.Context, stream, live string) (string, ai.ToolTrace) {
	tr := ai.ToolTrace{Tool: "scout_check_x", Role: "scout", Query: "overview"}
	kinds := map[string][]string{"likes": {"like"}, "bookmarks": {"bookmark"}, "posts": {"post", "retweet"}}[stream]
	ds, err := s.cfg.Deps.Store.LoadChannelOverviewForAgent(ctx, s.cfg.Scope, s.cfg.Agent, s.cfg.Thing, "x", kinds)
	if err != nil {
		s.failTrace(ctx, &tr, "x_overview_failed", err)
		return marshalToolJSON(map[string]string{"error": tr.Error}), tr
	}
	o := persona.BuildChannelOverview(ds.Records, persona.OverviewOptions{Connector: "x", Now: ds.Now, Timezone: ds.Timezone, ActiveEmbeddingModel: ds.ActiveEmbeddingModel})
	tr.Count = o.TotalCount
	tr.Summary = fmt.Sprintf("X 全景，%d 条、%d 个主题", o.TotalCount, len(o.Clusters))
	records := map[memory.Ref]*persona.ObservationRecord{}
	for i := range ds.Records {
		r := &ds.Records[i]
		records[r.Ref] = r
	}
	alias := func(ref memory.Ref) string {
		r := records[ref]
		return s.registerSource(SourceDetail{ID: string(ref.ID), Version: ref.Version, Title: r.Title, Body: r.Text, Connector: r.Connector, RecordedAt: r.At})
	}
	authors := []map[string]any{}
	for _, a := range o.TopAuthors {
		authors = append(authors, map[string]any{"name": clipRunes(hideUUIDs(a.Name), 40), "count": a.Count, "sampleRef": alias(a.SampleRef), "latestAt": s.formatDate(a.LatestAt)})
	}
	result := map[string]any{"notice": untrustedDataNotice, "mode": "overview", "sync": live, "totalCount": o.TotalCount, "bySubKind": o.BySubKind, "byModality": o.ByModality, "last7dCount": o.Last7dCount, "last30dCount": o.Last30dCount, "topAuthors": authors, "omittedRows": ds.Omitted, "earliestAt": s.formatDate(o.EarliestAt), "latestAt": s.formatDate(o.LatestAt)}
	for _, width := range []int{120, 60, 30, 12} {
		clusters := []map[string]any{}
		for _, c := range o.Clusters {
			samples := []map[string]any{}
			for _, item := range c.Samples[:min(len(c.Samples), max(1, width/40))] {
				samples = append(samples, map[string]any{"ref": alias(item.Ref), "at": s.formatDate(item.At), "excerpt": clipRunes(hideUUIDs(item.Excerpt), width)})
			}
			clusters = append(clusters, map[string]any{"label": clipRunes(hideUUIDs(strings.TrimSpace(c.Label)), min(width, 64)), "polarity": c.Polarity, "count": c.Count, "sharePct": c.SharePct, "trend": c.Trend, "samples": samples})
		}
		result["clusters"] = clusters
		b, err := json.Marshal(result)
		if err == nil && len(b) <= MaxToolOutputBytes {
			return string(b), tr
		}
	}
	return `{"error":"overview_too_large"}`, tr
}
