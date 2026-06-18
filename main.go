package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/XiaoConstantine/dspy-go/pkg/core"
	"github.com/XiaoConstantine/dspy-go/pkg/llms"
	"github.com/XiaoConstantine/dspy-go/pkg/modules"
	"github.com/joho/godotenv"
	"github.com/sam-k0/goexamgen/expdf"
	"github.com/sam-k0/goexamgen/expipelines"
	"github.com/sam-k0/goexamgen/extypes"
)

func main() {

	err := godotenv.Load()
	if err != nil {
		log.Fatal(err)
	}

	/*llm, err := llms.NewOllamaLLM(
	core.ModelID(os.Getenv("MODEL")),
	llms.WithBaseURL(os.Getenv("LLM_BASE_URL")))*/
	llm, err := llms.NewLlamacppLLM(
		os.Getenv("LLM_BASE_URL"))
	if err != nil {
		log.Fatalf("Failed to create LLM: %v", err)
	}
	core.SetDefaultLLM(llm)

	content := ReadPdf("pr.pdf")
	//fmt.Println(content)

	signature := core.NewSignature(
		[]core.InputField{
			{Field: core.NewField("content", core.WithDescription("The content to summarize"))},
		},
		[]core.OutputField{
			{Field: core.NewField("condensed", core.WithDescription("The condensed content"))},
		},
	).WithInstruction("You are an expert summarizer. Summarize the content.")

	predictor := modules.NewPredict(signature).WithTextOutput()
	ctx := context.Background()
	input := map[string]interface{}{
		"content": content,
	}

	condensed, err := predictor.Process(ctx, input)
	if err != nil {
		log.Fatalf("Prediction failed: %v", err)
	}

	fmt.Println(condensed["condensed"])

	qagen := expipelines.NewGenerateQuestionsPipeline(
		content,
		expipelines.WithLanguage("English"),
		expipelines.WithQuestionCount(10),
		expipelines.WithQuestionTypes([]string{extypes.TrueFalse, extypes.MultipleChoice, extypes.ShortFreetext}))

	result := qagen.Execute()
	fmt.Println("------------------------------------ RESULT ---------------------")

	for _, r := range result {
		fmt.Println(r.Question)
		fmt.Println(r.Answer)
		fmt.Println(r.Reasoning)
		fmt.Println("------")
	}

	if err := expdf.WriteQuestionsPDF("questions.pdf", "", result); err != nil {
		log.Fatalf("Failed to write questions PDF: %v", err)
	}
	fmt.Println("Wrote questions.pdf")

}
