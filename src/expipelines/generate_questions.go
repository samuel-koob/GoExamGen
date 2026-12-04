package expipelines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"math/rand/v2"
	"regexp"
	"strings"
	"time"

	"github.com/XiaoConstantine/dspy-go/pkg/core"
	"github.com/sam-k0/goexamgen/src/extypes"
)

// maxRetries is how often a question is regenerated after failing validation or verification
// before it is dropped.
const maxRetries = 2

// cropLength is the maximum number of characters logged per LLM response.
const cropLength = 80

var typeCodes = map[string]string{
	extypes.MultipleChoice: "mc",
	extypes.TrueFalse:      "tf",
	extypes.ShortFreetext:  "short",
}

type GenerateQuestionsPipeline struct {
	Pages         []extypes.Page
	QuestionTypes []string
	QuestionCount int
	QuizLanguage  string

	// generate sends a prompt to the LLM; tests replace it.
	generate func(ctx context.Context, prompt string, temperature float64) (string, error)

	// progress reports the current step and how many of the planned questions are finished.
	progress func(step string, done int, total int)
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

func WithProgress(progress func(step string, done int, total int)) GQPOption {
	return func(p *GenerateQuestionsPipeline) {
		p.progress = progress
	}
}

// constructor
func NewGenerateQuestionsPipeline(pages []extypes.Page, opts ...GQPOption) *GenerateQuestionsPipeline {
	p := &GenerateQuestionsPipeline{
		Pages:         pages,
		QuestionTypes: []string{extypes.MultipleChoice, extypes.TrueFalse, extypes.ShortFreetext},
		QuestionCount: 5,
		QuizLanguage:  "English",
		generate:      defaultGenerate,
		progress:      func(string, int, int) {},
	}

	for _, opt := range opts {
		opt(p)
	}

	return p
}

// Quiz is the pipeline result.
type Quiz struct {
	Title     string
	Questions []extypes.GeneratedQuestion
	Stats     Stats
}

// quizItem is the structured question the LLM returns. ID, SourcePages and Section are set in code.
type quizItem struct {
	ID           string   `json:"id"`
	Type         string   `json:"type"`
	Stem         string   `json:"stem"`
	Options      []string `json:"options"`
	CorrectIndex int      `json:"correct_index"`
	AnswerText   string   `json:"answer_text"`
	SourcePages  []int    `json:"source_pages"`
	Evidence     string   `json:"evidence"`
	Section      string   `json:"section"`
}

// verdict is the verifier's judgement of one question against its source page.
type verdict struct {
	// Options judges each multiple-choice option in order: "correct", "contradicted" (the page
	// shows it is wrong) or "not_on_page" (the page cannot rule it out).
	Options []string `json:"options"`
	// Statement judges a true/false statement: "supported", "contradicted" or "not_on_page".
	Statement            string `json:"statement"`
	AnswerSupported      bool   `json:"answer_supported"`
	UsesOutsideKnowledge bool   `json:"uses_outside_knowledge"`
	Ambiguous            bool   `json:"ambiguous"`
	Reason               string `json:"reason"`
}

// problems lists why the question fails review; none means it passes. Every part of the question
// must be decidable from the page: the marked answer confirmed by it, every other option and
// every false statement contradicted by it.
func (v verdict) problems(item quizItem) []string {
	var problems []string
	if !v.AnswerSupported {
		problems = append(problems, "the page does not support the marked answer")
	}
	if v.UsesOutsideKnowledge {
		problems = append(problems, "it relies on facts that are not on the page")
	}
	if v.Ambiguous {
		problems = append(problems, "it is ambiguous")
	}

	switch item.Type {
	case "mc":
		if len(v.Options) != len(item.Options) {
			return append(problems, "the review did not judge every option")
		}
		for i, judgement := range v.Options {
			judgement = strings.ToLower(strings.TrimSpace(judgement))
			switch {
			case i == item.CorrectIndex && judgement != "correct":
				problems = append(problems, fmt.Sprintf("the page does not confirm the marked answer %q", item.Options[i]))
			case i != item.CorrectIndex && judgement == "correct":
				problems = append(problems, fmt.Sprintf("option %q is also correct according to the page", item.Options[i]))
			case i != item.CorrectIndex && judgement != "contradicted":
				problems = append(problems, fmt.Sprintf("the page does not rule out option %q; build wrong options only from what the page states", item.Options[i]))
			}
		}
	case "tf":
		isTrue, _ := parseTruth(item.AnswerText)
		switch statement := strings.ToLower(strings.TrimSpace(v.Statement)); {
		case isTrue && statement != "supported":
			problems = append(problems, "the page does not state the statement")
		case !isTrue && statement == "supported":
			problems = append(problems, "the statement is still true according to the page; a false statement must contradict the page")
		case !isTrue && statement != "contradicted":
			problems = append(problems, "the page does not mention this, so students cannot decide it; a false statement must contradict the page")
		}
	}
	return problems
}

// Execute plans which page each question is about, generates every question from that page
// alone, verifies it against the page, and regenerates or drops questions that fail.
// When ctx ends, it stops and returns the questions finished so far.
func (p *GenerateQuestionsPipeline) Execute(ctx context.Context) Quiz {
	o := buildOutline(p.Pages)
	rng := rand.New(rand.NewPCG(deckSeed(p.Pages), uint64(p.QuestionCount)))
	slots := allocate(o, p.QuestionCount, p.QuestionTypes, rng)

	quiz := Quiz{Title: o.Title, Stats: Stats{
		Requested:   p.QuestionCount,
		Planned:     len(slots),
		Sections:    len(o.Sections),
		PageCounts:  map[int]int{},
		SectionHits: map[string]int{},
	}}
	log.Printf("Quiz %q: %d sections %q, %d questions planned", o.Title, len(o.Sections), o.sectionNames(), len(slots))

	used := map[int]bool{}
	for _, s := range slots {
		used[s.Page.Number] = true
	}

	var accepted []quizItem
	for i, s := range slots {
		if ctx.Err() != nil {
			log.Printf("Stopped after %d of %d questions: %v", i, len(slots), ctx.Err())
			break
		}
		step := func(name string) { p.progress(name, i, len(slots)) }
		item, ok := p.fillSlot(ctx, o, s, accepted, rng, &quiz.Stats, step)
		// Some pages cannot carry a given question type without outside facts (for example a
		// slide that is one long list), so the question moves to another page instead.
		if page, found := replacementPage(o, s, used); !ok && found {
			log.Printf("Question %d (page %d, %s) failed %d attempts, moving it to page %d", i+1, s.Page.Number, s.Type, maxRetries+1, page.Number)
			used[page.Number] = true
			s.Page = page
			quiz.Stats.Moved++
			item, ok = p.fillSlot(ctx, o, s, accepted, rng, &quiz.Stats, step)
		}
		if !ok {
			quiz.Stats.Dropped++
			log.Printf("Dropped question %d (page %d, %s) after %d attempts", i+1, s.Page.Number, s.Type, maxRetries+1)
			continue
		}
		item.ID = fmt.Sprintf("q%d", len(accepted)+1)
		accepted = append(accepted, item)
		quiz.Stats.record(item)
		quiz.Questions = append(quiz.Questions, item.toGenerated())
	}
	p.progress("Checking answers", len(slots), len(slots))

	log.Print(quiz.Stats)
	for _, problem := range quiz.Stats.Problems() {
		log.Printf("Quality problem: %s", problem)
	}
	return quiz
}

func (p *GenerateQuestionsPipeline) fillSlot(ctx context.Context, o outline, s slot, accepted []quizItem, rng *rand.Rand, stats *Stats, step func(name string)) (quizItem, bool) {
	var samePage []string
	for _, item := range accepted {
		if item.SourcePages[0] == s.Page.Number {
			samePage = append(samePage, item.Stem)
		}
	}

	feedback := ""
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if ctx.Err() != nil {
			return quizItem{}, false
		}
		if attempt > 0 {
			stats.Regenerated++
			log.Printf("Regenerating page %d %s question: %s", s.Page.Number, s.Type, feedback)
		}

		step("Generating questions")
		item, err := p.draft(ctx, o, s, samePage, feedback, rng)
		if err != nil {
			feedback = err.Error()
			continue
		}
		if duplicate := duplicateOf(item, accepted); duplicate != "" {
			feedback = fmt.Sprintf("it repeats the existing question %q", duplicate)
			continue
		}

		// The draft already contains the answer; this LLM call checks it against the page.
		step("Checking answers")
		v, err := p.verify(ctx, o, s, item)
		if err != nil {
			feedback = "the verification failed: " + err.Error()
			continue
		}
		if problems := v.problems(item); len(problems) > 0 {
			stats.Rejected++
			feedback = fmt.Sprintf("a reviewer found: %s (%s)", strings.Join(problems, "; "), v.Reason)
			continue
		}
		return item, true
	}
	return quizItem{}, false
}

