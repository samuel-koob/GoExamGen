package expipelines

import (
	"context"
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sam-k0/goexamgen/src/extypes"
)

const filler = "The page explains several facts about the topic in enough detail to ask about them."

// deckLike mirrors the endocrine test deck: a title-only DKA slide, 22 content pages (two of
// them without usable text), a title-only Hypoglycemia slide and 17 content pages.
func deckLike() []extypes.Page {
	pages := []extypes.Page{{Number: 1, Text: "# Diabetic Ketoacidosis (DKA)"}}
	for n := 2; n <= 23; n++ {
		pages = append(pages, extypes.Page{Number: n, Text: fmt.Sprintf("Slide %d title\n%s\n%d", n, filler, n)})
	}
	pages = append(pages, extypes.Page{Number: 24, Text: "Hypoglycemia"})
	for n := 25; n <= 41; n++ {
		pages = append(pages, extypes.Page{Number: n, Text: fmt.Sprintf("Slide %d title\n%s", n, filler)})
	}
	// Pages whose transcription failed keep only their text layer: a page number, or bullet glyphs and a symbol.
	pages[9].Text = "10"
	pages[10].Text = "    β 11"
	return pages
}

func TestBuildOutlineSplitsAtTitleSlides(t *testing.T) {
	o := buildOutline(deckLike())

	if o.Title != "Diabetic Ketoacidosis (DKA) & Hypoglycemia" {
		t.Errorf("Title = %q", o.Title)
	}
	if got := o.sectionNames(); !slices.Equal(got, []string{"Diabetic Ketoacidosis (DKA)", "Hypoglycemia"}) {
		t.Fatalf("sections = %q", got)
	}
	if n := len(o.Sections[0].Pages); n != 20 {
		t.Errorf("DKA section has %d testable pages, want 20 (pages 10 and 11 have no content)", n)
	}
	if first := o.Sections[1].Pages[0].Number; first != 25 {
		t.Errorf("Hypoglycemia section starts at page %d, want 25", first)
	}
}

func TestBuildOutlineUsesTitleSlideWithoutSections(t *testing.T) {
	o := buildOutline([]extypes.Page{
		{Number: 1, Text: "Endocrine Emergencies\nDr. Example, 2024"},
		{Number: 2, Text: "Insulin\n" + filler},
	})
	if o.Title != "Endocrine Emergencies" {
		t.Errorf("Title = %q, want the title slide's first line", o.Title)
	}
	if len(o.Sections) != 1 || len(o.Sections[0].Pages) != 1 || o.Sections[0].Pages[0].Number != 2 {
		t.Errorf("sections = %+v, want one section with page 2", o.Sections)
	}
}

func TestAllocateCoversSectionsAndBalancesAnswers(t *testing.T) {
	o := buildOutline(deckLike())
	types := []string{extypes.MultipleChoice, extypes.TrueFalse, extypes.ShortFreetext}
	slots := allocate(o, 12, types, rand.New(rand.NewPCG(1, 2)))

	if len(slots) != 12 {
		t.Fatalf("got %d slots, want 12", len(slots))
	}
	perPage, perSection, perType := map[int]int{}, map[string]int{}, map[string]int{}
	var mcTargets [mcOptionCount]int
	var tfTargets [2]int
	for _, s := range slots {
		perPage[s.Page.Number]++
		perSection[s.Section]++
		perType[s.Type]++
		switch s.Type {
		case extypes.MultipleChoice:
			mcTargets[s.Target]++
		case extypes.TrueFalse:
			tfTargets[s.Target]++
		}
	}
	for page, n := range perPage {
		if n > maxQuestionsPerPage {
			t.Errorf("page %d has %d questions", page, n)
		}
	}
	if len(perSection) != 2 || perSection["Hypoglycemia"] < 4 {
		t.Errorf("questions per section = %v, want both sections proportionally", perSection)
	}
	if perType[extypes.MultipleChoice] != 4 || perType[extypes.TrueFalse] != 4 || perType[extypes.ShortFreetext] != 4 {
		t.Errorf("questions per type = %v, want 4 each", perType)
	}
	if mcTargets != [mcOptionCount]int{1, 1, 1, 1} || tfTargets != [2]int{2, 2} {
		t.Errorf("targets mc=%v tf=%v, want balanced", mcTargets, tfTargets)
	}
}

