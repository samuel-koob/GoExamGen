package extypes

const (
	MultipleChoice string = "Multiple Choice"
	TrueFalse      string = "True/False (Boolean)"
	ShortFreetext  string = "Short Written Free Text"
)

type GeneratedQuestion struct {
	Question     string
	QuestionType string
	Answer       string
	Reasoning    string
}
