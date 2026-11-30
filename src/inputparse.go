package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/ledongthuc/pdf"
	"github.com/sam-k0/goexamgen/src/extypes"
)

// renderDPI keeps slide text legible for vision models and OCR without oversized images.
const renderDPI = 150

// transcribeWorkers bounds parallel transcription requests for one upload.
const transcribeWorkers = 4

// ReadPages returns the text layer of every page.
func ReadPages(filePath string) ([]extypes.Page, error) {
	pdf.DebugOn = false
	f, r, err := pdf.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open PDF: %w", err)
	}
	defer f.Close()

	pages := make([]extypes.Page, 0, r.NumPage())
	for i := 1; i <= r.NumPage(); i++ {
		page := r.Page(i)
		text := ""
		if !page.V.IsNull() {
			// Font resource names are page-local, so the map cannot be shared across pages.
			fonts := make(map[string]*pdf.Font)
			for _, name := range page.Fonts() {
				font := page.Font(name)
				fonts[name] = &font
			}
			if text, err = page.GetPlainText(fonts); err != nil {
				log.Printf("Page %d: text layer unreadable, treating it as empty: %v", i, err)
			}
		}
		pages = append(pages, extypes.Page{Number: i, Text: strings.TrimSpace(text), Source: "text"})
	}
	return pages, nil
}

// pageReader reads the text layer and transcribes pages that have none (scans, outlined slide text)
// from a rendered image.
type pageReader struct {
	source     string // Page.Source for transcribed pages: "vision" or "ocr"; empty disables the fallback
	cacheTag   string // separates cached transcriptions per method and model
	cacheDir   string // empty disables caching
	render     func(pdfPath string, page int) ([]byte, error)
	transcribe func(png []byte) (string, error)
	progress   func(done int, total int) // pages read so far; nil disables reporting
}

func (pr pageReader) Read(pdfPath string) ([]extypes.Page, error) {
	pages, err := ReadPages(pdfPath)
	if err != nil {
		return pages, err
	}

	// Pages with a text layer are done at once; each transcription finishes one more.
	var progressMu sync.Mutex
	done := 0
	pageDone := func() {
		progressMu.Lock()
		defer progressMu.Unlock()
		done++
		if pr.progress != nil {
			pr.progress(done, len(pages))
		}
	}
	for _, page := range pages {
		if pr.source == "" || page.Letters() >= extypes.MinPageLetters {
			pageDone()
		}
	}
	if pr.source == "" {
		return pages, nil
	}

	cacheDir, err := pr.cacheDirFor(pdfPath)
	if err != nil {
		log.Printf("Transcription cache disabled: %v", err)
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, transcribeWorkers)
	for i := range pages {
		if pages[i].Letters() >= extypes.MinPageLetters {
			continue
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			defer pageDone()

			page := &pages[i]
			text, err := pr.transcribeCached(pdfPath, page.Number, cacheDir)
			if err != nil {
				log.Printf("Page %d: %s fallback failed, keeping the text layer: %v", page.Number, pr.source, err)
				return
			}
			candidate := extypes.Page{Number: page.Number, Text: text, Source: pr.source}
			if candidate.Letters() > page.Letters() {
				*page = candidate
			}
		})
	}
	wg.Wait()

	for _, page := range pages {
		log.Printf("Page %d (%s, %d letters): %s", page.Number, page.Source, page.Letters(), crop(page.Text, 80))
	}
	return pages, nil
}

func (pr pageReader) transcribeCached(pdfPath string, page int, cacheDir string) (string, error) {
	cacheFile := ""
	if cacheDir != "" {
		cacheFile = filepath.Join(cacheDir, strconv.Itoa(page)+".txt")
		if cached, err := os.ReadFile(cacheFile); err == nil {
			return string(cached), nil
		}
	}

	png, err := pr.render(pdfPath, page)
	if err != nil {
		return "", err
	}
	text, err := pr.transcribe(png)
	if err != nil {
		return "", err
	}
	text = strings.TrimSpace(text)

	if cacheFile != "" {
		if err := os.WriteFile(cacheFile, []byte(text), 0o600); err != nil {
			log.Printf("Could not cache page %d: %v", page, err)
		}
	}
	return text, nil
}

// cacheDirFor keys the cache on the PDF bytes, so repeat uploads of the same deck skip transcription.
func (pr pageReader) cacheDirFor(pdfPath string) (string, error) {
	if pr.cacheDir == "" {
		return "", nil
	}
	file, err := os.Open(pdfPath)
	if err != nil {
		return "", err
	}
	defer file.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	hash.Write([]byte("\x00" + pr.cacheTag))
	dir := filepath.Join(pr.cacheDir, hex.EncodeToString(hash.Sum(nil))[:24])
	return dir, os.MkdirAll(dir, 0o700)
}

// renderPage renders one page to PNG with poppler's pdftoppm.
func renderPage(pdfPath string, page int) ([]byte, error) {
	dir, err := os.MkdirTemp("", "goexamgen-page-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	out := filepath.Join(dir, "page")
	n := strconv.Itoa(page)
	cmd := exec.Command("pdftoppm", "-f", n, "-l", n, "-r", strconv.Itoa(renderDPI), "-png", "-singlefile", pdfPath, out)
	if output, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("pdftoppm: %v: %s", err, strings.TrimSpace(string(output)))
	}
	return os.ReadFile(out + ".png")
}

// ocrImage runs Tesseract on a PNG.
func ocrImage(png []byte) (string, error) {
	cmd := exec.Command("tesseract", "stdin", "stdout")
	cmd.Stdin = bytes.NewReader(png)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("tesseract: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return string(output), nil
}

const visionPrompt = `Transcribe this presentation slide or document page into plain text.
- Put the slide title on the first line.
- Then copy every bullet point, label and table cell exactly as written. Write each table row on its own line with cells separated by " | ".
- Write arrows and flowchart connections as "A -> B".
- Do not explain, summarize or add anything that is not visible on the page.
Output only the transcription. If the page contains no text, output nothing.`

// visionClient transcribes page images through an OpenAI-compatible chat completions endpoint.
// dspy-go's OpenAI-compatible and Ollama clients drop image content, hence the direct request.
type visionClient struct {
	url    string
	apiKey string
	model  string
	client *http.Client
}

func (c visionClient) transcribe(png []byte) (string, error) {
	body, err := json.Marshal(map[string]any{
		"model":       c.model,
		"temperature": 0,
		"messages": []any{map[string]any{
			"role": "user",
			"content": []any{
				map[string]any{"type": "text", "text": visionPrompt},
				map[string]any{"type": "image_url", "image_url": map[string]string{
					"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
				}},
			},
		}},
	})
	if err != nil {
		return "", err
	}

	request, err := http.NewRequest(http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		request.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	response, err := c.client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()

	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if response.StatusCode >= http.StatusBadRequest {
		return "", fmt.Errorf("vision endpoint returned HTTP %d: %s", response.StatusCode, crop(string(responseBody), 300))
	}

	var completion struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(responseBody, &completion); err != nil {
		return "", fmt.Errorf("decode vision response: %w", err)
	}
	if len(completion.Choices) == 0 {
		return "", fmt.Errorf("vision response has no choices: %s", crop(string(responseBody), 300))
	}
	return completion.Choices[0].Message.Content, nil
}

// crop renders text as a single log-friendly line of at most limit characters.
func crop(text string, limit int) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "..."
}