func TestAllocateCapsQuestionsPerPage(t *testing.T) {
	o := outline{Sections: []section{{Name: "Only", Pages: []extypes.Page{{Number: 3}, {Number: 4}}}}}
	slots := allocate(o, 10, []string{extypes.ShortFreetext}, rand.New(rand.NewPCG(1, 2)))
	if len(slots) != 4 {
		t.Fatalf("got %d slots, want 4 (2 pages x 2)", len(slots))
	}
}

func TestAllocateGivesEverySectionOneQuestion(t *testing.T) {
	o := outline{Sections: []section{
		{Name: "Big", Pages: make([]extypes.Page, 30)},
		{Name: "Small", Pages: make([]extypes.Page, 1)},
	}}
	quotas := sectionQuotas(o.Sections, 3)
	if quotas[1] != 1 {
		t.Errorf("quotas = %v, want the small section to get one question", quotas)
	}
}

func TestPlaceCorrectPreservesCorrectAnswer(t *testing.T) {
	options := []string{"right", "wrong 1", "wrong 2", "wrong 3"}
	rng := rand.New(rand.NewPCG(3, 4))
	for correct := range options {
		for target := range options {
			placed := placeCorrect(options, correct, target, rng)
			if placed[target] != options[correct] {
				t.Errorf("placeCorrect(correct=%d, target=%d) = %q", correct, target, placed)
			}
			if !sameElements(placed, options) {
				t.Errorf("placeCorrect changed the option set: %q", placed)
			}
		}
	}
}

func sameElements(a []string, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func TestParseItemValidatesSchema(t *testing.T) {
	mc := slot{Page: extypes.Page{Number: 5}, Section: "DKA", Type: extypes.MultipleChoice}
	tfFalse := slot{Page: extypes.Page{Number: 5}, Type: extypes.TrueFalse, Target: 1}
	short := slot{Page: extypes.Page{Number: 5}, Type: extypes.ShortFreetext}

	tests := []struct {
		name     string
		slot     slot
		response string
		wantErr  string
	}{
		{"not JSON", mc, "Here is your question!", "no JSON object"},
		{"broken JSON", mc, `{"type": "mc", "stem": }`, "not valid JSON"},
		{"three options", mc, `{"type":"mc","stem":"Q?","options":["a","b","c"],"correct_index":0,"evidence":"e"}`, "exactly 4"},
		{"duplicate options", mc, `{"type":"mc","stem":"Q?","options":["a","b","c","A"],"correct_index":0,"evidence":"e"}`, "distinct"},
		{"index out of range", mc, `{"type":"mc","stem":"Q?","options":["a","b","c","d"],"correct_index":4,"evidence":"e"}`, "out of range"},
		{"index as string", mc, `{"type":"mc","stem":"Q?","options":["a","b","c","d"],"correct_index":"B","evidence":"e"}`, "not valid JSON"},
		{"missing stem", mc, `{"type":"mc","options":["a","b","c","d"],"correct_index":0,"evidence":"e"}`, "stem is empty"},
		{"wrong type", short, `{"type":"mc","stem":"Q?","answer_text":"A","evidence":"e"}`, "want \"short\""},
		{"tf not boolean", tfFalse, `{"type":"tf","stem":"S.","answer_text":"Maybe","evidence":"e"}`, "True or False"},
		{"tf wrong target", tfFalse, `{"type":"tf","stem":"S.","answer_text":"True","evidence":"e"}`, "must be False"},
		{"short without answer", short, `{"type":"short","stem":"Q?","evidence":"e"}`, "answer_text is empty"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := parseItem(test.response, test.slot)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Errorf("parseItem() error = %v, want it to mention %q", err, test.wantErr)
			}
		})
	}

	item, err := parseItem("```json\n"+`{"type":"MC","stem":"Q?","options":["A) a","(B) b","c","d"],"correct_index":1,"evidence":"e"}`+"\n```", mc)
	if err != nil {
		t.Fatalf("valid item rejected: %v", err)
	}
	if !slices.Equal(item.Options, []string{"a", "b", "c", "d"}) || item.AnswerText != "b" || !slices.Equal(item.SourcePages, []int{5}) || item.Section != "DKA" {
		t.Errorf("parsed item = %+v", item)
	}

	// Seen from Qwen: a raw line break inside a string and no evidence field.
	item, err = parseItem("{\"type\":\"short\",\"stem\":\"Which fluids\nare used?\",\"answer_text\":\"Saline.\"}", short)
	if err != nil || item.Stem != "Which fluids are used?" {
		t.Errorf("parseItem() = %+v, %v; want the line break read as a space", item, err)
	}
}

