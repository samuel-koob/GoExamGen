package expipelines

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/sam-k0/goexamgen/src/extypes"
)

const (
	maxQuestionsPerPage = 2
	mcOptionCount       = 4
	// duplicateSimilarity is the word-overlap (Jaccard) ratio above which two stems count as the same question.
	duplicateSimilarity = 0.7
	// maxTitleWords separates title-only slides ("Hypoglycemia") from content slides.
	maxTitleWords = 8
)

type section struct {
	Name  string
	Pages []extypes.Page // pages with testable content
}

// outline is the topic map of a deck: its title and its sections with their testable pages.
type outline struct {
	Title    string
	Sections []section
}

func (o outline) sectionNames() []string {
	names := make([]string, len(o.Sections))
	for i, s := range o.Sections {
		names[i] = s.Name
	}
	return names
}

// buildOutline splits the deck at title-only slides such as "Hypoglycemia" and keeps the pages
// with enough content to ask about. The title comes from those headers or the first page, never
// from the model.
func buildOutline(pages []extypes.Page) outline {
	var o outline
	var headers []string
	firstIsHeader := false
	for _, page := range pages {
		lines := contentLines(page.Text)
		if len(lines) == 0 {
			continue
		}
		isHeader := len(lines) == 1 && len(strings.Fields(lines[0])) <= maxTitleWords
		if o.Title == "" {
			// A deck title slide (title plus subtitle or author) names the deck; a leading section
			// header means the deck is named by all its section headers.
			o.Title, firstIsHeader = lines[0], isHeader
		}
		if isHeader {
			headers = append(headers, lines[0])
			o.Sections = append(o.Sections, section{Name: lines[0]})
			continue
		}
		if page.Letters() < extypes.MinPageLetters {
			continue
		}
		if len(o.Sections) == 0 {
			o.Sections = append(o.Sections, section{Name: lines[0]})
		}
		last := &o.Sections[len(o.Sections)-1]
		last.Pages = append(last.Pages, page)
	}

	o.Sections = slices.DeleteFunc(o.Sections, func(s section) bool { return len(s.Pages) == 0 })
	if firstIsHeader {
		o.Title = strings.Join(headers, " & ")
	}
	return o
}

// contentLines drops page numbers, bullet glyphs, stray symbols such as a lone "β" from an
// unreadable text layer, and Markdown markers the transcription may add.
func contentLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "#*_|-"))
		if (extypes.Page{Text: line}).Letters() >= 2 {
			lines = append(lines, line)
		}
	}
	return lines
}

// slot is one planned question: which page it is about, its type, and its target answer.
type slot struct {
	Page    extypes.Page
	Section string
	Type    string
	// Target is the index of the correct option for multiple choice; for true/false 0 means true and 1 false.
	Target int
}

// allocate spreads count questions over the sections in proportion to their testable pages,
// with at least one per section and at most maxQuestionsPerPage per page. Question types, correct
// option positions and true/false answers are balanced up front, so no position or value dominates.
func allocate(o outline, count int, types []string, rng *rand.Rand) []slot {
	quotas := sectionQuotas(o.Sections, count)
	var slots []slot
	for i, s := range o.Sections {
		for _, page := range spreadPages(s.Pages, quotas[i]) {
			slots = append(slots, slot{Page: page, Section: s.Name})
		}
	}

	kinds := make([]string, len(slots))
	for i := range kinds {
		kinds[i] = types[i%len(types)]
	}
	rng.Shuffle(len(kinds), func(i, j int) { kinds[i], kinds[j] = kinds[j], kinds[i] })

	targets := map[string][]int{}
	for _, kind := range kinds {
		values := 1
		switch kind {
		case extypes.MultipleChoice:
			values = mcOptionCount
		case extypes.TrueFalse:
			values = 2
		}
		targets[kind] = append(targets[kind], len(targets[kind])%values)
	}
	for _, values := range targets {
		rng.Shuffle(len(values), func(i, j int) { values[i], values[j] = values[j], values[i] })
	}
	for i := range slots {
		slots[i].Type = kinds[i]
		slots[i].Target, targets[kinds[i]] = targets[kinds[i]][0], targets[kinds[i]][1:]
	}
	return slots
}

// sectionQuotas hands out questions one at a time: first one per section (largest first), then
// to the section with the most pages per question already given (D'Hondt), within page capacity.
func sectionQuotas(sections []section, count int) []int {
	quotas := make([]int, len(sections))
	for n := 0; n < count; n++ {
		best := -1
		for i, s := range sections {
			if quotas[i] >= maxQuestionsPerPage*len(s.Pages) {
				continue
			}
			if best < 0 || higherPriority(len(s.Pages), quotas[i], len(sections[best].Pages), quotas[best]) {
				best = i
			}
		}
		if best < 0 {
			break // every page already holds the maximum
		}
		quotas[best]++
	}
	return quotas
}

func higherPriority(pages int, quota int, otherPages int, otherQuota int) bool {
	if (quota == 0) != (otherQuota == 0) {
		return quota == 0
	}
	return pages*(otherQuota+1) > otherPages*(quota+1)
}

