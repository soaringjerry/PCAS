package memory

import (
	"strconv"
	"strings"
)

// FormatPointer formats a permanent monotonic short ID into its canonical
// human- and model-readable pointer code: M<n> for claims, S<n> for sources,
// and E<n> for entities. Returns empty when shortID <= 0 or kind is unmapped.
func FormatPointer(kind Kind, shortID int64) string {
	if shortID <= 0 {
		return ""
	}
	switch kind {
	case ClaimKind:
		return "M" + strconv.FormatInt(shortID, 10)
	case SourceKind:
		return "S" + strconv.FormatInt(shortID, 10)
	case EntityKind:
		return "E" + strconv.FormatInt(shortID, 10)
	default:
		return ""
	}
}

// ParsePointer parses a canonical pointer code (M<n>, S<n>, E<n>, optional
// surrounding brackets or whitespace, case-insensitive) into its record kind
// and positive monotonic short ID.
func ParsePointer(raw string) (Kind, int64, bool) {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "[]()")
	s = strings.TrimSpace(s)
	if len(s) < 2 {
		return "", 0, false
	}
	var kind Kind
	switch s[0] {
	case 'M', 'm':
		kind = ClaimKind
	case 'S', 's':
		kind = SourceKind
	case 'E', 'e':
		kind = EntityKind
	default:
		return "", 0, false
	}
	rest := s[1:]
	for i := 0; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return "", 0, false
		}
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	if err != nil || n <= 0 {
		return "", 0, false
	}
	return kind, n, true
}
