package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/XiaoConstantine/dspy-go/pkg/core"
	"github.com/XiaoConstantine/dspy-go/pkg/llms"
	"github.com/joho/godotenv"
	"github.com/sam-k0/goexamgen/src/expdf"
	"github.com/sam-k0/goexamgen/src/expipelines"
	"github.com/sam-k0/goexamgen/src/extypes"
)

const maxUploadSize = 64 << 20

// generationSlots bounds concurrent generations (MAX_PARALLEL_GENERATIONS); main resizes it after loading .env.
var generationSlots = make(chan struct{}, 1)

// generationTimeout stops a generation that holds its slot too long (GENERATION_TIMEOUT, in seconds).
var generationTimeout = 10 * time.Minute

// jobProgress is what the page polls from /progress while its upload is processed.
type jobProgress struct {
	Step  string `json:"step"`
	Done  int    `json:"done"`
	Total int    `json:"total"` // 0 means the step has no countable parts
}

var (
	progressMu    sync.Mutex
	progressByJob = map[string]jobProgress{}
)

// maxJobIDLength bounds the client-chosen job id kept in progressByJob.
const maxJobIDLength = 64

// Embedded so the binary runs from any working directory (go run ./src, go test, Docker).
//
//go:embed templates/index.html
var indexHTML string

var indexTemplate = template.Must(template.New("index").Parse(indexHTML))

// pages reads uploads, transcribing pages without a text layer.
var pages pageReader

func main() {
	evalPath := flag.String("eval", "", "generate a quiz from this PDF, print the quality report and exit")
	evalCount := flag.Int("count", 10, "number of questions to generate with -eval")
	flag.Parse()

	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		log.Fatal(err)
	}

	// Load from config
	MODEL, ok := os.LookupEnv("MODEL")
	if !ok {
		log.Fatalf("Environment variable not defined: MODEL")
	}

	LLM_BASE_URL, ok := os.LookupEnv("LLM_BASE_URL")
	if !ok {
		log.Fatalf("Environment variable not defined: LLM_BASE_URL")
		os.Exit(1)
	}

	PROVIDER, ok := os.LookupEnv("PROVIDER")
	if !ok {
		log.Fatalf("Environment variable not defined: PROVIDER")
		os.Exit(1)
	}

	log.Printf("Starting up with MODEL=%v LLM_BASE_URL=%v PROVIDER=%v", MODEL, LLM_BASE_URL, PROVIDER)

	switch strings.ToLower(PROVIDER) {
	case "ollama":
		llm, llmerr := llms.NewOllamaLLM(core.ModelID(MODEL), llms.WithBaseURL(LLM_BASE_URL))
		if llmerr != nil {
			log.Fatalf("Failed to create LLM: %v", llmerr)
			os.Exit(1)
		}
		client := llm.GetHTTPClient()
		baseTransport := client.Transport
		if baseTransport == nil {
			baseTransport = http.DefaultTransport
		}
		client.Transport = llmErrorLoggingTransport{base: baseTransport}
		core.SetDefaultLLM(llm)

	case "llamacpp":
		// Use the OpenAI-compatible chat endpoint instead of llama.cpp's raw /completion
		llm, llmerr := llms.NewOpenAICompatible(
			"llamacpp",
			core.ModelID(MODEL),
			chatBaseURL(LLM_BASE_URL),
			llms.WithOpenAIPath(chatAPIPath(os.Getenv("LLM_API_PATH"))),
			llms.WithAPIKey(envOrDefault("LLM_API_KEY", "-")),
			llms.WithOpenAITimeout(10*time.Minute),
		)
		if llmerr != nil {
			log.Fatalf("Failed to create LLM: %v", llmerr)
			os.Exit(1)
		}
		core.SetDefaultLLM(llm)
	default:
		log.Fatalf("Unexpected environment value for PROVIDER: %v, must be either llamacpp or ollama!", PROVIDER)
		os.Exit(1)
	}

	var err error
	if pages, err = newPageReader(MODEL, LLM_BASE_URL); err != nil {
		log.Fatal(err)
	}

	if *evalPath != "" {
		os.Exit(runEval(*evalPath, *evalCount))
	}

	parallel, err := strconv.Atoi(envOrDefault("MAX_PARALLEL_GENERATIONS", "2"))
	if err != nil || parallel < 1 {
		log.Fatalf("MAX_PARALLEL_GENERATIONS must be a positive number, got %q", os.Getenv("MAX_PARALLEL_GENERATIONS"))
	}
	generationSlots = make(chan struct{}, parallel)
	timeoutSeconds, err := strconv.Atoi(envOrDefault("GENERATION_TIMEOUT", "600"))
	if err != nil || timeoutSeconds < 1 {
		log.Fatalf("GENERATION_TIMEOUT must be a positive number of seconds, got %q", os.Getenv("GENERATION_TIMEOUT"))
	}
	generationTimeout = time.Duration(timeoutSeconds) * time.Second
	log.Printf("Running up to %d generations in parallel, each stopped after %s", parallel, generationTimeout)

	mux := http.NewServeMux()
	mux.HandleFunc("/", handleIndex)
	mux.HandleFunc("/generate", handleGenerate)
	mux.HandleFunc("/progress", handleProgress)

	addr := ":" + envOrDefault("PORT", "8081")
	log.Printf("GoExamGen listening on http://localhost%s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	renderIndex(w, "")
}

