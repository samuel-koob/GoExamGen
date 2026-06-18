package expdf

import (
	"fmt"
	"strings"

	"codeberg.org/go-pdf/fpdf"
	"github.com/sam-k0/goexamgen/extypes"
)

const (
	pageMargin       = 18.0
	lineHeight       = 7.0
	answerLineHeight = 9.0
	questionGap      = 5.0
)

// WriteQuestionsPDF writes an exam-style PDF with questions, a blank separator page,
// and then the same questions with answers.
func WriteQuestionsPDF(path string, topic string, questions []extypes.GeneratedQuestion) error {
	topic = resolvedTopic(topic, questions)

	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(pageMargin, pageMargin, pageMargin)
	pdf.SetAutoPageBreak(true, pageMargin)
	pdf.SetTitle(topic, true)
	pdf.SetAuthor("GoExamGen", true)

	addQuestionsPage(pdf, topic, questions, false)
	pdf.AddPage()
	addQuestionsPage(pdf, topic, questions, true)

	return pdf.OutputFileAndClose(path)
}

func resolvedTopic(topic string, questions []extypes.GeneratedQuestion) string {
	topic = strings.TrimSpace(topic)
	if topic != "" {
		return topic
	}

	for _, question := range questions {
		topic = strings.TrimSpace(question.Reasoning)
		if topic != "" && topic != "<nil>" {
			return topic
		}
	}

	return "Generated Exam Questions"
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

	pdf.SetFont("Helvetica", "B", 18)
	pdf.MultiCell(0, 9, normalizeText(title), "", "L", false)
	pdf.Ln(3)

	pdf.SetFont("Helvetica", "", 12)
	pdf.Cell(0, 7, subtitle)
	pdf.Ln(12)
}

func addQuestion(pdf *fpdf.Fpdf, number int, question extypes.GeneratedQuestion, includeAnswer bool) {
	ensureQuestionStartSpace(pdf, includeAnswer)

	pdf.SetFont("Helvetica", "", 12)
	pdf.MultiCell(0, lineHeight, normalizeText(fmt.Sprintf("%d. %s", number, question.Question)), "", "L", false)

	if includeAnswer {
		pdf.Ln(1)
		pdf.SetFont("Helvetica", "B", 11)
		pdf.MultiCell(0, lineHeight, normalizeText("Answer: "+question.Answer), "", "L", false)
		pdf.Ln(questionGap)
		return
	}

	addAnswerLine(pdf)
	pdf.Ln(questionGap)
}

func ensureQuestionStartSpace(pdf *fpdf.Fpdf, includeAnswer bool) {
	_, pageHeight := pdf.GetPageSize()
	_, _, _, bottomMargin := pdf.GetMargins()

	neededHeight := lineHeight + questionGap
	if includeAnswer {
		neededHeight += lineHeight
	} else {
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