func (p *GenerateQuestionsPipeline) draft(ctx context.Context, o outline, s slot, samePage []string, feedback string, rng *rand.Rand) (quizItem, error) {
	response, err := p.ask(ctx, fmt.Sprintf("draft %s question from page %d", s.Type, s.Page.Number), draftPrompt(o, s, p.QuizLanguage, samePage, feedback), 0.5)
	if err != nil {
		return quizItem{}, err
	}
	item, err := parseItem(response, s)
	if err != nil {
		return quizItem{}, err
	}
	if item.Type == "mc" {
		item.Options = placeCorrect(item.Options, item.CorrectIndex, s.Target, rng)
		item.CorrectIndex = s.Target
	}
	return item, nil
}

func (p *GenerateQuestionsPipeline) verify(ctx context.Context, o outline, s slot, item quizItem) (verdict, error) {
	response, err := p.ask(ctx, fmt.Sprintf("verify question from page %d", s.Page.Number), verifyPrompt(o, s, item), 0)
	if err != nil {
		return verdict{}, err
	}
	var v verdict
	if err := decodeJSONObject(response, &v); err != nil {
		return verdict{}, err
	}
	return v, nil
}

// ask logs the request and a cropped response so the traffic with the LLM stays visible.
func (p *GenerateQuestionsPipeline) ask(ctx context.Context, description string, prompt string, temperature float64) (string, error) {
	log.Printf("LLM request: %s", description)
	start := time.Now()
	response, err := p.generate(ctx, prompt, temperature)
	elapsed := time.Since(start).Round(time.Millisecond)
	if err != nil {
		log.Printf("LLM failed after %s: %v", elapsed, err)
		return "", err
	}
	log.Printf("LLM response after %s: %s", elapsed, crop(response))
	return response, nil
}

