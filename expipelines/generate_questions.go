package expipelines

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/XiaoConstantine/dspy-go/pkg/core"
	"github.com/XiaoConstantine/dspy-go/pkg/modules"
	"github.com/sam-k0/goexamgen/exsignatures"
	"github.com/sam-k0/goexamgen/extypes"
)

// Pipelines

// cropLength is the maximum number of characters logged per question, answer or LLM response.
const cropLength = 50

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

	result, err := askLLM(program, input, fmt.Sprintf("generating %d questions in %s", p.QuestionCount, p.QuizLanguage))
	if err != nil {
		log.Fatalf("Error executing program: %v", err)
	}

	topic := cleanTopic(result["topic"])
	log.Printf("Topic: %s", crop(topic))

	questions := parseStringList(result["output_content"])
	if len(questions) == 0 {
		log.Printf("No questions could be parsed from the response, retrying with a stricter prompt")
		input["input_prompt"] = "Generate possible exam questions from the provided context. Your response must start with OutputContent: followed by a JSON array of exactly the requested number of question strings, then Topic: followed by a short title."
		result, err = askLLM(program, input, fmt.Sprintf("retrying %d questions in %s", p.QuestionCount, p.QuizLanguage))
		if err != nil {
			log.Fatalf("Error executing retry program: %v", err)
		}

		topic = cleanTopic(result["topic"])
		log.Printf("Topic: %s", crop(topic))

		questions = parseStringList(result["output_content"])
		if len(questions) == 0 {
			log.Printf("Question generation failed, no questions were parsed")
			return nil
		}
	}

	for i, question := range questions {
		log.Printf("Question %d: %s", i+1, crop(question))
	}

	answers := p.generateAnswers(questions)
	questionAnswerPairs := make([]extypes.GeneratedQuestion, 0, len(questions))
	for i, question := range questions {
		answer := answerForQuestion(answers, question)
		log.Printf("Answer %d: %s", i+1, crop(answer))
		questionAnswerPairs = append(questionAnswerPairs, extypes.GeneratedQuestion{
			Question:  question,
			Answer:    answer,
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

	result, err := askLLM(program, input, fmt.Sprintf("generating answers for %d questions", len(questions)))
	if err != nil {
		log.Printf("Error executing answer program: %v", err)
		return nil
	}

	answers := parseAnswers(questions, result["output_content"])
	if len(answers) == 0 {
		log.Printf("Answer generation returned no usable answers, retrying with a stricter prompt")
		input["input_prompt"] = "Generate the correct answer for each question. Your response must start with OutputContent: followed by a JSON object whose keys are the questions and whose values are the answers."

		result, err = askLLM(program, input, fmt.Sprintf("retrying answers for %d questions", len(questions)))
		if err != nil {
			log.Printf("Error executing answer retry program: %v", err)
			return nil
		}

		answers = parseAnswers(questions, result["output_content"])
		if len(answers) == 0 {
			log.Printf("Answer generation failed, questions will be exported without answers")
		}
	}

	return answers
}

// askLLM runs the program and logs the request and a cropped response so that the
// traffic between the app and the LLM stays visible in the server log.
func askLLM(program core.Program, input map[string]interface{}, description string) (map[string]interface{}, error) {
	log.Printf("LLM request: %s", description)

	start := time.Now()
	result, err := program.Execute(context.Background(), input)
	elapsed := time.Since(start).Round(time.Millisecond)
	if err != nil {
		log.Printf("LLM failed after %s", elapsed)
		return nil, err
	}

	log.Printf("LLM response after %s: %s", elapsed, crop(result["output_content"]))
	return result, nil
}

// crop renders a value as a single log-friendly line of at most cropLength characters.
func crop(value any) string {
	text := normalizeTextWhitespace(fmt.Sprint(value))

	runes := []rune(text)
	if len(runes) <= cropLength {
		return text
	}
	return string(runes[:cropLength]) + "..."
}

func parseAnswers(questions []string, value any) map[string]string {
	answers := parseStringMap(value)
	if orderedAnswers := parseStringList(value); len(answers) == 0 && len(orderedAnswers) > 0 {
		answers = mapAnswersByQuestionOrder(questions, orderedAnswers)
	}
	return mapIndexedAnswersToQuestions(questions, answers)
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
			items = appendNonEmpty(items, questionTextFromValue(item))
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
		for question, answer := range typed {
			answers[extractQuestionText(question)] = strings.TrimSpace(answer)
		}
	case map[string]any:
		for question, answer := range typed {
			answers[extractQuestionText(question)] = strings.TrimSpace(fmt.Sprint(answer))
		}
	case string:
		var parsed map[string]string
		if err := json.Unmarshal([]byte(typed), &parsed); err == nil {
			return parseStringMap(parsed)
		}

		var parsedAny map[string]any
		if err := json.Unmarshal([]byte(typed), &parsedAny); err == nil {
			return parseStringMap(parsedAny)
		}
	}

	return answers
}

func answerForQuestion(answers map[string]string, question string) string {
	if answer := strings.TrimSpace(answers[question]); answer != "" {
		return answer
	}

	lookups := map[string]string{}
	for answerQuestion, answer := range answers {
		answer = strings.TrimSpace(answer)
		if answer == "" {
			continue
		}

		for _, key := range []string{
			answerQuestion,
			extractQuestionText(answerQuestion),
			questionStem(answerQuestion),
			questionStem(extractQuestionText(answerQuestion)),
		} {
			if normalized := normalizeQuestionKey(key); normalized != "" {
				lookups[normalized] = answer
			}
		}
	}

	for _, key := range []string{
		question,
		extractQuestionText(question),
		questionStem(question),
		questionStem(extractQuestionText(question)),
	} {
		if answer := lookups[normalizeQuestionKey(key)]; answer != "" {
			return answer
		}
	}

	return ""
}

func mapAnswersByQuestionOrder(questions []string, orderedAnswers []string) map[string]string {
	answers := make(map[string]string)
	for i, question := range questions {
		if i >= len(orderedAnswers) {
			break
		}
		if answer := strings.TrimSpace(orderedAnswers[i]); answer != "" {
			answers[question] = answer
		}
	}
	return answers
}

func mapIndexedAnswersToQuestions(questions []string, answers map[string]string) map[string]string {
	for key, answer := range answers {
		index, ok := answerIndex(key)
		if !ok || index < 0 || index >= len(questions) {
			continue
		}
		if strings.TrimSpace(answers[questions[index]]) == "" {
			answers[questions[index]] = answer
		}
	}
	return answers
}

func answerIndex(key string) (int, bool) {
	normalized := strings.ToLower(strings.TrimSpace(key))
	normalized = strings.TrimPrefix(normalized, "question")
	normalized = strings.TrimPrefix(normalized, "q")
	normalized = strings.Trim(normalized, " .:-#")

	index, err := strconv.Atoi(normalized)
	if err != nil {
		return 0, false
	}
	return index - 1, true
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
		return questionTextFromObject(object)
	}

	return text
}

func questionTextFromValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return extractQuestionText(typed)
	case map[string]any:
		return questionTextFromObject(typed)
	case map[string]string:
		object := make(map[string]any, len(typed))
		for key, value := range typed {
			object[key] = value
		}
		return questionTextFromObject(object)
	default:
		return extractQuestionText(fmt.Sprint(typed))
	}
}

func questionTextFromObject(object map[string]any) string {
	question := firstObjectString(object, "question", "text", "prompt", "stem")
	if question == "" {
		return ""
	}

	options := firstObjectValue(object, "options", "choices", "answer_options", "answers")
	formattedOptions := formatOptions(options)
	if len(formattedOptions) == 0 {
		return strings.TrimSpace(question)
	}

	return strings.TrimSpace(question) + "\n" + strings.Join(formattedOptions, "\n")
}

func firstObjectString(object map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := object[key]; ok {
			if text := strings.TrimSpace(fmt.Sprint(value)); text != "" {
				return text
			}
		}
	}
	return ""
}

func firstObjectValue(object map[string]any, keys ...string) any {
	for _, key := range keys {
		if value, ok := object[key]; ok {
			return value
		}
	}
	return nil
}

func formatOptions(value any) []string {
	switch typed := value.(type) {
	case nil:
		return nil
	case []string:
		options := make([]string, 0, len(typed))
		for i, option := range typed {
			options = appendNonEmpty(options, formatOption(i, option))
		}
		return options
	case []any:
		options := make([]string, 0, len(typed))
		for i, option := range typed {
			options = appendNonEmpty(options, formatOption(i, option))
		}
		return options
	case map[string]any:
		options := make([]string, 0, len(typed))
		for _, key := range []string{"A", "B", "C", "D", "E", "a", "b", "c", "d", "e"} {
			if option, ok := typed[key]; ok {
				options = appendNonEmpty(options, fmt.Sprintf("%s. %s", strings.ToUpper(key), strings.TrimSpace(fmt.Sprint(option))))
			}
		}
		return options
	case string:
		text := strings.TrimSpace(typed)
		if text == "" {
			return nil
		}

		var parsed []any
		if err := json.Unmarshal([]byte(text), &parsed); err == nil {
			return formatOptions(parsed)
		}
		return []string{text}
	default:
		return []string{strings.TrimSpace(fmt.Sprint(typed))}
	}
}

func formatOption(index int, value any) string {
	switch typed := value.(type) {
	case map[string]any:
		label := firstObjectString(typed, "label", "key", "letter")
		text := firstObjectString(typed, "text", "option", "answer", "value")
		if label == "" {
			label = optionLabel(index)
		}
		if text == "" {
			text = strings.TrimSpace(fmt.Sprint(value))
		}
		return fmt.Sprintf("%s. %s", strings.TrimRight(label, ".)"), text)
	default:
		text := strings.TrimSpace(fmt.Sprint(value))
		if hasOptionLabel(text) {
			return text
		}
		return fmt.Sprintf("%s. %s", optionLabel(index), text)
	}
}

func optionLabel(index int) string {
	if index >= 0 && index < 26 {
		return string(rune('A' + index))
	}
	return strconv.Itoa(index + 1)
}

func hasOptionLabel(text string) bool {
	trimmed := strings.TrimSpace(text)
	if len(trimmed) < 2 {
		return false
	}
	if len(trimmed) >= 3 && trimmed[0] == '(' {
		second := trimmed[1]
		return ((second >= 'A' && second <= 'Z') || (second >= 'a' && second <= 'z')) && trimmed[2] == ')'
	}
	first := trimmed[0]
	return ((first >= 'A' && first <= 'Z') || (first >= 'a' && first <= 'z')) &&
		(trimmed[1] == '.' || trimmed[1] == ')')
}

func questionStem(question string) string {
	text := normalizeTextWhitespace(question)
	optionMarkers := []string{"(A)", "A)", "A.", " A ", "(a)", "a)", "a."}
	best := len(text)
	for _, marker := range optionMarkers {
		if idx := strings.Index(text, marker); idx > 0 && idx < best {
			best = idx
		}
	}
	return strings.TrimSpace(text[:best])
}

func normalizeQuestionKey(question string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(questionStem(question)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func normalizeTextWhitespace(text string) string {
	return strings.Join(strings.Fields(text), " ")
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