func handleGenerate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize)
	if err := r.ParseMultipartForm(maxUploadSize); err != nil {
		renderIndex(w, "Upload failed. Please choose a PDF under 64 MB.")
		return
	}

	count, err := parseQuestionCount(r.FormValue("count"))
	if err != nil {
		renderIndex(w, err.Error())
		return
	}

	questionTypes := selectedQuestionTypes(r)
	if len(questionTypes) == 0 {
		renderIndex(w, "Select at least one question type.")
		return
	}

	language := strings.TrimSpace(r.FormValue("language"))
	if language == "" {
		language = "English"
	}

	uploadPath, cleanup, err := saveUploadedPDF(r)
	if err != nil {
		renderIndex(w, err.Error())
		return
	}
	defer cleanup()

	report, forget := trackProgress(r.FormValue("job"))
	defer forget()

	// Transcription also calls the LLM, so it holds a slot too.
	select {
	case generationSlots <- struct{}{}:
	default:
		report("Waiting for another generation to finish", 0, 0)
		generationSlots <- struct{}{}
	}
	defer func() { <-generationSlots }()

	// The clock starts once a slot is free. Deriving from the request also stops uploads whose client left.
	ctx, cancel := context.WithTimeout(r.Context(), generationTimeout)
	defer cancel()
	timedOut := fmt.Sprintf("Generation stopped after %s. Try fewer questions or a smaller PDF.", generationTimeout)

	report("Extracting text", 0, 0)
	reader := pages
	reader.progress = func(done, total int) { report("Extracting text", done, total) }
	deck, err := reader.Read(ctx, uploadPath)
	if ctx.Err() != nil {
		renderIndex(w, timedOut)
		return
	}
	if err != nil {
		renderIndex(w, "Could not read the uploaded PDF.")
		return
	}
	if !hasReadableText(deck) {
		renderIndex(w, "No readable text was found in the uploaded PDF, not even on the rendered pages.")
		return
	}

	quiz := expipelines.NewGenerateQuestionsPipeline(
		deck,
		expipelines.WithLanguage(language),
		expipelines.WithQuestionCount(count),
		expipelines.WithQuestionTypes(questionTypes),
		expipelines.WithProgress(report),
	).Execute(ctx)
	if ctx.Err() != nil {
		renderIndex(w, timedOut)
		return
	}
	if len(quiz.Questions) == 0 {
		renderIndex(w, "Error generating questions. See the server log for details.")
		return
	}

	output, err := os.CreateTemp("", "goexamgen-*.pdf")
	if err != nil {
		http.Error(w, "failed to create output PDF", http.StatusInternalServerError)
		return
	}
	outputPath := output.Name()
	output.Close()
	defer os.Remove(outputPath)

	if err := expdf.WriteQuestionsPDF(outputPath, quiz.Title, quiz.Questions); err != nil {
		http.Error(w, "failed to write output PDF", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="questions.pdf"`)
	http.ServeFile(w, r, outputPath)
}

// trackProgress returns a function that publishes the job's progress and one that removes it.
// Without a usable job id (no JavaScript, or an oversized id) progress is not tracked.
func trackProgress(job string) (report func(step string, done int, total int), forget func()) {
	if job == "" || len(job) > maxJobIDLength {
		return func(string, int, int) {}, func() {}
	}
	report = func(step string, done int, total int) {
		progressMu.Lock()
		defer progressMu.Unlock()
		progressByJob[job] = jobProgress{Step: step, Done: done, Total: total}
	}
	forget = func() {
		progressMu.Lock()
		defer progressMu.Unlock()
		delete(progressByJob, job)
	}
	return report, forget
}

func handleProgress(w http.ResponseWriter, r *http.Request) {
	progressMu.Lock()
	progress, ok := progressByJob[r.URL.Query().Get("job")]
	progressMu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(progress)
}

// newPageReader configures the fallback for pages without a text layer from PAGE_FALLBACK:
// "vision" (default) sends the rendered page to VISION_MODEL, "ocr" runs Tesseract, "off" disables it.
func newPageReader(model string, baseURL string) (pageReader, error) {
	reader := pageReader{render: renderPage}
	if dir, err := os.UserCacheDir(); err == nil {
		reader.cacheDir = filepath.Join(dir, "goexamgen")
	}

	switch method := strings.ToLower(envOrDefault("PAGE_FALLBACK", "vision")); method {
	case "off":
		return pageReader{}, nil
	case "ocr":
		reader.source, reader.cacheTag, reader.transcribe = "ocr", "ocr", ocrImage
		warnIfMissing("tesseract")
	case "vision":
		visionModel := envOrDefault("VISION_MODEL", model)
		client := visionClient{
			url:    chatBaseURL(baseURL) + chatAPIPath(os.Getenv("LLM_API_PATH")),
			apiKey: envOrDefault("LLM_API_KEY", "-"),
			model:  visionModel,
			client: &http.Client{Timeout: 5 * time.Minute},
		}
		reader.source, reader.cacheTag, reader.transcribe = "vision", "vision:"+visionModel, client.transcribe
	default:
		return pageReader{}, fmt.Errorf("unexpected PAGE_FALLBACK %q, must be vision, ocr or off", method)
	}

	warnIfMissing("pdftoppm")
	log.Printf("Pages without a text layer are transcribed with %s", reader.cacheTag)
	return reader, nil
}

func warnIfMissing(command string) {
	if _, err := exec.LookPath(command); err != nil {
		log.Printf("WARNING: %s not found; pages without a text layer will be skipped", command)
	}
}

func hasReadableText(deck []extypes.Page) bool {
	for _, page := range deck {
		if page.Letters() >= extypes.MinPageLetters {
			return true
		}
	}
	return false
}

func renderIndex(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := indexTemplate.Execute(w, struct{ Error string }{Error: message}); err != nil {
		log.Printf("render index: %v", err)
	}
}

func parseQuestionCount(value string) (int, error) {
	count, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("Enter a valid number of questions.")
	}
	if count < 1 || count > 50 {
		return 0, fmt.Errorf("Question count must be between 1 and 50.")
	}
	return count, nil
}

func selectedQuestionTypes(r *http.Request) []string {
	allowed := map[string]bool{
		extypes.MultipleChoice: true,
		extypes.TrueFalse:      true,
		extypes.ShortFreetext:  true,
	}

	var selected []string
	for _, questionType := range r.MultipartForm.Value["question_type"] {
		if allowed[questionType] {
			selected = append(selected, questionType)
		}
	}
	return selected
}

func saveUploadedPDF(r *http.Request) (string, func(), error) {
	file, header, err := r.FormFile("pdf")
	if err != nil {
		return "", func() {}, fmt.Errorf("Choose a PDF file to upload.")
	}
	defer file.Close()

	if header == nil || !strings.EqualFold(filepath.Ext(header.Filename), ".pdf") {
		return "", func() {}, fmt.Errorf("Only PDF uploads are supported.")
	}

	tempFile, err := os.CreateTemp("", "goexamgen-upload-*.pdf")
	if err != nil {
		return "", func() {}, fmt.Errorf("Could not save uploaded PDF.")
	}
	cleanup := func() {
		os.Remove(tempFile.Name())
	}

	if _, err := io.Copy(tempFile, file); err != nil {
		tempFile.Close()
		cleanup()
		return "", func() {}, fmt.Errorf("Could not read uploaded PDF.")
	}
	if err := tempFile.Close(); err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("Could not save uploaded PDF.")
	}

	return tempFile.Name(), cleanup, nil
}

func chatBaseURL(baseURL string) string {
	url := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	url = strings.TrimSuffix(url, "/v1")
	return strings.TrimRight(url, "/")
}

func chatAPIPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "/v1/chat/completions"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return path
}

type llmErrorLoggingTransport struct {
	base http.RoundTripper
}

func (t llmErrorLoggingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := t.base.RoundTrip(request)
	if err != nil || response.StatusCode < http.StatusBadRequest {
		return response, err
	}

	const maxErrorBodyBytes = 1024
	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
	response.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), response.Body))
	if readErr != nil {
		log.Printf("LLM endpoint returned HTTP %d; could not read response body: %v", response.StatusCode, readErr)
		return response, nil
	}

	message := strings.TrimSpace(string(body))
	if len(body) == maxErrorBodyBytes {
		message += "..."
	}
	log.Printf("LLM endpoint returned HTTP %d: %s", response.StatusCode, message)
	return response, nil
}

func envOrDefault(name string, fallback string) string {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	return value
}