func defaultGenerate(ctx context.Context, prompt string, temperature float64) (string, error) {
	llm := core.GetDefaultLLM()
	if llm == nil {
		return "", errors.New("no LLM configured")
	}
	response, err := llm.Generate(ctx, prompt, core.WithTemperature(temperature))
	if err != nil {
		return "", err
	}
	return response.Content, nil
}

// optionLabelPattern matches labels such as "A)", "(b)" or "C." that the model may add despite instructions.
var optionLabelPattern = regexp.MustCompile(`^\s*\(?[A-Da-d][).:]\s+`)

// parseItem decodes and validates the model's JSON question for the given slot.
func parseItem(response string, s slot) (quizItem, error) {
	var item quizItem
	if err := decodeJSONObject(response, &item); err != nil {
		return quizItem{}, err
	}
	item.Type = strings.ToLower(strings.TrimSpace(item.Type))
	item.Stem = strings.TrimSpace(item.Stem)
	item.AnswerText = strings.TrimSpace(item.AnswerText)
	item.SourcePages = []int{s.Page.Number}
	item.Section = s.Section
	for i, option := range item.Options {
		item.Options[i] = strings.TrimSpace(optionLabelPattern.ReplaceAllString(option, ""))
	}

	want := typeCodes[s.Type]
	switch {
	case item.Stem == "":
		return quizItem{}, errors.New("stem is empty")
	case item.Type != want:
		return quizItem{}, fmt.Errorf("type is %q, want %q", item.Type, want)
	}
	// Evidence is not required: the verifier checks the answer against the page itself, and
	// rejecting otherwise valid questions over a missing paraphrase only drops them.

	switch item.Type {
	case "mc":
		if len(item.Options) != mcOptionCount {
			return quizItem{}, fmt.Errorf("multiple choice needs exactly %d options, got %d", mcOptionCount, len(item.Options))
		}
		seen := map[string]bool{}
		for _, option := range item.Options {
			key := strings.ToLower(option)
			if option == "" || seen[key] {
				return quizItem{}, errors.New("options must be non-empty and distinct")
			}
			seen[key] = true
		}
		if item.CorrectIndex < 0 || item.CorrectIndex >= mcOptionCount {
			return quizItem{}, fmt.Errorf("correct_index %d is out of range", item.CorrectIndex)
		}
		item.AnswerText = item.Options[item.CorrectIndex]
	case "tf":
		isTrue, ok := parseTruth(item.AnswerText)
		if !ok {
			return quizItem{}, fmt.Errorf("answer_text %q must be True or False", item.AnswerText)
		}
		if isTrue != (s.Target == 0) {
			return quizItem{}, fmt.Errorf("the statement must be %s", truthWord(s.Target == 0))
		}
		item.Options = nil
	case "short":
		if item.AnswerText == "" {
			return quizItem{}, errors.New("answer_text is empty")
		}
		item.Options = nil
	}
	return item, nil
}

