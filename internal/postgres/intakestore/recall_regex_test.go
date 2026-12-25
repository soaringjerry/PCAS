package intakestore

import (
	"fmt"
	"strings"
	"testing"
)

func TestBuildRecallRegexEscapesAndFallsBack(t *testing.T) {
	if expr, ok := buildRecallRegex("", nil); ok || expr != "" {
		t.Fatalf("empty query should fall back, got %q %v", expr, ok)
	}

	expr, ok := buildRecallRegex("安排部署 Alpha", []string{"安", "安排", "排部", "部署", "alpha", "ALPHA"})
	if !ok {
		t.Fatal("expected ASCII/CJK query to build regex")
	}
	want := "(安排|排部|部署|alpha|安排部署 alpha)"
	if expr != want {
		t.Fatalf("got %q, want %q", expr, want)
	}

	meta, ok := buildRecallRegex("a+b*(c|d)?[e].^$\\{1}", []string{"a+b", "(c|d)"})
	if !ok {
		t.Fatal("expected metacharacter query to build regex")
	}
	wantMeta := `(a\+b|\(c\|d\)|a\+b\*\(c\|d\)\?\[e\]\.\^\$\\\{1\})`
	if meta != wantMeta {
		t.Fatalf("got %q, want %q", meta, wantMeta)
	}

	for _, fallbackQuery := range []string{"Café", "Straße", "Ⅰ型"} {
		if got, ok := buildRecallRegex(fallbackQuery, []string{fallbackQuery}); ok || got != "" {
			t.Fatalf("expected non-ASCII cased query %q to fall back, got %q", fallbackQuery, got)
		}
	}

	many := make([]string, 0, 50)
	for i := 0; i < 50; i++ {
		many = append(many, fmt.Sprintf("tok%02d", i))
	}
	if got, ok := buildRecallRegex("tok00", many); ok || got != "" {
		t.Fatalf("expected >48 tokens to fall back, got %q", got)
	}

	longQuery := strings.Repeat("ab", 1100)
	if got, ok := buildRecallRegex(longQuery, nil); ok || got != "" {
		t.Fatalf("expected >2000-byte regex to fall back, got len=%d", len(got))
	}
}
