package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"codeberg.org/go-pdf/fpdf"
	"github.com/sam-k0/goexamgen/src/extypes"
)

func TestChatAPIPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "default", want: "/v1/chat/completions"},
		{name: "Open WebUI", path: "/api/chat/completions", want: "/api/chat/completions"},
		{name: "missing leading slash", path: "api/chat/completions", want: "/api/chat/completions"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := chatAPIPath(test.path); got != test.want {
				t.Errorf("chatAPIPath(%q) = %q, want %q", test.path, got, test.want)
			}
		})
	}
}

func TestLLMErrorLoggingTransportLogsAndPreservesResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"detail":"model unavailable"}`, http.StatusBadRequest)
	}))
	defer server.Close()

	originalOutput := log.Writer()
	var logOutput strings.Builder
	log.SetOutput(&logOutput)
	t.Cleanup(func() { log.SetOutput(originalOutput) })

	client := &http.Client{Transport: llmErrorLoggingTransport{base: http.DefaultTransport}}
	response, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("GET error = %v", err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	if !strings.Contains(string(body), "model unavailable") {
		t.Fatalf("response body = %q, want original error body", body)
	}
	if !strings.Contains(logOutput.String(), "HTTP 400") || !strings.Contains(logOutput.String(), "model unavailable") {
		t.Fatalf("log output = %q, want status and error detail", logOutput.String())
	}
}

// writeDeck writes a PDF whose pages are either real text ("text") or an embedded picture
// without a text layer ("image"), like a scanned page.
func writeDeck(t *testing.T, kinds ...string) string {
	t.Helper()
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}

	doc := fpdf.New("L", "mm", "A4", "")
	doc.SetFont("Helvetica", "", 14)
	doc.RegisterImageOptionsReader("scan", fpdf.ImageOptions{ImageType: "PNG"}, &picture)
	for _, kind := range kinds {
		doc.AddPage()
		if kind == "text" {
			doc.MultiCell(0, 8, "Insulin therapy gradually reduces hyperglycemia and stops ketogenesis in diabetic ketoacidosis.", "", "L", false)
		} else {
			doc.ImageOptions("scan", 10, 10, 200, 150, false, fpdf.ImageOptions{ImageType: "PNG"}, 0, "")
		}
	}
	path := filepath.Join(t.TempDir(), "deck.pdf")
	if err := doc.OutputFileAndClose(path); err != nil {
		t.Fatal(err)
	}
	return path
}

// fakeReader renders nothing and transcribes every page to the same text, counting calls.
func fakeReader(t *testing.T, calls *atomic.Int32) pageReader {
	return pageReader{
		source:   "vision",
		cacheTag: "vision:test",
		cacheDir: t.TempDir(),
		render:   func(string, int) ([]byte, error) { return []byte("png"), nil },
		transcribe: func(context.Context, []byte) (string, error) {
			calls.Add(1)
			return "Fluid Therapy\nReplace volume deficit and improve tissue perfusion", nil
		},
	}
}

func TestPageReaderFallsBackOnlyOnLowTextPages(t *testing.T) {
	tests := []struct {
		name  string
		kinds []string
		want  []string
	}{
		{"text deck", []string{"text", "text"}, []string{"text", "text"}},
		{"image deck", []string{"image", "image"}, []string{"vision", "vision"}},
		{"mixed deck", []string{"text", "image", "text"}, []string{"text", "vision", "text"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			deck, err := fakeReader(t, &calls).Read(context.Background(), writeDeck(t, test.kinds...))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, page := range deck {
				got = append(got, page.Source)
				if page.Letters() < extypes.MinPageLetters {
					t.Errorf("page %d still has no usable text: %q", page.Number, page.Text)
				}
			}
			if strings.Join(got, ",") != strings.Join(test.want, ",") {
				t.Errorf("sources = %v, want %v", got, test.want)
			}
		})
	}
}

func TestPageReaderCachesTranscriptions(t *testing.T) {
	var calls atomic.Int32
	reader := fakeReader(t, &calls)
	path := writeDeck(t, "image", "image")

	if _, err := reader.Read(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	reader.transcribe = func(context.Context, []byte) (string, error) { return "", errors.New("must not be called") }
	deck, err := reader.Read(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || deck[0].Source != "vision" {
		t.Errorf("calls = %d, page 1 source = %q; want 2 calls and cached vision text", calls.Load(), deck[0].Source)
	}
}

func TestPageReaderKeepsTextLayerWhenFallbackFails(t *testing.T) {
	reader := pageReader{
		source: "vision",
		render: func(string, int) ([]byte, error) { return nil, errors.New("pdftoppm missing") },
	}
	deck, err := reader.Read(context.Background(), writeDeck(t, "image"))
	if err != nil || len(deck) != 1 || deck[0].Source != "text" {
		t.Fatalf("Read() = %+v, %v; want the empty text-layer page", deck, err)
	}
}

func TestPageReaderStopsWhenContextEnds(t *testing.T) {
	var calls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := fakeReader(t, &calls).Read(ctx, writeDeck(t, "image", "image"))
	if !errors.Is(err, context.Canceled) || calls.Load() != 0 {
		t.Errorf("err = %v, transcriptions = %d; want context.Canceled and none", err, calls.Load())
	}
}

// The endocrine deck draws its slide text as outlines: only page 5 has a real text layer.
func TestEndocrineDeckNeedsFallback(t *testing.T) {
	const fixture = "testdata/endocrine-emergency.pdf"
	if _, err := os.Stat(fixture); err != nil {
		t.Skip("fixture deck not present")
	}
	var calls atomic.Int32
	deck, err := fakeReader(t, &calls).Read(context.Background(), fixture)
	if err != nil {
		t.Fatal(err)
	}
	if len(deck) != 41 || calls.Load() != 40 || deck[4].Source != "text" {
		t.Errorf("pages = %d, transcriptions = %d, page 5 source = %q; want 41, 40, text", len(deck), calls.Load(), deck[4].Source)
	}
}

func TestPageReaderReportsEveryPage(t *testing.T) {
	var calls atomic.Int32
	reader := fakeReader(t, &calls)
	var reported []int
	reader.progress = func(done, total int) {
		if total != 3 {
			t.Errorf("total = %d, want 3", total)
		}
		reported = append(reported, done)
	}
	if _, err := reader.Read(context.Background(), writeDeck(t, "text", "image", "image")); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(reported) != "[1 2 3]" {
		t.Errorf("reported %v, want [1 2 3]", reported)
	}
}

func TestProgressEndpoint(t *testing.T) {
	get := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handleProgress(recorder, httptest.NewRequest(http.MethodGet, "/progress?job=abc", nil))
		return recorder
	}

	report, forget := trackProgress("abc")
	report("Extracting text", 2, 5)
	if got := strings.TrimSpace(get().Body.String()); got != `{"step":"Extracting text","done":2,"total":5}` {
		t.Errorf("body = %s", got)
	}
	forget()
	if code := get().Code; code != http.StatusNoContent {
		t.Errorf("after forget: status %d, want 204", code)
	}

	report, _ = trackProgress(strings.Repeat("x", maxJobIDLength+1))
	report("ignored", 0, 0)
	if len(progressByJob) != 0 {
		t.Errorf("oversized job id was tracked: %v", progressByJob)
	}
}
