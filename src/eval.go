package main

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/sam-k0/goexamgen/src/expipelines"
	"github.com/sam-k0/goexamgen/src/extypes"
)

// runEval generates a quiz from pdfPath with every question type, prints the questions and the
// quality report, and returns a non-zero exit code if an acceptance check fails.
func runEval(pdfPath string, count int) int {
	deck, err := pages.Read(context.Background(), pdfPath)
	if err != nil {
		log.Printf("Eval: %v", err)
		return 2
	}

	quiz := expipelines.NewGenerateQuestionsPipeline(deck, expipelines.WithQuestionCount(count)).Execute(context.Background())

	fmt.Printf("\n# %s\n\n", quiz.Title)
	for i, question := range quiz.Questions {
		fmt.Printf("%d. [%s, pages %v]\n%s\nAnswer: %s\n\n", i+1, question.QuestionType, question.SourcePages, question.Question, question.Answer)
	}
	fmt.Println(quiz.Stats)

	problems := quiz.Stats.Problems()
	if transcribed := countTranscribed(deck); transcribed > 0 {
		fmt.Printf("Pages transcribed from images: %d of %d\n", transcribed, len(deck))
	}
	if len(problems) == 0 {
		fmt.Println("Acceptance checks: PASS")
		return 0
	}
	fmt.Printf("Acceptance checks: FAIL\n- %s\n", strings.Join(problems, "\n- "))
	return 1
}

func countTranscribed(deck []extypes.Page) int {
	n := 0
	for _, page := range deck {
		if page.Source != "text" {
			n++
		}
	}
	return n
}