func TestSimilarityFlagsNearDuplicates(t *testing.T) {
	if s := similarity("What is the mortality rate of DKA in dogs and cats?", "What is the mortality rate of dogs and cats with DKA?"); s < duplicateSimilarity {
		t.Errorf("near-duplicate similarity = %.2f", s)
	}
	if s := similarity("What is the mortality rate of DKA?", "Which fluid is given when blood glucose is below 100 mg/dl?"); s >= duplicateSimilarity {
		t.Errorf("different questions similarity = %.2f", s)
	}
}

func TestVerdictRequiresEveryPartDecidableFromPage(t *testing.T) {
	// Q10 of a real run: the slide gives no octreotide dose, so the page cannot rule that option out.
	mc := quizItem{Type: "mc", CorrectIndex: 1, Options: []string{
		"Octreotide at 5-15 mg/kg twice daily", "Prednisone at 0.5 - 2.0 mg/kg twice daily",
		"Diazoxide at 10-20 mg/kg once daily", "Streptozotocin at 50 mg/kg weekly",
	}}
	falseTF := quizItem{Type: "tf", AnswerText: "False"}

	tests := []struct {
		name    string
		item    quizItem
		verdict verdict
		want    string // substring of the first problem; empty means the question passes
	}{
		{"grounded options", mc, verdict{AnswerSupported: true, Options: []string{"contradicted", "correct", "contradicted", "contradicted"}}, ""},
		{"invented distractor", mc, verdict{AnswerSupported: true, Options: []string{"not_on_page", "correct", "contradicted", "contradicted"}}, "does not rule out option \"Octreotide"},
		{"second correct option", mc, verdict{AnswerSupported: true, Options: []string{"contradicted", "correct", "Correct", "contradicted"}}, "also correct"},
		{"marked answer unconfirmed", mc, verdict{AnswerSupported: true, Options: []string{"contradicted", "not_on_page", "contradicted", "contradicted"}}, "does not confirm"},
		{"options missing", mc, verdict{AnswerSupported: true}, "did not judge every option"},
		{"contradicted false statement", falseTF, verdict{AnswerSupported: true, Statement: "contradicted"}, ""},
		// Q3 of a real run: "within 12 hours" when the slide says "within 4 hr" is still true.
		{"false statement still true", falseTF, verdict{AnswerSupported: true, Statement: "supported"}, "still true"},
		{"false statement not on page", falseTF, verdict{AnswerSupported: true, Statement: "not_on_page"}, "does not mention"},
		{"true statement not stated", quizItem{Type: "tf", AnswerText: "True"}, verdict{AnswerSupported: true, Statement: "not_on_page"}, "does not state"},
		{"outside knowledge", quizItem{Type: "short"}, verdict{AnswerSupported: true, UsesOutsideKnowledge: true}, "not on the page"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			problems := test.verdict.problems(test.item)
			switch {
			case test.want == "" && len(problems) > 0:
				t.Errorf("problems = %q, want none", problems)
			case test.want != "" && (len(problems) == 0 || !strings.Contains(problems[0], test.want)):
				t.Errorf("problems = %q, want one mentioning %q", problems, test.want)
			}
		})
	}
}

