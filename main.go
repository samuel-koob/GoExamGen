package main

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/XiaoConstantine/dspy-go/pkg/core"
	"github.com/XiaoConstantine/dspy-go/pkg/llms"
	"github.com/joho/godotenv"
	"github.com/sam-k0/goexamgen/expdf"
	"github.com/sam-k0/goexamgen/expipelines"
	"github.com/sam-k0/goexamgen/extypes"
)

const maxUploadSize = 64 << 20

var generationMu sync.Mutex

var indexTemplate = template.Must(template.ParseFiles("templates/index.html"))

func main() {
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

	mux := http.NewServeMux()
	mux.HandleFunc("/", handleIndex)
	mux.HandleFunc("/generate", handleGenerate)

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

	content, err := ReadPdfE(uploadPath)
	if err != nil {
		renderIndex(w, "Could not read text from the uploaded PDF.")
		return
	}
	if strings.TrimSpace(content) == "" {
		renderIndex(w, "The uploaded PDF did not contain extractable text.")
		return
	}

	generationMu.Lock()
	defer generationMu.Unlock()

	qagen := expipelines.NewGenerateQuestionsPipeline(
		content,
		expipelines.WithLanguage(language),
		expipelines.WithQuestionCount(count),
		expipelines.WithQuestionTypes(questionTypes),
	)
	questions := qagen.Execute()
	if len(questions) == 0 {
		renderIndex(w, "Error generating questions. The LLM's context size may be too small.")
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

	if err := expdf.WriteQuestionsPDF(outputPath, "", questions); err != nil {
		http.Error(w, "failed to write output PDF", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="questions.pdf"`)
	http.ServeFile(w, r, outputPath)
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
