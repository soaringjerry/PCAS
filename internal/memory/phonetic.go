package memory

import "strings"

func asciiLetter(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

func genericIdentifier(s string) bool {
	switch s {
	case "http", "https", "json", "html", "text", "user", "users", "task", "tasks",
		"item", "items", "todo", "test", "tests", "main", "repo", "code", "data",
		"file", "files", "mail", "email", "chat", "agent", "agents", "model", "models",
		"organization", "app", "apps", "api", "bot", "bug", "bugs", "pro", "max",
		"plus", "flash", "mini":
		return true
	}
	return false
}

// ExtractIdentifierTokens keeps the first spelling of each possible identifier.
// A non-ASCII byte ends a token even when the surrounding text has no spaces.
func ExtractIdentifierTokens(text string) []string {
	seen := make(map[string]bool)
	var tokens []string
	for i := 0; i < len(text); {
		if !asciiLetter(text[i]) {
			i++
			continue
		}
		start, letters := i, 0
		for i < len(text) {
			c := text[i]
			if asciiLetter(c) {
				letters++
			} else if (c < '0' || c > '9') && c != '-' && c != '_' {
				break
			}
			i++
		}
		if i-start < 3 || i-start > 32 || letters < 2 {
			continue
		}
		key := strings.ToLower(text[start:i])
		if !seen[key] && !genericIdentifier(key) {
			seen[key] = true
			tokens = append(tokens, text[start:i])
		}
	}
	return tokens
}

var phoneticPairs = strings.NewReplacer("ph", "f", "qu", "kw", "ck", "k",
	"c", "k", "x", "ks", "z", "s", "v", "w")

func vowel(c byte) bool { return strings.IndexByte("aeiou", c) >= 0 }

// PhoneticSkeleton retains the initial vowel and consonant sounds of a name.
func PhoneticSkeleton(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case 'A' <= r && r <= 'Z':
			return r + ('a' - 'A')
		case 'a' <= r && r <= 'z', '0' <= r && r <= '9':
			return r
		}
		return -1
	}, s)
	s = phoneticPairs.Replace(s)
	var out strings.Builder
	for i := range len(s) {
		c := s[i]
		if vowel(c) || c == 'y' && (i+1 == len(s) || !vowel(s[i+1])) {
			if i == 0 {
				out.WriteByte(c)
			}
			continue
		}
		if i > 0 && asciiLetter(c) && c == s[i-1] {
			continue
		}
		out.WriteByte(c)
	}
	return out.String()
}

// NearEntityMatch identifies possible transcription errors, never exact names.
// Both matching rules exclude numbered identifiers, including version changes.
func NearEntityMatch(rawToken, canonicalName string) bool {
	a, b := strings.TrimSpace(rawToken), strings.TrimSpace(canonicalName)
	short, long := min(len(a), len(b)), max(len(a), len(b))
	limit := max(2, long/3)
	if short < 3 || long-short > limit || short < 5 && long > 5 {
		return false
	}
	for _, name := range []string{a, b} {
		for i := range len(name) {
			if !asciiLetter(name[i]) && (short < 5 || name[i] != ' ') {
				return false
			}
		}
	}
	a, b = strings.ToLower(a), strings.ToLower(b)
	if a == b {
		return false
	}
	// A final letter alone can distinguish two common five-letter words.
	if short == 5 && long == 5 && a[:4] == b[:4] && !(vowel(a[4]) && vowel(b[4])) {
		return false
	}
	first := a[0] == b[0] || a[0] == 'c' && b[0] == 'k' || a[0] == 'k' && b[0] == 'c'
	d := editDistance(a, b, limit)
	if short < 5 {
		return d == 1 && first && (a[len(a)-1] == b[len(b)-1] || short >= 4 && a[:2] == b[:2])
	}
	if d == 1 || d == 2 && short >= 6 && first {
		return true
	}
	if d > limit {
		return false
	}
	key := PhoneticSkeleton(a)
	return len(key) >= 3 && key == PhoneticSkeleton(b)
}

// editDistance computes byte Levenshtein distance up to limit in one row.
func editDistance(a, b string, limit int) int {
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	if len(a) == 0 || len(b) == 0 {
		return len(a) + len(b)
	}
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diag := row[0]
		row[0] = i + 1
		best := row[0]
		for j := range len(b) {
			if a[i] != b[j] {
				diag++
			}
			diag, row[j+1] = row[j+1], min(diag, row[j]+1, row[j+1]+1)
			best = min(best, row[j+1])
		}
		if best > limit {
			return limit + 1
		}
	}
	return row[len(b)]
}
