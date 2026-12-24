package ai

import "testing"

func TestLocalityUsesProtocolAndDestination(t *testing.T) {
	for _, host := range []string{"127.0.0.1:8080", "[::1]", "localhost", "api.localhost", "10.2.3.4", "172.31.255.254", "192.168.1.1", "[fd00::7]", "[fe80::2]", "169.254.1.1", "worker.local", "server.lan", "host.internal"} {
		for _, protocol := range []string{"openai", "responses", "anthropic", "codex", "siwc", "other"} {
			p := Provider{Protocol: protocol, BaseURL: "http://" + host + "/v1"}
			if p.IsLocalOrLAN() != (protocol == "openai" || protocol == "responses" || protocol == "anthropic") {
				t.Errorf("%s %s", protocol, host)
			}
		}
	}
	for _, url := range []string{"", "localhost", "ftp://localhost", "http://localhost@example.org", "https://host.local.example.org", "https://api.example.org", "http://172.32.0.1", "http://[2001:db8::1]"} {
		if (Provider{Local: true, Protocol: "openai", BaseURL: url}).IsLocalOrLAN() {
			t.Errorf("trusted %s", url)
		}
	}
}
func TestLocalRouteHasNoManualOrStickyCloudFallback(t *testing.T) {
	reg := &Registry{}
	req := SelectionRequest{RequireLocal: true, ManualProviderID: "remote", StickyProviderID: "remote"}
	pool := []Provider{{ID: "remote", Protocol: "openai", BaseURL: "https://example.org", Local: true}}
	if got := reg.selectFromSnapshot(RoutingPolicy{}, pool, req); got.ProviderID != "" {
		t.Fatal(got)
	}
	pool = append(pool, Provider{ID: "lan", Protocol: "responses", BaseURL: "http://host.lan"})
	if got := reg.selectFromSnapshot(RoutingPolicy{}, pool, req); got.ProviderID != "lan" {
		t.Fatal(got)
	}
}
