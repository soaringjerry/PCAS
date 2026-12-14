package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// TuningIDs groups all models and arms by dataset question, never by turn.
func TuningIDs(report, list string) (map[string]bool, error) {
	if report == "" && list == "" {
		return nil, nil
	}
	if report != "" && list != "" {
		return nil, fmt.Errorf("choose --holdout-from or --tune-ids")
	}
	ids := map[string]bool{}
	if report != "" {
		b, err := os.ReadFile(report)
		if err != nil {
			return nil, err
		}
		var sample struct {
			Scores []struct {
				Question string `json:"question_id"`
			}
		}
		if err = json.Unmarshal(b, &sample); err != nil {
			return nil, err
		}
		for _, s := range sample.Scores {
			ids[s.Question] = true
		}
	} else {
		b, err := os.ReadFile(list)
		if err == nil {
			list = string(b)
		} else if !os.IsNotExist(err) && !strings.Contains(list, ",") {
			return nil, err
		}
		for _, id := range strings.FieldsFunc(list, func(c rune) bool { return c == ',' || c == '\n' || c == '\r' }) {
			ids[strings.TrimSpace(id)] = true
		}
	}
	if len(ids) == 0 || ids[""] {
		return nil, fmt.Errorf("missing tuning question IDs")
	}
	return ids, nil
}

func ValidateTuning(tuned, selected map[string]bool) error {
	for id := range tuned {
		if !selected[id] {
			return fmt.Errorf("tuning question %q absent from benchmark", id)
		}
	}
	if len(tuned) > 0 && len(tuned) == len(selected) {
		return fmt.Errorf("empty untuned holdout")
	}
	return nil
}
