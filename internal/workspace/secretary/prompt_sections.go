package secretary

import (
	"strings"

	"github.com/soaringjerry/PCAS/internal/ai"
)

type PromptSectionSpan = ai.PromptSectionSpan

func (c *Context) section(key, label string, end int) {
	start := 0
	if n := len(c.PromptSections); n > 0 {
		start = c.PromptSections[n-1].End
	}
	c.PromptSections = append(c.PromptSections, PromptSectionSpan{Key: key, Label: label, Role: "user", Start: start, End: end})
}

func (c *Context) prefix(anchor, heading string, shown RenderedMemories, view WorkspaceView) string {
	c.PromptSections = nil
	var prompt strings.Builder
	prompt.WriteString(HideIdentifiers(anchor))
	c.section("anchor_static", "Context anchor", prompt.Len())
	prompt.WriteString(heading)
	ends := shown.stableEnds
	stable := shown.StableText
	prompt.WriteString(HideIdentifiers(stable[:ends.Rules]))
	c.section("owner_rules", "Owner rules", prompt.Len())
	prompt.WriteString(HideIdentifiers(stable[ends.Rules:ends.Handover]))
	c.section("handover", "Handovers", prompt.Len())
	prompt.WriteString(HideIdentifiers(stable[ends.Handover:ends.Deadlines]))
	c.section("deadlines", "Deadlines", prompt.Len())
	prompt.WriteString(HideIdentifiers(stable[ends.Deadlines:]))
	c.StaticPrefixBytes = prompt.Len()
	c.section("directory", "Directory", prompt.Len())
	history, offsets := renderTurns(view, HideIdentifiers)
	c.HistoryTurnOffsets = offsets
	c.CachePrefixBytes = c.StaticPrefixBytes + len(history)
	c.HistoryPrefixBytes = 0
	if history != "" {
		c.HistoryPrefixBytes = c.CachePrefixBytes
	}
	c.section("history", "Conversation history", c.CachePrefixBytes)
	prompt.WriteString(history)
	return prompt.String()
}