// spreadPages picks k pages (k <= 2*len(pages)) evenly across the section, using a page twice
// only once every page has one question.
func spreadPages(pages []extypes.Page, k int) []extypes.Page {
	var picked []extypes.Page
	for k > 0 {
		round := min(k, len(pages))
		for i := 0; i < round; i++ {
			picked = append(picked, pages[(2*i+1)*len(pages)/(2*round)])
		}
		k -= round
	}
	sort.SliceStable(picked, func(i, j int) bool { return picked[i].Number < picked[j].Number })
	return picked
}

// replacementPage picks the unused testable page closest to the slot's page in the same section.
func replacementPage(o outline, s slot, used map[int]bool) (extypes.Page, bool) {
	distance := func(page extypes.Page) int { return max(page.Number-s.Page.Number, s.Page.Number-page.Number) }
	var best extypes.Page
	found := false
	for _, sec := range o.Sections {
		if sec.Name != s.Section {
			continue
		}
		for _, page := range sec.Pages {
			if !used[page.Number] && (!found || distance(page) < distance(best)) {
				best, found = page, true
			}
		}
	}
	return best, found
}

// placeCorrect moves the correct option to target and shuffles the distractors around it.
func placeCorrect(options []string, correct int, target int, rng *rand.Rand) []string {
	distractors := slices.Delete(slices.Clone(options), correct, correct+1)
	rng.Shuffle(len(distractors), func(i, j int) { distractors[i], distractors[j] = distractors[j], distractors[i] })
	return slices.Insert(distractors, target, options[correct])
}

// similarity is the Jaccard overlap of the lower-cased words of two texts.
func similarity(a string, b string) float64 {
	wordsA, wordsB := wordSet(a), wordSet(b)
	if len(wordsA) == 0 || len(wordsB) == 0 {
		return 0
	}
	shared := 0
	for word := range wordsA {
		if wordsB[word] {
			shared++
		}
	}
	return float64(shared) / float64(len(wordsA)+len(wordsB)-shared)
}

func wordSet(text string) map[string]bool {
	words := map[string]bool{}
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		words[word] = true
	}
	return words
}

// Stats is the per-run quality report.
type Stats struct {
	Requested   int
	Planned     int
	Generated   int
	Dropped     int
	Moved       int // questions moved to another page after failing every attempt on theirs
	Regenerated int // extra attempts after a validation, duplicate or verification failure
	Rejected    int // attempts the verifier rejected
	Sections    int // sections with testable content
	PageCounts  map[int]int
	SectionHits map[string]int
	MCPositions [mcOptionCount]int
	TrueFalse   [2]int // true, false
}

func (s *Stats) record(item quizItem) {
	s.Generated++
	for _, page := range item.SourcePages {
		s.PageCounts[page]++
	}
	s.SectionHits[item.Section]++
	switch item.Type {
	case "mc":
		s.MCPositions[item.CorrectIndex]++
	case "tf":
		if isTrue, _ := parseTruth(item.AnswerText); isTrue {
			s.TrueFalse[0]++
		} else {
			s.TrueFalse[1]++
		}
	}
}

func (s Stats) String() string {
	pages := make([]int, 0, len(s.PageCounts))
	for page := range s.PageCounts {
		pages = append(pages, page)
	}
	sort.Ints(pages)
	var pageList []string
	for _, page := range pages {
		pageList = append(pageList, fmt.Sprintf("%d×%d", page, s.PageCounts[page]))
	}

	return fmt.Sprintf(`Quality report
  questions: %d generated of %d requested (%d planned, %d moved to another page, %d dropped, %d regenerations, %d verifier rejections)
  grounding: %d of %d questions passed source verification
  coverage: %d of %d sections, %d unique pages [%s]
  multiple-choice correct positions A/B/C/D: %v
  true/false answers true/false: %v`,
		s.Generated, s.Requested, s.Planned, s.Moved, s.Dropped, s.Regenerated, s.Rejected,
		s.Generated, s.Generated+s.Dropped,
		len(s.SectionHits), s.Sections, len(pages), strings.Join(pageList, " "),
		s.MCPositions, s.TrueFalse)
}

// Problems lists the acceptance criteria this run violates.
func (s Stats) Problems() []string {
	var problems []string
	if s.Generated < s.Requested {
		problems = append(problems, fmt.Sprintf("only %d of %d questions generated (%d dropped)", s.Generated, s.Requested, s.Dropped))
	}
	if len(s.SectionHits) < min(s.Sections, s.Requested) {
		problems = append(problems, fmt.Sprintf("questions cover %d of %d sections", len(s.SectionHits), s.Sections))
	}
	for page, n := range s.PageCounts {
		if n > maxQuestionsPerPage {
			problems = append(problems, fmt.Sprintf("page %d supplies %d questions", page, n))
		}
	}
	mcTotal := 0
	for _, n := range s.MCPositions {
		mcTotal += n
	}
	for position, n := range s.MCPositions {
		if mcTotal >= 5 && 2*n > mcTotal {
			problems = append(problems, fmt.Sprintf("%d of %d multiple-choice answers are %c", n, mcTotal, 'A'+position))
		}
	}
	if s.TrueFalse[0]+s.TrueFalse[1] >= 3 && (s.TrueFalse[0] == 0 || s.TrueFalse[1] == 0) {
		problems = append(problems, fmt.Sprintf("true/false answers are all the same: %v", s.TrueFalse))
	}
	return problems
}
