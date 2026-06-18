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