// passingReview confirms the marked answer and contradicts everything else.
func passingReview(prompt string) string {
	switch {
	case markedMCPattern.MatchString(prompt):
		options := []string{`"contradicted"`, `"contradicted"`, `"contradicted"`, `"contradicted"`}
		options[markedMCPattern.FindStringSubmatch(prompt)[1][0]-'A'] = `"correct"`
		return `{"options": [` + strings.Join(options, ", ") + `], "answer_supported": true, "reason": "ok"}`
	case strings.Contains(prompt, "Marked answer: True"):
		return `{"statement": "supported", "answer_supported": true, "reason": "ok"}`
	case strings.Contains(prompt, "Marked answer: False"):
		return `{"statement": "contradicted", "answer_supported": true, "reason": "ok"}`
	default:
		return `{"answer_supported": true, "reason": "ok"}`
	}
}

// fakeLLM answers draft prompts with valid questions and review prompts with a pass, except
// for the first review, which it rejects.
type fakeLLM struct {
	rejected bool
	drafts   int
}

var (
	pagePattern     = regexp.MustCompile(`Content of page (\d+)`)
	markedMCPattern = regexp.MustCompile(`Marked correct answer: ([A-D])`)
)

func (f *fakeLLM) generate(_ context.Context, prompt string, _ float64) (string, error) {
	page := pagePattern.FindStringSubmatch(prompt)[1]
	if strings.HasPrefix(prompt, "You review") {
		if !f.rejected {
			f.rejected = true
			return `{"answer_supported": true, "ambiguous": true, "reason": "two answers could be defended"}`, nil
		}
		return passingReview(prompt), nil
	}

	f.drafts++
	stem := fmt.Sprintf("Question %d about page %s", f.drafts, page)
	switch {
	case strings.Contains(prompt, `"type": "mc"`):
		return fmt.Sprintf(`{"type":"mc","stem":"%s?","options":["correct","wrong one","wrong two","wrong three"],"correct_index":0,"evidence":"page %s"}`, stem, page), nil
	case strings.Contains(prompt, "must be TRUE"):
		return fmt.Sprintf(`{"type":"tf","stem":"%s is true.","answer_text":"True","evidence":"page %s"}`, stem, page), nil
	case strings.Contains(prompt, "must be FALSE"):
		return fmt.Sprintf(`{"type":"tf","stem":"%s is false.","answer_text":"False","evidence":"page %s"}`, stem, page), nil
	default:
		return fmt.Sprintf(`{"type":"short","stem":"%s?","answer_text":"An answer.","evidence":"page %s"}`, stem, page), nil
	}
}

func TestExecuteProducesGroundedBalancedQuiz(t *testing.T) {
	fake := &fakeLLM{}
	p := NewGenerateQuestionsPipeline(deckLike(), WithQuestionCount(10))
	p.generate = fake.generate

	quiz := p.Execute(context.Background())

	if quiz.Title != "Diabetic Ketoacidosis (DKA) & Hypoglycemia" {
		t.Errorf("Title = %q", quiz.Title)
	}
	if len(quiz.Questions) != 10 {
		t.Fatalf("got %d questions, want 10", len(quiz.Questions))
	}
	if problems := quiz.Stats.Problems(); len(problems) > 0 {
		t.Errorf("acceptance problems: %q", problems)
	}
	if quiz.Stats.Rejected != 1 || quiz.Stats.Regenerated != 1 {
		t.Errorf("stats = %+v, want one rejection and one regeneration", quiz.Stats)
	}
	for _, question := range quiz.Questions {
		if len(question.SourcePages) != 1 {
			t.Errorf("question %q has source pages %v", question.Question, question.SourcePages)
		}
		if question.QuestionType == extypes.MultipleChoice && !strings.HasSuffix(question.Answer, ") correct") {
			t.Errorf("multiple-choice answer %q does not name the correct option", question.Answer)
		}
	}
}

