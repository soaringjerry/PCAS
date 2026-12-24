package teamtools

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

// Keep provider order independent of the iteration order of the JSON object.
var teamTools = loadTeamTools()

func loadTeamTools() []ai.ToolDef {
	var catalog struct {
		ReasonTemplate string
		Tools          map[string]struct {
			Description, ReasonExample string
			Parameters                 map[string]any
		}
	}
	if err := json.Unmarshal(prompts.MustSchema("team-tools").Bytes(), &catalog); err != nil {
		panic(err)
	}
	order := []string{
		"archivist_read_persona", "archivist_read_evidence", "archivist_search_memories",
		"archivist_browse_group", "archivist_search_sources", "archivist_scan_sources",
		"archivist_investigate_graph", "self_read_diary", "scout_check_gmail", "butler_check_schedule",
		"butler_check_context", "shopkeeper_inspect", "scout_web_search", "scout_fetch_webpage",
		"archivist_deep_research", "consult_specialist", "scout_check_x",
	}
	if len(catalog.Tools) != len(order) || !strings.Contains(catalog.ReasonTemplate, "{{EXAMPLE}}") {
		panic("invalid team-tools catalog")
	}
	defs := make([]ai.ToolDef, 0, len(order))
	for _, name := range order {
		tool := catalog.Tools[name]
		if tool.Description == "" || tool.ReasonExample == "" {
			panic("missing team-tools definition: " + name)
		}
		if name == "consult_specialist" {
			// Keep the optional parameter discoverable with older embedded catalogs.
			props := tool.Parameters["properties"].(map[string]any)
			if _, ok := props["refs"]; !ok {
				props["refs"] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
			}
		}
		reason := strings.ReplaceAll(catalog.ReasonTemplate, "{{EXAMPLE}}", tool.ReasonExample)
		defs = append(defs, ai.ToolDef{Name: name, Description: tool.Description, Parameters: withReasonParam(tool.Parameters, reason)})
	}
	return defs
}

func withReasonParam(params map[string]any, reason string) map[string]any {
	if params == nil {
		params = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	props := params["properties"].(map[string]any)
	props["reason"] = map[string]any{"type": "string", "description": reason}
	var required []string
	if fields, ok := params["required"]; ok {
		for _, field := range fields.([]any) {
			required = append(required, field.(string))
		}
	}
	if !slices.Contains(required, "reason") {
		required = append(required, "reason")
	}
	params["required"] = required
	return params
}

// Tool consumers can mutate nested properties, enums and required fields.
func cloneParameter(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = cloneParameter(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = cloneParameter(item)
		}
		return out
	case []string:
		return slices.Clone(v)
	default:
		return v
	}
}

// Tools returns the curated set of team specialist tools enabled for this session.
func (s *Session) Tools() []ai.ToolDef {
	if s == nil || s.cfg.Deps.Store == nil {
		return nil
	}
	deps := s.cfg.Deps
	_, graph := deps.Store.(GraphInvestigator)
	_, selfDiary := deps.Store.(SelfDiaryReader)
	defs := make([]ai.ToolDef, 0, len(teamTools))
	for _, def := range teamTools {
		switch def.Name {
		case "archivist_investigate_graph":
			if !graph {
				continue
			}
		case "self_read_diary":
			if !selfDiary || !s.selfDiaryAllowed() {
				continue
			}
		case "scout_web_search":
			if !s.cfg.AllowWebSearch || deps.WebSearch == nil || (deps.HasWeb != nil && !deps.HasWeb()) {
				continue
			}
		case "scout_fetch_webpage":
			if !s.cfg.AllowWebSearch {
				continue
			}
		case "archivist_deep_research", "consult_specialist":
			if !s.cfg.AllowConsult || deps.Gateway == nil {
				continue
			}
		}
		def.Parameters = cloneParameter(def.Parameters).(map[string]any)
		defs = append(defs, def)
	}
	return defs
}
