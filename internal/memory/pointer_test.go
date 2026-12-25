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

	entityCases := []struct {
		entityType string
		shortID    int64
		want       string
	}{
		{"area", 12, "AR12"},
		{"project", 45, "PJ45"},
		{"topic", 78, "TP78"},
		{"person", 120, "PE120"},
		{"organization", 300, "OR300"},
		{"place", 55, "PL55"},
		{"thing", 9, "E9"},
		{"unknown", 318, "E318"},
		{"", 7, "E7"},
		{"topic", 0, ""},
	}
	for _, tc := range entityCases {
		if got := FormatEntityPointer(tc.entityType, tc.shortID); got != tc.want {
			t.Errorf("FormatEntityPointer(%q, %d) = %q, want %q", tc.entityType, tc.shortID, got, tc.want)
		}
	}

	if got := FormatSelfPointer("self:identity"); got != "SF:identity" {
		t.Fatalf("FormatSelfPointer(self:identity) = %q, want SF:identity", got)
	}
	if got := FormatSelfPointer("goal"); got != "SF:goal" {
		t.Fatalf("FormatSelfPointer(goal) = %q, want SF:goal", got)
	}
	if key, ok := ParseSelfPointer("[sf:taste]"); !ok || key != "self:taste" {
		t.Fatalf("ParseSelfPointer([sf:taste]) = (%q, %v), want (self:taste, true)", key, ok)
	}
	if _, ok := ParseSelfPointer("SF:"); ok {
		t.Fatal("expected empty self slug to fail")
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
		{"AR12", EntityKind, 12, true},
		{"pj45", EntityKind, 45, true},
		{"[TP78]", EntityKind, 78, true},
		{"(PE120)", EntityKind, 120, true},
		{"OR300", EntityKind, 300, true},
		{"PL55", EntityKind, 55, true},
		{"AR0", "", 0, false},
		{"TP", "", 0, false},
		{"M0", "", 0, false},
		{"M-5", "", 0, false},
		{"M12a", "", 0, false},
		{"G1", "", 0, false},
		{"P1", "", 0, false},
		{"", "", 0, false},
	}
	for _, tc := range cases {
		kind, id, ok := ParsePointer(tc.in)
		if ok != tc.ok || kind != tc.kind || id != tc.id {
			t.Errorf("ParsePointer(%q) = (%q, %d, %v), want (%q, %d, %v)", tc.in, kind, id, ok, tc.kind, tc.id, tc.ok)
		}
	}
}
