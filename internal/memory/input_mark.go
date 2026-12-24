package memory

import (
	"crypto/sha256"
	"fmt"
)

// InputMark refers to one-based positions in the answer's existing ordered
// dependencies. It adds neither record IDs nor rendered text to the journal.
type InputMark struct {
	Slot      int    `json:"slot"`
	AnchorFor int    `json:"anchorFor,omitempty"`
	Form      string `json:"form"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	Digest    string `json:"digest"`
}

func InputDigest(text string) string {
	hash := sha256.Sum256([]byte(text))
	return fmt.Sprintf("%x", hash[:16])
}

func (m InputMark) Matches(input string) bool {
	return m.Start >= 0 && m.End > m.Start && m.End <= len(input) &&
		(m.Start == 0 || input[m.Start-1] == '\n') && (m.End == len(input) || input[m.End] == '\n') &&
		InputDigest(input[m.Start:m.End]) == m.Digest
}
