package memory

import (
	"strconv"
	"strings"
)

// FormatPointer formats a permanent monotonic short ID into its canonical
// human- and model-readable pointer code: M<n> for claims, S<n> for sources,
// and E<n> as the generic entity fallback. Use FormatEntityPointer when the
// entity subtype is known so areas, projects, topics, people, organizations,
// and places carry distinct prefixes.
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

// FormatEntityPointer formats an entity's immutable monotonic short_id with a
// category-specific prefix so distinct knowledge-graph layers never share one
// ambiguous letter:
//   - AR<n>: area
//   - PJ<n>: graph project (distinct from workspace P<n>)
//   - TP<n>: topic / tag
//   - PE<n>: person
//   - OR<n>: organization
//   - PL<n>: place
//   - E<n>:  thing / unknown / generic fallback
//
// Because short_id is globally unique across all entities of an owner,
// ParsePointer resolves every entity prefix to (EntityKind, shortID), so
// reclassifying an entity never breaks previously cited pointers.
func FormatEntityPointer(entityType string, shortID int64) string {
	if shortID <= 0 {
		return ""
	}
	num := strconv.FormatInt(shortID, 10)
	switch strings.ToLower(strings.TrimSpace(entityType)) {
	case "area":
		return "AR" + num
	case "project":
		return "PJ" + num
	case "topic":
		return "TP" + num
	case "person":
		return "PE" + num
	case "organization":
		return "OR" + num
	case "place":
		return "PL" + num
	default:
		return "E" + num
	}
}

// FormatSelfPointer formats a fixed self-dimension directory key ("self:goal"
// or "goal") into its permanent non-drifting pointer code ("SF:goal").
func FormatSelfPointer(key string) string {
	s := strings.TrimSpace(key)
	s = strings.TrimPrefix(s, "self:")
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return ""
	}
	return "SF:" + s
}

// ParseSelfPointer parses a permanent self-dimension pointer ("SF:identity",
// optional brackets/whitespace, case-insensitive) into its canonical group key
// ("self:identity").
func ParseSelfPointer(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "[]()")
	s = strings.TrimSpace(s)
	if len(s) <= 3 || !strings.EqualFold(s[:3], "SF:") {
		return "", false
	}
	slug := strings.TrimSpace(strings.ToLower(s[3:]))
	if slug == "" {
		return "", false
	}
	return "self:" + slug, true
}

// ParsePointer parses a canonical pointer code (M<n>, S<n>, AR<n>, PJ<n>,
// TP<n>, PE<n>, OR<n>, PL<n>, or E<n>, with optional surrounding brackets or
// whitespace, case-insensitive) into its record kind and positive short ID.
func ParsePointer(raw string) (Kind, int64, bool) {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "[]()")
	s = strings.TrimSpace(s)
	if len(s) < 2 {
		return "", 0, false
	}
	upper := strings.ToUpper(s)
	var kind Kind
	var rest string
	if len(upper) >= 3 {
		switch upper[:2] {
		case "AR", "PJ", "TP", "PE", "OR", "PL":
			kind = EntityKind
			rest = upper[2:]
		}
	}
	if kind == "" {
		switch upper[0] {
		case 'M':
			kind = ClaimKind
		case 'S':
			kind = SourceKind
		case 'E':
			kind = EntityKind
		default:
			return "", 0, false
		}
		rest = upper[1:]
	}
	if len(rest) == 0 {
		return "", 0, false
	}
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