// decodeJSONObject decodes the first-to-last brace span, which skips code fences and chatter.
func decodeJSONObject(response string, v any) error {
	if end := strings.LastIndex(response, "</think>"); end >= 0 {
		response = response[end+len("</think>"):]
	}
	start, end := strings.Index(response, "{"), strings.LastIndex(response, "}")
	if start < 0 || end < start {
		return errors.New("the response contains no JSON object")
	}
	// Models sometimes put raw line breaks inside strings, which JSON forbids; outside strings
	// they are plain whitespace, so replacing them is always safe.
	object := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(response[start : end+1])
	if err := json.Unmarshal([]byte(object), v); err != nil {
		return fmt.Errorf("the response is not valid JSON: %v", err)
	}
	return nil
}

func parseTruth(text string) (bool, bool) {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(text), ".\"")) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

func truthWord(isTrue bool) string {
	if isTrue {
		return "True"
	}
	return "False"
}

func duplicateOf(item quizItem, accepted []quizItem) string {
	for _, other := range accepted {
		if similarity(item.Stem, other.Stem) >= duplicateSimilarity {
			return other.Stem
		}
	}
	return ""
}

func (item quizItem) toGenerated() extypes.GeneratedQuestion {
	question := extypes.GeneratedQuestion{Answer: item.AnswerText, SourcePages: item.SourcePages}
	for name, code := range typeCodes {
		if code == item.Type {
			question.QuestionType = name
		}
	}

	switch item.Type {
	case "mc":
		lines := []string{item.Stem}
		for i, option := range item.Options {
			lines = append(lines, fmt.Sprintf("%c) %s", 'A'+i, option))
		}
		question.Question = strings.Join(lines, "\n")
		question.Answer = fmt.Sprintf("(%c) %s", 'A'+item.CorrectIndex, item.AnswerText)
	case "tf":
		question.Question = "True/False: " + item.Stem
	default:
		question.Question = item.Stem
	}
	return question
}

func draftPrompt(o outline, s slot, language string, samePage []string, feedback string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You write one exam question for students. The course material is %q with the sections: %s.\n", o.Title, strings.Join(o.sectionNames(), "; "))
	fmt.Fprintf(&b, "The question must be about page %d, which belongs to the section %q.\n\n", s.Page.Number, s.Section)
	fmt.Fprintf(&b, "Content of page %d:\n\"\"\"\n%s\n\"\"\"\n\n", s.Page.Number, s.Page.Text)
	b.WriteString("Rules:\n")
	b.WriteString("- Ask only about something the page states, so that a student can answer it from the page alone. Do not add mechanisms, numbers, names or terms that are not in it.\n")
	b.WriteString("- Write a standalone exam question about the subject. Never mention \"the page\", \"the slide\" or page numbers; name the topic (for example the section) instead.\n")
	fmt.Fprintf(&b, "- Write the question, options and answer in %s.\n", language)

	var shape string
	switch typeCodes[s.Type] {
	case "mc":
		b.WriteString("- Write a multiple-choice question with exactly 4 options, exactly one of them correct.\n")
		b.WriteString("- A student must be able to rule out every wrong option using the page. Build each wrong option from the page: another item or value from the page that does not answer the question, or a changed value for something the page gives a value for.\n")
		b.WriteString("- Never invent doses, numbers, effects or other details for anything the page gives no such detail for. Never use a statement that is true but merely does not answer the question.\n")
		b.WriteString("- Keep all options the same kind of thing as the correct answer (for example all doses, all drugs or all clinical signs); no negations of true statements and no mixed-up fragments.\n")
		b.WriteString("- Do not label the options with letters; they are shuffled later.\n")
		shape = `{"type": "mc", "stem": "<question>", "options": ["<option>", "<option>", "<option>", "<option>"], "correct_index": <0-3>, "evidence": "<short paraphrase of the page content that supports the answer>"}`
	case "tf":
		isTrue := s.Target == 0
		fmt.Fprintf(&b, "- Write a single statement for a true/false question. The statement must be %s according to the page content.\n", strings.ToUpper(truthWord(isTrue)))
		if isTrue {
			b.WriteString("- The page must state it; do not add details that are not on the page.\n")
		} else {
			b.WriteString("- The statement and the page must not be able to both be true. Make it false by swapping in another item from the page, reversing a relationship the page states (increases/decreases, required/not required, dog/cat), or attributing a value from the page to the wrong thing.\n")
			b.WriteString("- Never make it false by changing a limit such as \"within\", \"at least\", \"up to\", \"less than\" or \"more than\": a looser limit stays true (\"within 24 hours\" is true when the page says \"within 4 hours\"). Do not use details the page does not mention.\n")
		}
		b.WriteString("- Do not start the statement with \"True or false\".\n")
		shape = fmt.Sprintf(`{"type": "tf", "stem": "<statement>", "answer_text": %q, "evidence": "<short paraphrase of the page content that decides it>"}`, truthWord(isTrue))
	default:
		b.WriteString("- Write a short-answer question that can be answered in one to three sentences.\n")
		b.WriteString("- The model answer must also use only the page content.\n")
		shape = `{"type": "short", "stem": "<question>", "answer_text": "<model answer>", "evidence": "<short paraphrase of the page content that supports the answer>"}`
	}

	if len(samePage) > 0 {
		b.WriteString("- Ask about something different from these existing questions on this page:\n")
		for _, stem := range samePage {
			fmt.Fprintf(&b, "  - %s\n", stem)
		}
	}
	if feedback != "" {
		fmt.Fprintf(&b, "\nYour previous attempt was rejected because %s. Fix this.\n", feedback)
	}
	fmt.Fprintf(&b, "\nRespond with only a JSON object in this shape:\n%s\n", shape)
	return b.String()
}

