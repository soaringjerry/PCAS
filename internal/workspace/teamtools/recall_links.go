package teamtools

import (
	"slices"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// Only a new result admitted by this query can acquire a discovery path.
// The storage reader can reorder results, deny a record, or return a newer
// version. Check the original traversal and the authorized reads separately.
func (s *Session) recordRecallLinks(result memory.RecallResult, start int) {
	if len(result.Links) == 0 || start >= len(s.reads) {
		return
	}
	allowed := func(ref memory.Ref) bool {
		return ref.Kind == memory.ClaimKind && slices.Contains(s.reads, ref) && slices.Contains(result.Memories, ref)
	}
	count := make(map[memory.ID]int, len(result.Links))
	for _, link := range result.Links {
		count[link.To.ID]++
	}
	for _, link := range result.Links {
		if count[link.To.ID] != 1 || !slices.Contains(s.reads[start:], link.To) || !link.Visible(allowed) {
			continue
		}
		if link.Via == "hop" && slices.Index(result.Memories, link.From) >= slices.Index(result.Memories, link.To) {
			continue
		}
		s.links = append(s.links, link)
	}
}
