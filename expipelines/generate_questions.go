package expipelines

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/XiaoConstantine/dspy-go/pkg/core"
	"github.com/XiaoConstantine/dspy-go/pkg/modules"
	"github.com/sam-k0/goexamgen/exsignatures"
	"github.com/sam-k0/goexamgen/extypes"
)

// Pipelines

type GenerateQuestionsPipeline struct {
	KnowledgeContext string
	QuestionTypes    []string
	QuestionCount    int
	QuizLanguage     string
}

type GQPOption func(*GenerateQuestionsPipeline)

// options
func WithQuestionTypes(types []string) GQPOption {
	return func(p *GenerateQuestionsPipeline) {
		p.QuestionTypes = types
	}
}

func WithQuestionCount(count int) GQPOption {
	return func(p *GenerateQuestionsPipeline) {
		p.QuestionCount = count
	}
}

func WithLanguage(lang string) GQPOption {
	return func(p *GenerateQuestionsPipeline) {
		p.QuizLanguage = lang
	}
}

// constructor
func NewGenerateQuestionsPipeline(knowledge string, opts ...GQPOption) *GenerateQuestionsPipeline {
	p := &GenerateQuestionsPipeline{
		KnowledgeContext: knowledge,
		QuestionTypes:    []string{extypes.MultipleChoice, extypes.TrueFalse, extypes.ShortFreetext},
		QuestionCount:    5,
		QuizLanguage:     "English",
	}

	for _, opt := range opts {
		opt(p)
	}

	return p
}

// Methods
func (p *GenerateQuestionsPipeline) Execute() []extypes.GeneratedQuestion {

	questionPredictor := modules.NewPredict(exsignatures.GenerateQuestionsSignature).WithTextOutput()

	inputContent, err := json.Marshal([]string{})
	if err != nil {
		log.Fatalf("Error encoding input content: %v", err)
	}
	questionTypes, err := json.Marshal(p.QuestionTypes)
	if err != nil {
		log.Fatalf("Error encoding question types: %v", err)
	}

	input := map[string]interface{}{
		"input_content":  string(inputContent),
		"input_context":  p.KnowledgeContext,
		"input_prompt":   "Generate possible exam questions from the provided context.",
		"num_questions":  p.QuestionCount,
		"language":       p.QuizLanguage,
		"question_types": string(questionTypes),
	}

	program := core.NewProgram(
		map[string]core.Module{"questionPredictor": questionPredictor},
		func(ctx context.Context, inputs map[string]interface{}) (map[string]interface{}, error) {
			return questionPredictor.Process(ctx, inputs)
		},
	)

	result, err := program.Execute(context.Background(), input)
	if err != nil {
		log.Fatalf("Error executing program: %v", err)
	}

	topic := cleanTopic(result["topic"])
	fmt.Printf("Topic: %s\n", topic)
	fmt.Printf("Questions: %s\n", result["output_content"])

	questions := parseStringList(result["output_content"])
	if len(questions) == 0 {
		input["input_prompt"] = "Generate possible exam questions from the provided context. Your response must start with OutputContent: followed by a JSON array of exactly the requested number of question strings, then Topic: followed by a short title."
		result, err = program.Execute(context.Background(), input)
		if err != nil {
			log.Fatalf("Error executing retry program: %v", err)
		}

		topic = cleanTopic(result["topic"])
		fmt.Printf("Retry Topic: %s\n", topic)
		fmt.Printf("Retry Questions: %s\n", result["output_content"])

		questions = parseStringList(result["output_content"])
		if len(questions) == 0 {
			return nil
		}
	}

	answers := p.generateAnswers(questions)
	questionAnswerPairs := make([]extypes.GeneratedQuestion, 0, len(questions))
	for _, question := range questions {
		questionAnswerPairs = append(questionAnswerPairs, extypes.GeneratedQuestion{
			Question:  question,
			Answer:    answers[question],
			Reasoning: topic,
		})
	}

	return questionAnswerPairs
}

