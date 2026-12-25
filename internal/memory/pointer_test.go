package memory

import "testing"

func TestFormatAndParsePointer(t *testing.T) {
	if got := FormatPointer(ClaimKind, 1024); got != "M1024" {
		t.Fatalf("ClaimKind = %q, want M1024", got)
	}
	if got := FormatPointer(SourceKind, 4821); got != "S4821" {
		t.Fatalf("SourceKind = %q, want S4821", got)
	}
	if got := FormatPointer(EntityKind, 318); got != "E318" {
		t.Fatalf("EntityKind = %q, want E318", got)
	}
	if got := FormatPointer(ClaimKind, 0); got != "" {
		t.Fatalf("zero shortID = %q, want empty", got)
	}
	if got := FormatPointer(ChunkKind, 10); got != "" {
		t.Fatalf("ChunkKind = %q, want empty", got)
	}

	cases := []struct {
		in   string
		kind Kind
		id   int64
		ok   bool
	}{
		{"M1024", ClaimKind, 1024, true},
		{" m42 ", ClaimKind, 42, true},
		{"[S4821]", SourceKind, 4821, true},
		{"E318", EntityKind, 318, true},
		{"M0", "", 0, false},
		{"M-5", "", 0, false},
		{"M12a", "", 0, false},
		{"G1", "", 0, false},
		{"", "", 0, false},
	}
	for _, tc := range cases {
		kind, id, ok := ParsePointer(tc.in)
		if ok != tc.ok || kind != tc.kind || id != tc.id {
			t.Errorf("ParsePointer(%q) = (%q, %d, %v), want (%q, %d, %v)", tc.in, kind, id, ok, tc.kind, tc.id, tc.ok)
		}
	}
}