func TestExecuteDropsQuestionsThatKeepFailing(t *testing.T) {
	p := NewGenerateQuestionsPipeline(deckLike(), WithQuestionCount(2), WithQuestionTypes([]string{extypes.ShortFreetext}))
	p.generate = func(context.Context, string, float64) (string, error) { return "no JSON here", nil }

	quiz := p.Execute(context.Background())

	// Each question gets its own page and one replacement page, with maxRetries retries on each.
	if len(quiz.Questions) != 0 || quiz.Stats.Dropped != 2 || quiz.Stats.Moved != 2 || quiz.Stats.Regenerated != 2*2*maxRetries {
		t.Errorf("questions=%d stats=%+v, want both moved once and then dropped", len(quiz.Questions), quiz.Stats)
	}
}

func TestExecuteStopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	p := NewGenerateQuestionsPipeline(deckLike(), WithQuestionCount(5))
	p.generate = func(context.Context, string, float64) (string, error) {
		calls++
		cancel() // the deadline passes during the first request
		return "", context.Canceled
	}

	quiz := p.Execute(ctx)

	if calls != 1 || len(quiz.Questions) != 0 {
		t.Errorf("calls=%d questions=%d, want 1 call and no questions", calls, len(quiz.Questions))
	}
}

func TestExecuteMovesQuestionThePageCannotCarry(t *testing.T) {
	p := NewGenerateQuestionsPipeline(deckLike(), WithQuestionCount(1), WithQuestionTypes([]string{extypes.ShortFreetext}))
	var failedPage string
	p.generate = func(_ context.Context, prompt string, _ float64) (string, error) {
		page := pagePattern.FindStringSubmatch(prompt)[1]
		if failedPage == "" {
			failedPage = page
		}
		if page == failedPage {
			return "no JSON here", nil // this page never yields a valid question
		}
		if strings.HasPrefix(prompt, "You review") {
			return passingReview(prompt), nil
		}
		return `{"type":"short","stem":"Which fluids are used?","answer_text":"Saline."}`, nil
	}

	quiz := p.Execute(context.Background())

	if len(quiz.Questions) != 1 || quiz.Stats.Moved != 1 || quiz.Stats.Dropped != 0 {
		t.Fatalf("questions=%d stats=%+v, want one question after one move", len(quiz.Questions), quiz.Stats)
	}
	if got := fmt.Sprint(quiz.Questions[0].SourcePages[0]); got == failedPage {
		t.Errorf("question still cites page %s, which failed", got)
	}
}

func TestReplacementPagePicksNearestUnusedPageInSection(t *testing.T) {
	o := buildOutline(deckLike())
	s := slot{Page: extypes.Page{Number: 3}, Section: o.Sections[0].Name}
	page, ok := replacementPage(o, s, map[int]bool{3: true, 4: true, 2: true})
	if !ok || page.Number != 5 {
		t.Errorf("replacementPage() = %d, %t; want page 5", page.Number, ok)
	}

	all := map[int]bool{}
	for _, p := range o.Sections[0].Pages {
		all[p.Number] = true
	}
	if _, ok := replacementPage(o, s, all); ok {
		t.Error("replacementPage() found a page although every page in the section is used")
	}
}

func TestExecuteReportsProgress(t *testing.T) {
	type report struct {
		step        string
		done, total int
	}
	var reports []report
	p := NewGenerateQuestionsPipeline(deckLike(), WithQuestionCount(3), WithProgress(func(step string, done, total int) {
		reports = append(reports, report{step, done, total})
	}))
	p.generate = (&fakeLLM{}).generate

	p.Execute(context.Background())

	// fakeLLM rejects the first check, so question 1 is drafted and checked twice.
	want := []report{
		{"Generating questions", 0, 3}, {"Checking answers", 0, 3},
		{"Generating questions", 0, 3}, {"Checking answers", 0, 3},
		{"Generating questions", 1, 3}, {"Checking answers", 1, 3},
		{"Generating questions", 2, 3}, {"Checking answers", 2, 3},
		{"Checking answers", 3, 3},
	}
	if !slices.Equal(reports, want) {
		t.Errorf("reports = %v\nwant      %v", reports, want)
	}
}
