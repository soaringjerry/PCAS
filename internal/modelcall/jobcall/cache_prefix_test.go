package jobcall

import (
	"strings"
	"testing"
)

func TestStablePrefixMeasuresLeadingSharedJSONFields(t *testing.T) {
	groups := `[{"type":"area","name":"` + strings.Repeat("健康", 400) + `"}]`
	organize := `{"rule":4,"timezone":"Asia/Singapore","groups":` + groups + `,"memories":[{"n":1,"text":"x"}]}`
	cut := stablePrefix("organize", organize)
	if cut == 0 || !strings.HasSuffix(organize[:cut], groups) || !strings.HasPrefix(organize[cut:], `,"memories":`) {
		t.Fatalf("organize cut=%d prefixTail=%q rest=%q", cut, organize[max(0, cut-20):cut], organize[cut:min(len(organize), cut+20)])
	}

	groupObj := `{"key":"entity:1","name":"` + strings.Repeat("工作", 400) + `"}`
	compare := `{"rule":2,"group":` + groupObj + `,"blockA":0,"memories":[{"n":1}],"blockB":1}`
	cut = stablePrefix("compare", compare)
	if cut == 0 || !strings.HasSuffix(compare[:cut], `"blockA":0`) || !strings.HasPrefix(compare[cut:], `,"memories":`) {
		t.Fatalf("compare cut=%d prefixTail=%q rest=%q", cut, compare[max(0, cut-20):cut], compare[cut:min(len(compare), cut+20)])
	}

	entities := `[{"e":"E1","name":"` + strings.Repeat("项目", 400) + `"}]`
	weave := `{"entities":` + entities + `,"existingEdges":[],"claims":[{"c":"C1","text":"x"}]}`
	cut = stablePrefix("graph_weave", weave)
	if cut == 0 || !strings.HasSuffix(weave[:cut], `"existingEdges":[]`) || !strings.HasPrefix(weave[cut:], `,"claims":`) {
		t.Fatalf("graph_weave cut=%d prefixTail=%q rest=%q", cut, weave[max(0, cut-25):cut], weave[cut:min(len(weave), cut+20)])
	}

	if got := stablePrefix("organize", `{"rule":4,"groups":[],"memories":[]}`); got != 0 {
		t.Fatalf("short payload should not split, got %d", got)
	}
	if got := stablePrefix("extraction", organize); got != 0 {
		t.Fatalf("unsupported purpose should not split, got %d", got)
	}
}
