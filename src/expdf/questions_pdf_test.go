package expdf

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ledongthuc/pdf"
	"github.com/sam-k0/goexamgen/src/extypes"
)

func TestWriteQuestionsPDF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "questions.pdf")
	questions := []extypes.GeneratedQuestion{
		{
			Question:    "What is prompt repetition?",
			Answer:      "Repeating the input prompt.",
			SourcePages: []int{3},
		},
	}

	if err := WriteQuestionsPDF(path, "Prompt Repetition", questions); err != nil {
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

func TestShouldDrawAnswerLineOnlyForFreeText(t *testing.T) {
	tests := []struct {
		name         string
		questionType string
		want         bool
	}{
		{name: "multiple choice", questionType: extypes.MultipleChoice, want: false},
		{name: "true false", questionType: extypes.TrueFalse, want: false},
		{name: "free text", questionType: extypes.ShortFreetext, want: true},
		{name: "legacy question without type", want: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := shouldDrawAnswerLine(extypes.GeneratedQuestion{QuestionType: test.questionType})
			if got != test.want {
				t.Errorf("shouldDrawAnswerLine() = %t, want %t", got, test.want)
			}
		})
	}
}

func TestFormatMultipleChoiceQuestionPutsOptionsOnSeparateLines(t *testing.T) {
	question := "Which option is correct? A) First answer B) Second answer C) Third answer"
	want := "Which option is correct?\nA) First answer\nB) Second answer\nC) Third answer"

	if got := formatMultipleChoiceQuestion(question); got != want {
		t.Errorf("formatMultipleChoiceQuestion() = %q, want %q", got, want)
	}
}

func TestFormatMultipleChoiceQuestionPreservesQuestionWithoutMultipleOptions(t *testing.T) {
	question := "Is this statement true? A) Yes"
	if got := formatMultipleChoiceQuestion(question); got != question {
		t.Errorf("formatMultipleChoiceQuestion() = %q, want %q", got, question)
	}
}

func TestWriteQuestionsPDFWithManyLongQuestions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "many-questions.pdf")
	longQuestion := strings.Repeat("Explain how prompt repetition affects model behavior and why this matters for exam question generation. ", 4)

	questions := make([]extypes.GeneratedQuestion, 45)
	for i := range questions {
		questions[i] = extypes.GeneratedQuestion{
			Question:    fmt.Sprintf("%s Case %d.", longQuestion, i+1),
			Answer:      "It improves the model's access to prompt context without changing the required answer format.",
			SourcePages: []int{i + 1},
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

func TestWriteQuestionsPDFUnicode(t *testing.T) {
	if _, err := os.Stat(filepath.Join(unicodeFontDir, "UnDotum.ttf")); err != nil {
		t.Skip("fonts-unfonts-core not installed; Helvetica fallback cannot encode these characters")
	}
	path := filepath.Join(t.TempDir(), "unicode.pdf")
	// No Hangul: ledongthuc/pdf cannot decode 2-byte CIDs (poppler extracts it fine).
	want := "Prüfung äöü ÄÖÜ ß § 12 BGB"
	questions := []extypes.GeneratedQuestion{{Question: want, Answer: want}}

	if err := WriteQuestionsPDF(path, "Unicode", questions); err != nil {
		t.Fatalf("WriteQuestionsPDF() error = %v", err)
	}

	f, r, err := pdf.Open(path)
	if err != nil {
		t.Fatalf("open PDF: %v", err)
	}
	defer f.Close()
	text, err := r.Page(1).GetPlainText(nil)
	if err != nil {
		t.Fatalf("extract text: %v", err)
	}
	for _, word := range strings.Fields(want) {
		if !strings.Contains(text, word) {
			t.Errorf("PDF text missing %q; got %q", word, text)
		}
	}
}
