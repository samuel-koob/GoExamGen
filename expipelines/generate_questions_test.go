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
