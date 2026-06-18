package expdf

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sam-k0/goexamgen/extypes"
)

func TestWriteQuestionsPDF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "questions.pdf")
	questions := []extypes.GeneratedQuestion{
		{
			Question:  "What is prompt repetition?",
			Answer:    "Repeating the input prompt.",
			Reasoning: "Prompt Repetition",
		},
	}

	if err := WriteQuestionsPDF(path, "", questions); err != nil {
		t.Fatalf("WriteQuestionsPDF() error = %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("expected PDF file: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("expected non-empty PDF file")
	}
}

func TestWriteQuestionsPDFWithManyLongQuestions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "many-questions.pdf")
	longQuestion := strings.Repeat("Explain how prompt repetition affects model behavior and why this matters for exam question generation. ", 4)

	questions := make([]extypes.GeneratedQuestion, 45)
	for i := range questions {
		questions[i] = extypes.GeneratedQuestion{
			Question:  fmt.Sprintf("%s Case %d.", longQuestion, i+1),
			Answer:    "It improves the model's access to prompt context without changing the required answer format.",
			Reasoning: "Prompt Repetition",
		}
	}

	if err := WriteQuestionsPDF(path, "", questions); err != nil {
		t.Fatalf("WriteQuestionsPDF() error = %v", err)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read generated PDF: %v", err)
	}

	pageCount := bytes.Count(content, []byte("/Type /Page"))
	if pageCount < 4 {
		t.Fatalf("expected multiple pages, got %d page objects", pageCount)
	}
}