func (p *GenerateQuestionsPipeline) generateAnswers(questions []string) map[string]string {
	answerPredictor := modules.NewPredict(exsignatures.GenerateAnswersSignature).WithTextOutput()
	questionTypes := make([]string, len(questions))
	for i := range questionTypes {
		if len(p.QuestionTypes) == 1 {
			questionTypes[i] = p.QuestionTypes[0]
			continue
		}
		questionTypes[i] = strings.Join(p.QuestionTypes, ", ")
	}

	inputContent, err := json.Marshal(questions)
	if err != nil {
		log.Fatalf("Error encoding questions: %v", err)
	}
	inputQuestionTypes, err := json.Marshal(questionTypes)
	if err != nil {
		log.Fatalf("Error encoding question types: %v", err)
	}

	input := map[string]interface{}{
		"input_content":        string(inputContent),
		"input_context":        p.KnowledgeContext,
		"input_question_types": string(inputQuestionTypes),
		"input_prompt":         "Generate the correct answer for each question.",
	}

	program := core.NewProgram(
		map[string]core.Module{"answerPredictor": answerPredictor},
		func(ctx context.Context, inputs map[string]interface{}) (map[string]interface{}, error) {
			return answerPredictor.Process(ctx, inputs)
		},
	)

	result, err := program.Execute(context.Background(), input)
	if err != nil {
		log.Fatalf("Error executing answer program: %v", err)
	}

	fmt.Printf("Answers: %s\n", result["output_content"])

	return parseStringMap(result["output_content"])
}

func parseStringList(value any) []string {
	switch typed := value.(type) {
	case nil:
		return nil
	case []string:
		items := make([]string, 0, len(typed))
		for _, item := range typed {
			items = appendNonEmpty(items, extractQuestionText(item))
		}
		return items
	case []any:
		items := make([]string, 0, len(typed))
		for _, item := range typed {
			items = appendNonEmpty(items, extractQuestionText(fmt.Sprint(item)))
		}
		return items
	case string:
		var parsed []string
		if err := json.NewDecoder(strings.NewReader(typed)).Decode(&parsed); err == nil {
			return parseStringList(parsed)
		}

		var parsedAny []any
		if err := json.NewDecoder(strings.NewReader(typed)).Decode(&parsedAny); err == nil {
			return parseStringList(parsedAny)
		}

		lines := strings.Split(typed, "\n")
		items := make([]string, 0, len(lines))
		for _, line := range lines {
			line = strings.TrimSpace(line)
			line = strings.TrimLeft(line, "-*0123456789. )")
			items = appendNonEmpty(items, extractQuestionText(line))
		}
		return items
	default:
		return []string{extractQuestionText(fmt.Sprint(typed))}
	}
}

func parseStringMap(value any) map[string]string {
	answers := make(map[string]string)

	switch typed := value.(type) {
	case nil:
		return answers
	case map[string]string:
		return typed
	case map[string]any:
		for question, answer := range typed {
			answers[question] = fmt.Sprint(answer)
		}
	case string:
		var parsed map[string]string
		if err := json.Unmarshal([]byte(typed), &parsed); err == nil {
			return parsed
		}

		var parsedAny map[string]any
		if err := json.Unmarshal([]byte(typed), &parsedAny); err == nil {
			for question, answer := range parsedAny {
				answers[question] = fmt.Sprint(answer)
			}
		}
	}

	return answers
}

func appendNonEmpty(items []string, item string) []string {
	item = strings.TrimSpace(item)
	if item == "" {
		return items
	}
	return append(items, item)
}

func extractQuestionText(raw string) string {
	text := strings.TrimSpace(raw)
	text = strings.TrimPrefix(text, "[")
	text = strings.TrimSuffix(text, "]")
	text = strings.Trim(text, ",")
	text = strings.TrimSpace(text)

	var object map[string]any
	if err := json.Unmarshal([]byte(text), &object); err == nil {
		if question, ok := object["question"]; ok {
			return strings.TrimSpace(fmt.Sprint(question))
		}
	}

	return text
}

func cleanTopic(value any) string {
	text := strings.TrimSpace(fmt.Sprint(value))
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.TrimPrefix(line, "Topic:")
		line = strings.TrimSpace(line)
		line = strings.Trim(line, `"`)
		return line
	}
	return ""
}
