package ai

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func geminiFixture(t *testing.T, handler func(*http.Request, string) string) (*Registry, Provider) {
	t.Helper()
	p := Provider{ID: "shadow", Model: "gemini-embedding-2-preview", BaseURL: "https://example.org/v1beta", Protocol: "gemini", Embedding: true, KeyEnv: "TEST_VECTOR_TOKEN", InputPerMillion: 1}
	t.Setenv(p.KeyEnv, "synthetic")
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("x-goog-api-key") != "synthetic" || req.Header.Get("Authorization") != "" {
			t.Fatal("credentials")
		}
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		return jsonResponse(200, handler(req, string(raw))), nil
	})}
	return &Registry{HTTP: client}, p
}

func syntheticVector(first int) string {
	return fmt.Sprintf(`{"embedding":{"values":[%d%s]}}`, first, strings.Repeat(",0", 3071))
}

func TestGeminiRetrievalTasksOnlyOnText(t *testing.T) {
	cases := []EmbeddingInput{{Modality: "text", Text: "test"}, {Modality: "text", Text: "test", Query: true}}
	for _, mime := range []string{"image/png", "image/jpeg", "image/webp", "audio/mpeg", "audio/wav", "audio/ogg", "audio/mp4", "application/pdf"} {
		kind, _, _ := strings.Cut(mime, "/")
		if kind == "application" {
			kind = "pdf"
		}
		cases = append(cases, EmbeddingInput{Modality: kind, MIMEType: mime, Data: []byte("data"), Query: true})
	}
	for _, in := range cases {
		r, p := geminiFixture(t, func(req *http.Request, raw string) string {
			if req.Method != "POST" || req.URL.Path != "/v1beta/models/gemini-embedding-2-preview:embedContent" {
				t.Fatal(req.URL)
			}
			var body map[string]any
			if json.Unmarshal([]byte(raw), &body) != nil || body["outputDimensionality"] != float64(3072) {
				t.Fatal(raw)
			}
			if in.Modality == "text" {
				want := "RETRIEVAL_DOCUMENT"
				if in.Query {
					want = "RETRIEVAL_QUERY"
				}
				if body["taskType"] != want || !strings.Contains(raw, `"text":"test"`) {
					t.Fatal(raw)
				}
			} else if strings.Contains(raw, "taskType") || strings.Contains(raw, `"text"`) || !strings.Contains(raw, `"inline_data":{"data":"ZGF0YQ==","mime_type":"`+in.MIMEType+`"}`) {
				t.Fatal(raw)
			}
			return syntheticVector(1)
		})
		v, _, err := r.EmbedMultimodal(t.Context(), p, in)
		if err != nil || len(v.Values) != 3072 || v.Model != "shadow:gemini-embedding-2-preview" {
			t.Fatal(err)
		}
	}
}

func TestGeminiBatchSubmitPollAndRejectPartialResults(t *testing.T) {
	reply := ""
	r, p := geminiFixture(t, func(req *http.Request, raw string) string {
		if req.Method == "POST" {
			if !strings.HasSuffix(req.URL.Path, ":asyncBatchEmbedContent") || strings.Count(raw, `"taskType":"RETRIEVAL_DOCUMENT"`) != 2 || !strings.Contains(raw, `"inputConfig":{"requests":{"requests":[{"request":`) {
				t.Fatal(raw)
			}
			return `{"name":"batches/test"}`
		}
		if req.Method != "GET" || req.URL.Path != "/v1beta/batches/test" || raw != "" {
			t.Fatal(req.URL)
		}
		return reply
	})
	job, usage, err := r.SubmitEmbeddingBatch(t.Context(), p, "fixture", []string{"foo", "bar"})
	if err != nil || usage.Cost != 3e-6 || job.State != "running" {
		t.Fatal(err, job, usage)
	}
	reply = `{"name":"batches/test","metadata":{"state":"BATCH_STATE_RUNNING"}}`
	if out, _, err := r.PollEmbeddingBatch(t.Context(), p, job.Name, 2); err != nil || out.State != "running" {
		t.Fatal(err, out.State)
	}
	reply = `{"name":"batches/test","done":true,"response":{"inlinedResponses":{"inlinedResponses":[{"response":` + syntheticVector(1) + `},{"response":` + syntheticVector(2) + `}]}}}`
	if out, _, err := r.PollEmbeddingBatch(t.Context(), p, job.Name, 2); err != nil || len(out.Vectors) != 2 || out.Vectors[1].Values[0] != 2 || out.State != "completed" {
		t.Fatal(err, out.State)
	}
	if _, _, err := r.PollEmbeddingBatch(t.Context(), p, job.Name, 3); err == nil {
		t.Fatal("accepted partial batch")
	}
	reply = `{"name":"batches/test","done":true,"error":{"code":400}}`
	if out, _, err := r.PollEmbeddingBatch(t.Context(), p, job.Name, 2); err != nil || out.State != "failed" {
		t.Fatal(err, out.State)
	}
}
