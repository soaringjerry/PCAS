package connectors

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func syntheticConversation(id string, times ...int) string {
	mapping := map[string]any{}
	for i, at := range times {
		key := fmt.Sprintf("m%d", i)
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		parent := ""
		if i > 0 {
			parent = fmt.Sprintf("m%d", i-1)
		}
		mapping[key] = map[string]any{"parent": parent, "message": map[string]any{"id": key, "author": map[string]string{"role": role}, "create_time": at, "content": map[string]any{"parts": []string{"消息" + key}}}}
	}
	raw, _ := json.Marshal(map[string]any{"id": id, "title": id, "mapping": mapping, "current_node": fmt.Sprintf("m%d", len(times)-1)})
	return string(raw)
}

func TestStreamArchiveSelectsNewestAndCountsWholeInput(t *testing.T) {
	previous := MaxArchiveRecords
	MaxArchiveRecords = 3
	t.Cleanup(func() { MaxArchiveRecords = previous })
	input := "[" + syntheticConversation("old", 1, 2, 3) + "," + syntheticConversation("new", 100, 101, 102) + "]"
	a, err := OpenArchive(context.Background(), "conversations.json", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.Preview.Conversations != 2 || a.Preview.Messages != 6 || a.Preview.FromUser != 4 || a.Preview.LeftOut != 3 {
		t.Fatalf("preview: %+v", a.Preview)
	}
	if a.Preview.Earliest.Unix() != 1 || a.Preview.Latest.Unix() != 102 {
		t.Fatal("time range")
	}
	selected, err := a.Records(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(selected) != 3 || selected[0].ExpressedAt.Unix() != 102 || selected[2].ExpressedAt.Unix() != 100 {
		t.Fatalf("selection: %+v", selected)
	}
	walked := 0
	if err = a.Walk(context.Background(), func(r Record) error {
		walked++
		if r.Version == "" {
			t.Fatal("missing normalized version")
		}
		return nil
	}); err != nil || walked != 6 {
		t.Fatal("walk", walked, err)
	}
	b, err := DecodeArchive("conversations.json", []byte(input))
	if err != nil || len(b.Records) != 3 {
		t.Fatal(b, err)
	}
	for _, r := range b.Records {
		found := false
		for _, v := range selected {
			if v.ID == r.ID && v.Version == r.Version {
				found = true
			}
		}
		if !found {
			t.Fatal("unstable identity")
		}
	}
}
func TestStreamArchiveConversationOrder(t *testing.T) {
	input := "{\"conversations\":[" + syntheticConversation("old", 50) + "," + syntheticConversation("new", 1, 100) + "],\"exported_at\":\"ignored\"}"
	a, err := OpenArchive(context.Background(), "export.json", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	records, err := a.Records(0, 3)
	if err != nil {
		t.Fatal(err)
	}
	if records[0].ConversationID != "new" || records[1].ConversationID != "new" || records[2].ConversationID != "old" {
		t.Fatal("not newest conversation first", records)
	}
}

func TestStreamArchiveNumberedConversations(t *testing.T) {
	previous := MaxArchiveRecords
	MaxArchiveRecords = 3
	t.Cleanup(func() { MaxArchiveRecords = previous })
	for _, names := range [][2]string{
		{"export/conversations-000.json", "export/conversations-001.json"},
		{`export\Conversations-000.JSON`, `export\conversations-001.json`},
		{"conversations_000.json", "conversations_001.json"},
		{"conversations.json", "conversations-001.json"},
	} {
		t.Run(names[0], func(t *testing.T) {
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			for i, name := range names {
				f, err := z.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				raw := "[" + syntheticConversation("old", 1) + "]"
				if i == 1 {
					raw = "[" + syntheticConversation("new", 100, 101, 102) + "]"
				}
				if _, err = f.Write([]byte(raw)); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"user.json", "export_manifest.json", "conversations-draft.json", "audio.wav"} {
				f, err := z.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = f.Write([]byte("not dialogue JSON")); err != nil {
					t.Fatal(err)
				}
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			a, err := OpenArchive(context.Background(), "numbered.zip", bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			if a.Preview.Conversations != 2 || a.Preview.Messages != 4 || a.Preview.FromUser != 3 || a.Preview.LeftOut != 1 || len(a.Preview.Gaps) != 4 {
				t.Fatal(a.Preview)
			}
			records, err := a.Records(0, 10)
			if err != nil || len(records) != 3 {
				t.Fatal(records, err)
			}
			for _, record := range records {
				if record.ConversationID != "new" {
					t.Fatal("selection did not span all files", records)
				}
			}
			walked := 0
			if err := a.Walk(context.Background(), func(r Record) error { walked++; return nil }); err != nil || walked != 4 {
				t.Fatal("original records missing", walked, err)
			}
		})
	}
}
func TestStreamArchiveErrorsAndSkippedAssets(t *testing.T) {
	zipped := func(files map[string]string) []byte {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		for name, text := range files {
			f, _ := z.Create(name)
			_, _ = f.Write([]byte(text))
		}
		_ = z.Close()
		return buf.Bytes()
	}
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		data []byte
		code string
	}{
		{"fake.zip", []byte("not a zip"), "invalid_zip"},
		{"empty.zip", zipped(map[string]string{"image.png": "image"}), "no_supported_records"},
		{"truncated.json", []byte("[" + syntheticConversation("c", 1)), "invalid_json"},
		{"other.bin", []byte("text"), "unsupported_archive"},
	} {
		a, err := OpenArchive(ctx, tc.name, bytes.NewReader(tc.data))
		if a != nil {
			a.Close()
		}
		var failure *ArchiveError
		if !errors.As(err, &failure) || failure.Code != tc.code || failure.Message() == "" {
			t.Fatalf("%s: %v", tc.name, err)
		}
	}
	data := zipped(map[string]string{"conversations.json": "[" + syntheticConversation("c", 1) + "]", "image.png": "image", "audio.wav": "audio"})
	a, err := OpenArchive(ctx, "export.zip", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Preview.Gaps) != 2 || a.Preview.Messages != 1 {
		t.Fatal(a.Preview)
	}
	a.Close()
	oldUpload, oldArchive := MaxUploadBytes, MaxArchiveBytes
	t.Cleanup(func() { MaxUploadBytes = oldUpload; MaxArchiveBytes = oldArchive })
	MaxUploadBytes = 2
	_, err = OpenArchive(ctx, "one.txt", strings.NewReader("abc"))
	var failure *ArchiveError
	if !errors.As(err, &failure) || failure.Code != "archive_too_large" {
		t.Fatal(err)
	}
	MaxUploadBytes = oldUpload
	MaxArchiveBytes = 10
	_, err = OpenArchive(ctx, "export.zip", bytes.NewReader(data))
	if !errors.As(err, &failure) || failure.Code != "archive_too_large" {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = OpenArchive(canceled, "export.zip", bytes.NewReader(data)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestStreamArchiveBlockedSelectionAndDrop(t *testing.T) {
	previous := MaxArchiveRecords
	MaxArchiveRecords = 3
	t.Cleanup(func() { MaxArchiveRecords = previous })
	input := "[" + syntheticConversation("old", 1, 2, 3) + "," + syntheticConversation("new", 100, 101, 102) + "]"
	a, err := OpenArchive(context.Background(), "conversations.json", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	seen := 0
	err = a.Select(context.Background(), func(ids []ArchiveIdentity) ([]bool, error) {
		allowed := make([]bool, len(ids))
		for i, r := range ids {
			seen++
			if !strings.HasPrefix(r.ID, "chatgpt/new/") {
				t.Fatal("identity policy ran before the cap", r.ID)
			}
			allowed[i] = r.ID == "chatgpt/new/m0"
		}
		return allowed, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen != 3 || a.Preview.Messages != 6 || a.Preview.Blocked != 2 || a.Preview.LeftOut != 3 || a.Len() != 1 {
		t.Fatal(a.Preview, a.Len(), seen)
	}
	records, err := a.Records(0, 3)
	if err != nil || len(records) != 1 || records[0].ID != "chatgpt/new/m0" {
		t.Fatal("blocked messages refilled from leftOut", records, err)
	}
	if err = a.Drop(0, []bool{false}); err != nil {
		t.Fatal(err)
	}
	if a.Len() != 0 || a.Preview.Blocked != 3 || a.Preview.LeftOut != 3 {
		t.Fatal(a.Preview)
	}
	if len(a.Preview.Gaps) != 1 {
		t.Fatal("blocked explanation missing", a.Preview.Gaps)
	}
}

func TestStreamArchiveFilterPreservesOrderAcrossIdentityChunks(t *testing.T) {
	previous := MaxArchiveRecords
	MaxArchiveRecords = 1001
	t.Cleanup(func() { MaxArchiveRecords = previous })
	times := make([]int, 1400)
	for i := range times {
		times[i] = i + 1
	}
	a, err := OpenArchive(context.Background(), "conversations.json", strings.NewReader("["+syntheticConversation("c", times...)+"]"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	seen, chunks := 0, 0
	err = a.Filter(context.Background(), func(ids []ArchiveIdentity) ([]bool, error) {
		chunks++
		keep := make([]bool, len(ids))
		for i := range ids {
			keep[i] = seen%2 == 0
			seen++
		}
		return keep, nil
	})
	if err != nil || seen != 1001 || chunks != 3 || a.Len() != 501 || a.Preview.LeftOut != 399 || a.Preview.Blocked != 0 {
		t.Fatal(a.Preview, seen, chunks, a.Len(), err)
	}
	records, err := a.Records(0, a.Len())
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range records {
		if r.ExpressedAt.Unix() != int64(1400-2*i) {
			t.Fatal("filter changed selection order", i, r)
		}
	}
}

func TestOpenArchiveCapturesValidZIPMediaCSVAndChatGPTAttachmentNames(t *testing.T) {
	// Minimal valid 20-byte PNG header + payload.
	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("IHDR-synthetic-png-data")...)
	convJSON := `[{"id":"c-flight","title":"飞行记录","current_node":"u1","mapping":{"u1":{"parent":null,"message":{"id":"u1","author":{"role":"user"},"create_time":1754478739,"metadata":{"attachments":[{"name":"image(20260806-111219).png","mime_type":"image/png"}]},"content":{"parts":["看下我的主页截图",{"asset_pointer":"file-service://file-abc"}]}}}}}]`
	csvData := "Date,Airline,Flight,From,To\n2024-05-01,Loong Air,GJ8888,HGH,CTU\n"

	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	addEntry := func(name string, payload []byte) {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
	addEntry("conversations.json", []byte(convJSON))
	addEntry("image(20260806-111219).png", pngBytes)
	addEntry("flighty_export.csv", []byte(csvData))
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}

	a, err := OpenArchive(context.Background(), "chatgpt-export.zip", bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("OpenArchive: %v", err)
	}
	defer a.Close()

	if a.Preview.Attachments != 1 || len(a.Media()) != 1 {
		t.Fatalf("expected 1 valid PNG media captured, got preview=%+v media=%+v", a.Preview, a.Media())
	}
	m := a.Media()[0]
	if m.Name != "image(20260806-111219).png" || m.MediaType != "image/png" {
		t.Fatalf("unexpected archive media entry: %+v", m)
	}
	rc, err := a.OpenMedia(m.ZipPath)
	if err != nil {
		t.Fatalf("OpenMedia: %v", err)
	}
	gotPNG, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(gotPNG, pngBytes) {
		t.Fatalf("OpenMedia bytes mismatch")
	}

	recs, err := a.Records(0, a.Len())
	if err != nil {
		t.Fatalf("Records: %v", err)
	}
	var sawCSV, sawAttName bool
	for _, r := range recs {
		if strings.Contains(r.Text, "Loong Air") && r.Title == "flighty_export.csv" {
			sawCSV = true
		}
		if strings.Contains(r.Text, "[附件：image(20260806-111219).png]") {
			sawAttName = true
		}
	}
	if !sawCSV || !sawAttName {
		t.Fatalf("expected CSV record and preserved ChatGPT attachment filename, got sawCSV=%v sawAttName=%v recs=%+v", sawCSV, sawAttName, recs)
	}
}
