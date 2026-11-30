package expdf

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"codeberg.org/go-pdf/fpdf"
	"github.com/sam-k0/goexamgen/src/extypes"
)

const (
	pageMargin       = 18.0
	lineHeight       = 7.0
	answerLineHeight = 9.0
	questionGap      = 5.0
)

var multipleChoiceOptionPattern = regexp.MustCompile(`(?:^|\s)(?:\(([A-Da-d])\)|([A-Da-d])[.)])\s+`)

// WriteQuestionsPDF writes an exam-style PDF with questions, a blank separator page,
// and then the same questions with answers and their source pages.
func WriteQuestionsPDF(path string, topic string, questions []extypes.GeneratedQuestion) error {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		topic = "Generated Exam Questions"
	}

	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(pageMargin, pageMargin, pageMargin)
	pdf.SetAutoPageBreak(true, pageMargin)
	pdf.SetTitle(topic, true)
	pdf.SetAuthor("GoExamGen", true)
	pdf.SetFont(fontFamily(pdf), "", 12)

	addQuestionsPage(pdf, topic, questions, false)
	pdf.AddPage()
	addQuestionsPage(pdf, topic, questions, true)

	return pdf.OutputFileAndClose(path)
}

// unicodeFontDir is where Debian's fonts-unfonts-core package (installed in the Docker image) puts UnDotum.
// UnDotum covers Hangul, ÄÖÜäöüß and §; NanumGothic was rejected because it lacks Ä and Ö.
var unicodeFontDir = "/usr/share/fonts/truetype/unfonts-core"

// fontFamily registers UnDotum when installed, else falls back to Helvetica (no umlauts, §, Hangul).
func fontFamily(pdf *fpdf.Fpdf) string {
	// Read the bytes ourselves: fpdf's AddUTF8Font prefixes its font dir, breaking absolute paths.
	regular, err := os.ReadFile(filepath.Join(unicodeFontDir, "UnDotum.ttf"))
	if err != nil {
		return "Helvetica"
	}
	bold, err := os.ReadFile(filepath.Join(unicodeFontDir, "UnDotumBold.ttf"))
	if err != nil {
		return "Helvetica"
	}
	pdf.AddUTF8FontFromBytes("UnDotum", "", regular)
	pdf.AddUTF8FontFromBytes("UnDotum", "B", bold)
	return "UnDotum"
}

func addQuestionsPage(pdf *fpdf.Fpdf, title string, questions []extypes.GeneratedQuestion, includeAnswers bool) {
	pdf.AddPage()
	addHeader(pdf, title, includeAnswers)

	for i, question := range questions {
		addQuestion(pdf, i+1, question, includeAnswers)
	}
}

func addHeader(pdf *fpdf.Fpdf, title string, includeAnswers bool) {
	subtitle := "Questions"
	if includeAnswers {
		subtitle = "Questions and Answers"
	}

	pdf.SetFont("", "B", 18)
	pdf.MultiCell(0, 9, normalizeText(title), "", "L", false)
	pdf.Ln(3)

	pdf.SetFont("", "", 12)
	pdf.Cell(0, 7, subtitle)
	pdf.Ln(12)
}

func addQuestion(pdf *fpdf.Fpdf, number int, question extypes.GeneratedQuestion, includeAnswer bool) {
	ensureQuestionStartSpace(pdf, includeAnswer, question)

	pdf.SetFont("", "", 12)
	questionText := formatMultipleChoiceQuestion(question.Question)
	pdf.MultiCell(0, lineHeight, normalizeText(fmt.Sprintf("%d. %s", number, questionText)), "", "L", false)

	if includeAnswer {
		pdf.Ln(1)
		pdf.SetFont("", "B", 11)
		pdf.MultiCell(0, lineHeight, normalizeText("Answer: "+question.Answer), "", "L", false)
		if label := sourceLabel(question.SourcePages); label != "" {
			pdf.SetFont("", "", 9)
			pdf.MultiCell(0, 5, label, "", "L", false)
		}
		pdf.Ln(questionGap)
		return
	}

	if shouldDrawAnswerLine(question) {
		addAnswerLine(pdf)
	}
	pdf.Ln(questionGap)
}

// sourceLabel names the input pages a question was generated from, e.g. "Source: pages 5, 6".
func sourceLabel(pages []int) string {
	if len(pages) == 0 {
		return ""
	}
	numbers := make([]string, len(pages))
	for i, page := range pages {
		numbers[i] = strconv.Itoa(page)
	}
	if len(pages) == 1 {
		return "Source: page " + numbers[0]
	}
	return "Source: pages " + strings.Join(numbers, ", ")
}

func ensureQuestionStartSpace(pdf *fpdf.Fpdf, includeAnswer bool, question extypes.GeneratedQuestion) {
	_, pageHeight := pdf.GetPageSize()
	_, _, _, bottomMargin := pdf.GetMargins()

	neededHeight := lineHeight + questionGap
	if includeAnswer {
		neededHeight += lineHeight
	} else if shouldDrawAnswerLine(question) {
		neededHeight += answerLineHeight
	}

	if pdf.GetY()+neededHeight > pageHeight-bottomMargin {
		pdf.AddPage()
	}
}

func addAnswerLine(pdf *fpdf.Fpdf) {
	left, _, right, _ := pdf.GetMargins()
	pageWidth, _ := pdf.GetPageSize()
	y := pdf.GetY() + answerLineHeight - 2

	pdf.Line(left, y, pageWidth-right, y)
	pdf.Ln(answerLineHeight)
}

func shouldDrawAnswerLine(question extypes.GeneratedQuestion) bool {
	questionType := strings.ToLower(strings.TrimSpace(question.QuestionType))
	return questionType == "" || questionType == strings.ToLower(extypes.ShortFreetext) || questionType == "short answer" || questionType == "free text"
}

func formatMultipleChoiceQuestion(question string) string {
	matches := multipleChoiceOptionPattern.FindAllStringSubmatchIndex(question, -1)
	if len(matches) < 2 {
		return question
	}

	formatted := []string{strings.TrimSpace(question[:matches[0][0]])}
	for i, match := range matches {
		labelStart, labelEnd := match[2], match[3]
		if labelStart == -1 {
			labelStart, labelEnd = match[4], match[5]
		}
		optionEnd := len(question)
		if i+1 < len(matches) {
			optionEnd = matches[i+1][0]
		}
		optionText := strings.TrimSpace(question[match[1]:optionEnd])
		formatted = append(formatted, fmt.Sprintf("%s) %s", question[labelStart:labelEnd], optionText))
	}

	return strings.Join(formatted, "\n")
}

func normalizeText(text string) string {
	replacer := strings.NewReplacer(
		"\r", " ",
		"\t", " ",
		"“", `"`,
		"”", `"`,
		"’", "'",
		"‘", "'",
		"–", "-",
		"—", "-",
	)
	lines := strings.Split(replacer.Replace(text), "\n")
	for i, line := range lines {
		lines[i] = strings.Join(strings.Fields(line), " ")
	}
	return strings.Join(lines, "\n")
}
