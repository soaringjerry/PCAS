package activity

import "regexp"

// ReplayRecordRequest selects one exact record of an authorized invocation.
// A key identifies a selection, never a grant to read it.
type ReplayRecordRequest struct {
	DetailKey string `json:"detailKey"`
	Reveal    bool   `json:"reveal,omitempty"`
}

var replayDetailKey = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (r ReplayRecordRequest) Valid() bool { return replayDetailKey.MatchString(r.DetailKey) }

// Full text is a separate response and never a member of ObserveReplayBundle.
type ReplayRecord struct {
	Kind    string               `json:"kind"`
	Drawer  string               `json:"drawer"`
	Version int                  `json:"version"`
	Title   string               `json:"title,omitempty"`
	Text    string               `json:"text"`
	Sources []ReplayRecordSource `json:"sources,omitempty"`
}

type ReplayRecordSource struct {
	Title   string `json:"title,omitempty"`
	Version int    `json:"version"`
	Excerpt string `json:"excerpt"`
	Stance  string `json:"stance"`
}

// Counts preserve filter events, including duplicate matches. Items include
// only independently verified identities, once per origin.
type ReplayGuard struct {
	Drawer        string            `json:"drawer"`
	RecordedCount int               `json:"recordedCount"`
	CurrentCount  int               `json:"currentCount"`
	Items         []ReplayGuardItem `json:"items"`
}

type ReplayGuardItem struct {
	DetailKey string `json:"detailKey"`
	Kind      string `json:"kind"`
	Source    string `json:"source"`
}
