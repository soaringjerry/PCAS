package memory

import (
	"slices"
	"strings"
	"testing"
)

func TestExtractIdentifierTokensAcrossScripts(t *testing.T) {
	maxWord := strings.Repeat("a", 32)
	text := "把NEXO在Koyora的GitHub仓库里给nexo，呃Organization API tests Mini mail apps AB X32 CS101 ab_c-d " + maxWord + " " + maxWord + "b"
	want := []string{"NEXO", "Koyora", "GitHub", "CS101", "ab_c-d", maxWord}
	if got := ExtractIdentifierTokens(text); !slices.Equal(got, want) {
		t.Fatalf("identifiers = %q, want %q", got, want)
	}
}

func TestPhoneticSkeletonKeepsGlidesAndInitialVowels(t *testing.T) {
	for name, want := range map[string]string{
		"Lumora": "lmr", "Lumura": "lmr", "CoYora": "kyr", "Koyori": "kyr",
		"coyume": "kym", "koyumi": "kym", "Oll-Y": "ol", "Ph_ox 11": "fks11",
		"Quizz": "kws", "VaCK": "wk", "Summit": "smt", "": "",
	} {
		if got := PhoneticSkeleton(name); got != want {
			t.Errorf("skeleton(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestNearEntityMatchDistinguishesCodesAndSimilarWords(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"NEXO", "NEXA", true}, {"NXA", "NEXA", true}, {"ABCS", "ABES", true},
		{"NEXIA", "NEXIO", true}, {"CAX", "KAX", true}, {"Koyora", "Coyore", true}, {"Koyori", "Coyora", true},
		{" Lumura ", "Lumora", true}, {"Lumora", "Lumera", true}, {"Lum Ora", "Lumora", true},
		{"Lomira", "Lumora", true}, {"Flexora", "Flesura", true},
		{"CS101", "CS102", false}, {"v1", "v2", false}, {"gpt-4", "gpt-5", false},
		{"A1lpha", "A2lpha", false}, {"abc-d", "abc-e", false}, {"NEXA", " nexa ", false}, {"AB", "ABC", false},
		{"NXS", "NEXA", false}, {"ABC", "ABD", false}, {"Apple", "Apply", false},
		{"React", "Reach", false}, {"Lumora", "Koyora", false}, {"福瑞盒", "福瑞合", false},
	} {
		if NearEntityMatch(tc.a, tc.b) != tc.want || NearEntityMatch(tc.b, tc.a) != tc.want {
			t.Errorf("expected near match %q ↔ %q = %v", tc.a, tc.b, tc.want)
		}
	}
}
