package siwc

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestConsumeStreamParsesCachedInputTokens(t *testing.T) {
	sse := strings.Join([]string{
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		``,
		`event: response.completed`,
		`data: {"type":"response.completed","response":{"output":[{"content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":4200,"output_tokens":35,"input_tokens_details":{"cached_tokens":3800}}}}`,
		``,
	}, "\n")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(sse)),
	}
	got, err := consumeStream(resp, nil)
	if err != nil {
		t.Fatalf("consumeStream failed: %v", err)
	}
	if got.Text != "hello" || got.InputTokens != 4200 || got.CachedInputTokens != 3800 || got.OutputTokens != 35 {
		t.Fatalf("unexpected siwc result: %+v", got)
	}
}
