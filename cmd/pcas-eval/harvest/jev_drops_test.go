package harvest

import (
	"strings"
	"testing"
)

func TestSieveExportKeepsOnlyVerifiedShortRejectionLabels(t *testing.T) {
	row := reviewed()
	row.Prompt.JEV.DropReasons = []string{"S1:outdated:日期冲突", "M1:dup", "M98:low_rel"}
	samples := Filter(row, []string{JEV}, nil)
	if len(samples) != 1 || !strings.Contains(samples[0].Messages[2].Content, `"drop":["S1:outdated:日期冲突"]`) {
		t.Fatal(samples)
	}
	row.Prompt.JEV.DropReasons = []string{"S1:outdated:private"}
	samples = Filter(row, []string{JEV}, nil)
	if len(samples) != 1 || strings.Contains(samples[0].Messages[2].Content, "private") {
		t.Fatal(samples)
	}
}
