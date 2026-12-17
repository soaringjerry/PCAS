package memorypolicy

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSensitivityUsesStrictestSignal(t *testing.T) {
	for _, tc := range []struct{ connector, text, want string }{
		{"web", "public article", "public"},
		{"", "unclear note", "work"},
		{"telegram", "project meeting", "work"},
		{"gmail", "a chat", "private"},
		{"sms", "family dinner", "private"},
		{"web", "public article with home address", "private"},
		{"", "salary statement", "private"},
		{"bookmark", "meeting about a password", "vault"},
		{"", "[vault]", "vault"},
		{"", "medical diagnosis", "vault"},
		{"", "seed phrase", "vault"},
		{"", "身份证号", "vault"},
		{"", "credit card", "vault"},
		{"", "private key", "vault"},
		{"", "API_KEY", "vault"},
	} {
		score, drawer, reason := ScoreSensitivity(SensitivityInput{Connector: tc.connector, Text: tc.text})
		if score < 0 || score > 1 || drawer != tc.want || reason == "" || DefaultDrawerThresholds().DrawerForScore(score) != drawer {
			t.Errorf("%+v got %v %s %s", tc, score, drawer, reason)
		}
	}
}
func TestLegacyPolicyAndCloudCeiling(t *testing.T) {
	var p Policy
	if err := json.Unmarshal([]byte(`{"sensitivity":{"allowTrustedCloudSensitive":true}}`), &p); err != nil {
		t.Fatal(err)
	}
	if Normalize(p).Sensitivity.DrawerThresholds != DefaultDrawerThresholds() {
		t.Fatal("legacy thresholds")
	}
	for _, tier := range []string{"trusted_cloud", "restricted", "unknown", "local"} {
		for _, trusted := range []bool{false, true} {
			if slices.Contains(AllowedDrawersForTrustTier(tier, trusted), "vault") != (tier == "local") {
				t.Fatal(tier, trusted)
			}
		}
	}
}
