package expipelines

import (
	"reflect"
	"testing"
)

func TestParseStringListUsesFirstJSONArray(t *testing.T) {
	input := `["Question one?", "Question two?"]
["Answer one", "Answer two"]
["Question one?", "Question two?"]`

	got := parseStringList(input)
	want := []string{"Question one?", "Question two?"}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseStringList() = %#v, want %#v", got, want)
	}
}

func TestParseGeneratedQuestionsPreservesTypeAndOptions(t *testing.T) {
	input := `[
		{"type":"Multiple Choice","question":"Which option is correct?","options":["Wrong","Right"]},
		{"type":"True/False (Boolean)","question":"This statement is true."},
		{"type":"Short Written Free Text","question":"Explain why."}
	]`

	got := parseGeneratedQuestions(input)
	want := []struct {
		question string
		kind     string
	}{
		{"Which option is correct?\nA. Wrong\nB. Right", "Multiple Choice"},
		{"This statement is true.", "True/False (Boolean)"},
		{"Explain why.", "Short Written Free Text"},
	}

	if len(got) != len(want) {
		t.Fatalf("parseGeneratedQuestions() returned %d questions, want %d", len(got), len(want))
	}
	for i, question := range got {
		if question.Question != want[i].question || question.QuestionType != want[i].kind {
			t.Errorf("question %d = (%q, %q), want (%q, %q)", i+1, question.Question, question.QuestionType, want[i].question, want[i].kind)
		}
	}
}

func TestParseGeneratedQuestionsRequiresType(t *testing.T) {
	if got := parseGeneratedQuestions(`[{"question":"Untyped question?"}]`); got != nil {
		t.Fatalf("parseGeneratedQuestions() = %#v, want nil for an untyped question", got)
	}
}

func TestParseStringListExtractsQuestionObjects(t *testing.T) {
	input := `["{\"question\":\"Question one?\",\"type\":\"True/False\"}", "{\"question\":\"Question two?\",\"type\":\"True/False\"}"]`

	got := parseStringList(input)
	want := []string{"Question one?", "Question two?"}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseStringList() = %#v, want %#v", got, want)
	}
}

func TestParseStringListPreservesMultipleChoiceOptions(t *testing.T) {
	input := `[
		{
			"question": "Which of the following is a potential future direction for research on prompt repetition?",
			"options": [
				"Finetune the model with repeated prompts",
				"Remove all prompt context",
				"Always disable prefill",
				"Use only image inputs"
			]
		}
	]`

	got := parseStringList(input)
	want := []string{"Which of the following is a potential future direction for research on prompt repetition?\nA. Finetune the model with repeated prompts\nB. Remove all prompt context\nC. Always disable prefill\nD. Use only image inputs"}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseStringList() = %#v, want %#v", got, want)
	}
}

func TestExtractQuestionTextPreservesLabeledMultipleChoiceOptions(t *testing.T) {
	input := `{"question":"Which method helps?","choices":[{"label":"A","text":"Padding"},{"label":"B","text":"Prompt repetition"}]}`

	got := extractQuestionText(input)
	want := "Which method helps?\nA. Padding\nB. Prompt repetition"

	if got != want {
		t.Fatalf("extractQuestionText() = %q, want %q", got, want)
	}
}

func TestAnswerForQuestionMatchesMultipleChoiceStem(t *testing.T) {
	question := "Which prompting method improves performance? (A) Padding (B) Prompt repetition (C) Random truncation"
	answers := map[string]string{
		"Which prompting method improves performance?": "(B) Prompt repetition",
	}

	got := answerForQuestion(answers, question)
	want := "(B) Prompt repetition"

	if got != want {
		t.Fatalf("answerForQuestion() = %q, want %q", got, want)
	}
}

func TestParseAnswersMapsOrderedArrayToQuestions(t *testing.T) {
	questions := []string{"First question?", "Second question?"}
	got := parseAnswers(questions, `[
		"Answer to the first question",
		"Answer to the second question"
	]`)
	want := map[string]string{
		"First question?":  "Answer to the first question",
		"Second question?": "Answer to the second question",
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseAnswers() = %#v, want %#v", got, want)
	}
}

func TestHasAnswerForEveryQuestionRequiresQuestionMatches(t *testing.T) {
	questions := []string{"First question?", "Second question?"}
	answers := map[string]string{"unmatched key": "Some answer"}
	if hasAnswerForEveryQuestion(questions, answers) {
		t.Fatal("hasAnswerForEveryQuestion() = true for unmatched answer keys")
	}
}

func TestParseStringMapExtractsQuestionObjectKeys(t *testing.T) {
	input := `{"{\"question\":\"Which option is correct?\",\"type\":\"Multiple Choice\"}":"(A) Correct option"}`

	got := parseStringMap(input)
	want := map[string]string{"Which option is correct?": "(A) Correct option"}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseStringMap() = %#v, want %#v", got, want)
	}
}

func TestMapIndexedAnswersToQuestions(t *testing.T) {
	questions := []string{
		"Question one?",
		"Question two?",
	}
	answers := map[string]string{
		"Q1": "Answer one",
		"2":  "Answer two",
	}

	got := mapIndexedAnswersToQuestions(questions, answers)

	if got["Question one?"] != "Answer one" {
		t.Fatalf("first indexed answer = %q", got["Question one?"])
	}
	if got["Question two?"] != "Answer two" {
		t.Fatalf("second indexed answer = %q", got["Question two?"])
	}
}

func TestMapAnswersByQuestionOrder(t *testing.T) {
	questions := []string{"Question one?", "Question two?"}
	answers := []string{"Answer one", "Answer two"}

	got := mapAnswersByQuestionOrder(questions, answers)
	want := map[string]string{
		"Question one?": "Answer one",
		"Question two?": "Answer two",
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mapAnswersByQuestionOrder() = %#v, want %#v", got, want)
	}
}
