package ai

import (
	"fmt"
	"os"
	"testing"
)

func TestJEVCanaryIsStableAndDedicatedProviderStaysOutOfAutomaticPool(t *testing.T) {
	t.Setenv("PCAS_MODEL_SETTINGS_FILE", "")
	path := t.TempDir() + "/models.json"
	for _, pct := range []int{-1, 0, 25, 100, 101} {
		body := fmt.Sprintf(`{"jevShadowProvider":"lora","jevCanaryPercent":%d,"providers":[{"id":"lora","name":"JEV","model":"adapter","protocol":"openai","base_url":"http://localhost:8000/v1","local":true,"cost_mode":"free"}]}`, pct)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		r, err := Load(path, nil)
		if pct < 0 || pct > 100 {
			if err == nil {
				t.Fatal(pct)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if got := r.SelectProvider(SelectionRequest{Role: "background"}); got.ProviderID != "" {
			t.Fatal(got)
		}
		selected := 0
		for i := range 500 {
			id := fmt.Sprint(i)
			route := r.JEVRoute(id)
			if route.Provider != "lora" || route.Model != "adapter" || route != r.JEVRoute(id) {
				t.Fatal(route)
			}
			if route.Canary {
				selected++
			}
		}
		if pct == 0 && selected != 0 || pct == 100 && selected != 500 || pct == 25 && (selected < 80 || selected > 170) {
			t.Fatal(pct, selected)
		}
	}
}
