package handover

import "time"

// Candidate holds the evidence counts for one eligible claim revision.
type Candidate struct {
	ID                            string
	Version                       int
	Text, Category, Trust         string
	Durable                       *bool
	Pinned                        bool
	DistinctSources, MentionCount int
	ExpressedAt                   *time.Time
}
