package ai

const defaultGenerationLimit = 16384

func managedOutputLimit(limit int) int {
	if limit <= 0 {
		return defaultGenerationLimit
	}
	return min(limit, 65536)
}

func IsOutputLimit(reason string) bool {
	return reason == "length" || reason == "max_tokens" || reason == "max_output_tokens"
}

func synthesisLimit(limit int) int {
	return min(32768, max(defaultGenerationLimit, 2*limit))
}

type noTextError struct{ reason string }

func (e noTextError) Error() string {
	msg := "provider returned no text"
	if e.reason != "" {
		msg += " (finish_reason=" + e.reason + ")"
	}
	if IsOutputLimit(e.reason) {
		msg += ": output token limit exhausted before visible text"
	}
	return msg
}

func (r *Result) addUsage(first Result) {
	r.InputTokens += first.InputTokens
	r.CachedInputTokens += first.CachedInputTokens
	r.CacheWriteTokens += first.CacheWriteTokens
	r.OutputTokens += first.OutputTokens
	r.CacheSavings += first.CacheSavings
	r.Cost += first.Cost
	r.InputEstimated = r.InputEstimated || first.InputEstimated
	r.OutputEstimated = r.OutputEstimated || first.OutputEstimated
	r.CostEstimated = r.CostEstimated || first.CostEstimated
}
