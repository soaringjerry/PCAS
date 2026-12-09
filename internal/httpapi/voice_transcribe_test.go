package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type voiceStub struct {
	text        string
	err         error
	gotFilename string
	gotBytes    []byte
	gotSeconds  float64
	callCount   int
}

func (v *voiceStub) TranscribeVoice(_ context.Context, _ memory.Scope, audio io.Reader, filename string, seconds float64) (string, error) {
	v.callCount++
	v.gotFilename = filename
	v.gotSeconds = seconds
	v.gotBytes, _ = io.ReadAll(audio)
	return v.text, v.err
}

func multipartVoiceRequest(t *testing.T, field, filename string, data []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if field != "" {
		part, err := mw.CreateFormFile(field, filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/workspace/transcribe", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer test")
	return req
}

func TestWorkspaceTranscribeOwnerConfiguredErrorsAndBudget(t *testing.T) {
	newHandler := func(owner bool, voice VoiceTranscriber) http.Handler {
		return New(
			&sourceStub{},
			nil,
			scopedAuth{memory.Scope{OwnerID: memory.NewID(), PrincipalID: "test", IsOwner: owner}},
			func(context.Context) error { return nil },
			slog.New(slog.NewTextHandler(io.Discard, nil)),
			Options{Voice: voice},
		)
	}

	t.Run("non-owner forbidden", func(t *testing.T) {
		w := httptest.NewRecorder()
		newHandler(false, &voiceStub{}).ServeHTTP(w, multipartVoiceRequest(t, "audio", "memo.webm", []byte("audio")))
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})

	t.Run("unconfigured voice returns 200 configured false", func(t *testing.T) {
		w := httptest.NewRecorder()
		newHandler(true, nil).ServeHTTP(w, multipartVoiceRequest(t, "audio", "memo.webm", []byte("audio")))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out["configured"] != false || out["text"] != "" {
			t.Fatalf("unexpected unconfigured response: %+v", out)
		}
	})

	t.Run("unavailable transcription returns 200 configured false", func(t *testing.T) {
		stub := &voiceStub{err: memory.ErrUnavailable}
		w := httptest.NewRecorder()
		newHandler(true, stub).ServeHTTP(w, multipartVoiceRequest(t, "audio", "memo.webm", []byte("audio")))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if out["configured"] != false {
			t.Fatalf("expected configured=false, got %+v", out)
		}
	})

	t.Run("configured transcription returns text and routes bytes through voice service", func(t *testing.T) {
		stub := &voiceStub{text: "  把周会改到周四下午三点  "}
		payload := []byte("OggS-fake-voice-data")
		w := httptest.NewRecorder()
		newHandler(true, stub).ServeHTTP(w, multipartVoiceRequest(t, "audio", "voice.ogg", payload))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out["configured"] != true || out["text"] != "把周会改到周四下午三点" {
			t.Fatalf("unexpected response: %+v", out)
		}
		if stub.callCount != 1 || stub.gotFilename != "voice.ogg" || !bytes.Equal(stub.gotBytes, payload) || stub.gotSeconds <= 0 {
			t.Fatalf("unexpected voice call args: count=%d file=%q secs=%v", stub.callCount, stub.gotFilename, stub.gotSeconds)
		}
	})

	t.Run("empty file and missing field rejected", func(t *testing.T) {
		stub := &voiceStub{}
		w := httptest.NewRecorder()
		newHandler(true, stub).ServeHTTP(w, multipartVoiceRequest(t, "audio", "empty.webm", nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("empty file status = %d, want 400", w.Code)
		}

		w2 := httptest.NewRecorder()
		newHandler(true, stub).ServeHTTP(w2, multipartVoiceRequest(t, "", "", nil))
		if w2.Code != http.StatusBadRequest {
			t.Fatalf("missing field status = %d, want 400", w2.Code)
		}
	})

	t.Run("budget exceeded maps to 402 and upstream failure hides raw error", func(t *testing.T) {
		w := httptest.NewRecorder()
		newHandler(true, &voiceStub{err: workspace.ErrBudget}).ServeHTTP(w, multipartVoiceRequest(t, "audio", "memo.webm", []byte("abc")))
		if w.Code != http.StatusPaymentRequired {
			t.Fatalf("budget error status = %d, want 402", w.Code)
		}

		w2 := httptest.NewRecorder()
		newHandler(true, &voiceStub{err: errors.New("INTERNAL_SECRET_UPSTREAM_BODY")}).ServeHTTP(w2, multipartVoiceRequest(t, "audio", "memo.webm", []byte("abc")))
		if w2.Code != http.StatusBadGateway {
			t.Fatalf("upstream error status = %d, want 502", w2.Code)
		}
		if strings.Contains(w2.Body.String(), "INTERNAL_SECRET") {
			t.Fatalf("leaked internal error: %s", w2.Body.String())
		}
	})
}