func verifyPrompt(o outline, s slot, item quizItem) string {
	var b strings.Builder
	b.WriteString("You review one exam question against the page it was written from. Judge only by the page content and its place in the course; anything else counts as outside knowledge.\n")
	fmt.Fprintf(&b, "The page belongs to the section %q of the course material %q, so naming that topic is not outside knowledge.\n\n", s.Section, o.Title)
	fmt.Fprintf(&b, "Content of page %d:\n\"\"\"\n%s\n\"\"\"\n\n", s.Page.Number, s.Page.Text)

	switch item.Type {
	case "mc":
		fmt.Fprintf(&b, "Multiple-choice question: %s\n", item.Stem)
		for i, option := range item.Options {
			fmt.Fprintf(&b, "%c) %s\n", 'A'+i, option)
		}
		fmt.Fprintf(&b, "Marked correct answer: %c\n", 'A'+item.CorrectIndex)
	case "tf":
		fmt.Fprintf(&b, "True/false statement: %s\nMarked answer: %s\n", item.Stem, item.AnswerText)
	default:
		fmt.Fprintf(&b, "Short-answer question: %s\nModel answer: %s\n", item.Stem, item.AnswerText)
	}

	b.WriteString("\nRespond with only a JSON object in this shape:\n")
	switch item.Type {
	case "mc":
		b.WriteString(`{"options": ["<judgement of A>", "<judgement of B>", "<judgement of C>", "<judgement of D>"], "answer_supported": <bool>, "uses_outside_knowledge": <bool>, "ambiguous": <bool>, "reason": "<one sentence>"}
- options: judge every option in order, ignoring which one is marked.
  "correct": the page shows that this option answers the question.
  "contradicted": the page shows that this option is wrong, for example it gives a different value for the same thing, or lists other items.
  "not_on_page": the page says nothing that decides it. An option that gives a dose, number or detail for something the page gives no such detail for is "not_on_page", even if it sounds wrong.
`)
	case "tf":
		b.WriteString(`{"statement": "<judgement>", "answer_supported": <bool>, "uses_outside_knowledge": <bool>, "ambiguous": <bool>, "reason": "<one sentence>"}
- statement: first ask whether the statement and the page could both be true at the same time.
  "contradicted": they cannot both be true.
  "supported": the page states it or it follows from the page, including looser limits: "within 24 hours" follows from "within 4 hours", because anything within 4 hours is also within 24 hours.
  "not_on_page": they could both be true, but the page does not decide the statement.
`)
	default:
		b.WriteString(`{"answer_supported": <bool>, "uses_outside_knowledge": <bool>, "ambiguous": <bool>, "reason": "<one sentence>"}
`)
	}
	b.WriteString(`- answer_supported: the page content shows that the marked answer is correct.
- uses_outside_knowledge: the question or its answer needs facts that are not on the page.
- ambiguous: the question is unclear, more than one option could be defended, or it refers to "the page" or a page number instead of the subject.
`)
	return b.String()
}

// deckSeed makes the option shuffling reproducible for the same deck.
func deckSeed(pages []extypes.Page) uint64 {
	hash := fnv.New64a()
	for _, page := range pages {
		hash.Write([]byte(page.Text))
	}
	return hash.Sum64()
}

// crop renders a value as a single log-friendly line of at most cropLength characters.
func crop(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= cropLength {
		return string(runes)
	}
	return string(runes[:cropLength]) + "..."
}
