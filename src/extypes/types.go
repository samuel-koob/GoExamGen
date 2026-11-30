package extypes

import "unicode"

const (
	MultipleChoice string = "Multiple Choice"
	TrueFalse      string = "True/False (Boolean)"
	ShortFreetext  string = "Short Written Free Text"
)

// MinPageLetters is the letter count below which a page counts as having no usable text:
// image-only scans, slides whose text is drawn as outlines, or title-only slides.
const MinPageLetters = 30

// Page is the content of one PDF page, numbered from 1.
type Page struct {
	Number int
	Text   string
	Source string // "text" (PDF text layer), "vision" or "ocr"
}

// Letters counts letters only, so page numbers and bullet glyphs do not count as content.
func (p Page) Letters() int {
	n := 0
	for _, r := range p.Text {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

type GeneratedQuestion struct {
	Question     string
	QuestionType string
	Answer       string
	SourcePages  []int
}
