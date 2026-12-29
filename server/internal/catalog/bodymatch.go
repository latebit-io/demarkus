package catalog

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/protocol/mdtext"
)

// BM25 parameters plus the weights added for a term found in the heading
// trail or in tags and title. Order is implementation-defined by the spec;
// only recall and the importance prior are contractual.
const (
	bm25K1      = 1.2
	bm25B       = 0.75
	trailWeight = 1.5
	docWeight   = 2.0
)

// Reference ranking knobs tuned on the retrieval benchmark (plan:
// token-efficient retrieval, workstream 3): the importance prior's floor
// and the boost for a tags-or-title match.
const (
	priorFloor         = 0.3
	catalogBoost       = 2.0
	partialPerDocument = 3
)

var tagShaped = regexp.MustCompile(`</?[A-Za-z](?:[^<>\s]*[^<>\s=-])?>?`)

var functionWords = mdtext.TokenSet([]string{`
	about all am an and any are as at be been being but by can could did do
	does for from had has have he her his how if in into is it its me my no
	not of on or our shall she should so than that the their them then there
	these they this those to us was we were what when where which who whom
	whose why will with would you your don't doesn't how's isn't it's that's
	what's where's who's`})

type bodyCandidate struct {
	entry   *Entry
	sec     *section
	ids     []termID // the query terms in this document's vocabulary
	catalog bool     // tags or title carry every term: one boosted bare-path row
	score   float64
}

// bareSection is the row for a document matched by tags or title alone.
var bareSection = section{}

type partialRow struct {
	sec   *section
	share float64
}

type partialDocument struct {
	entry *Entry
	ids   []termID
	rows  int
}

type bodyScan struct {
	terms       []string
	subject     []bool
	subjects    []string
	layoutPrior func(path string) float64
	found       []bodyCandidate
	partial     []partialDocument
	partialRows []partialRow
	leftOut     int
	df          []int
	declared    []bool
	unindexed   bool
	sections    int
	avgLength   float64
}

func lookupBody(index Index, words []string, scope string, opts Options) Matches {
	if len(words) == 0 {
		return Matches{}
	}
	scan := scanBody(index, words, scope, &opts)
	idf := idfs(scan, len(words))
	scan.rankFull(idf)
	found, allTerms := scan.found, len(scan.found)
	if allTerms < partialFill {
		found = append(found, scan.bestPartial(idf, partialFill-allTerms)...)
	}
	total, leftOut := len(found), 0
	if total < partialFill {
		leftOut = scan.leftOut
	}
	if opts.Max > 0 && len(found) > opts.Max {
		found = found[:opts.Max]
	}
	results := make([]Result, len(found))
	for i, f := range found {
		shown := words
		if i >= allTerms {
			shown = scan.subjects
		}
		results[i] = Result{
			Entry:   *f.entry,
			Anchor:  f.sec.anchor,
			Heading: f.sec.heading,
			Snippet: snippet(f.sec.text, shown),
		}
	}
	return Matches{Rows: results, Total: total, AllTerms: allTerms, Unmatched: scan.unmatched(), LeftOut: leftOut}
}

func (s *bodyScan) unmatched() []string {
	if s.unindexed {
		return nil
	}
	var out []string
	for i, t := range s.terms {
		if s.subject[i] && s.df[i] == 0 && !s.declared[i] {
			out = append(out, t)
		}
	}
	return out
}

func newBodyScan(terms []string, layoutPrior func(path string) float64) *bodyScan {
	scan := &bodyScan{terms: terms, layoutPrior: layoutPrior, df: make([]int, len(terms)), declared: make([]bool, len(terms)), subject: make([]bool, len(terms))}
	for i, t := range terms {
		if _, ok := functionWords[strings.ReplaceAll(t, "’", "'")]; !ok {
			scan.subject[i] = true
			scan.subjects = append(scan.subjects, t)
		}
	}
	return scan
}

func (s *bodyScan) markDocument(e *Entry, docHas []bool) (present, subjects int) {
	for i, t := range s.terms {
		docHas[i] = e.terms.has(t)
		if docHas[i] {
			s.declared[i] = true
			present++
			if s.subject[i] {
				subjects++
			}
		}
	}
	return present, subjects
}

func scanBody(index Index, terms []string, scope string, opts *Options) *bodyScan {
	scan := newBodyScan(terms, opts.Prior)
	needed := max(min(2, len(scan.subjects)), (len(scan.subjects)+1)/2)
	totalLength := 0
	docHas := make([]bool, len(terms))
	for e, doc := range index.Entries(scope) {
		if !opts.admits(e, scope) {
			continue
		}
		if doc == nil {
			scan.unindexed = true
			continue
		}
		ids := doc.ids(terms)
		docPresent, docSubjects := scan.markDocument(e, docHas)
		docMatches := docPresent == len(terms)
		if docMatches {
			// The catalog answer: tags or title carry every term, so the
			// document is the row, as in catalog mode.
			scan.found = append(scan.found, bodyCandidate{entry: e, sec: &bareSection, catalog: true, ids: ids})
		}
		firstRow := len(scan.partialRows)
		for i := range doc.sections {
			sec := &doc.sections[i]
			scan.sections++
			totalLength += int(sec.length)
			present, hits, subjects, own := docPresent, 0, docSubjects, false
			for j, id := range ids {
				if id == absentTerm {
					continue
				}
				inSection := hasTerm(sec.tokens, id) || sec.headingHas(id)
				if !inSection && !sec.ancestorHas(id) {
					continue
				}
				scan.df[j]++
				hits++
				own = own || inSection && scan.subject[j]
				if !docHas[j] {
					present++
					if scan.subject[j] {
						subjects++
					}
				}
			}
			switch {
			case docMatches || hits == 0:
			case present == len(terms):
				scan.found = append(scan.found, bodyCandidate{entry: e, sec: sec, ids: ids})
			case !own || len(scan.found) >= partialFill:
			case subjects < needed:
				scan.leftOut++
			default:
				scan.partialRows = append(scan.partialRows, partialRow{sec: sec, share: float64(subjects) / float64(len(scan.subjects))})
			}
		}
		if rows := len(scan.partialRows) - firstRow; rows > 0 {
			scan.partial = append(scan.partial, partialDocument{entry: e, ids: ids, rows: rows})
		}
	}
	if scan.sections > 0 {
		scan.avgLength = float64(totalLength) / float64(scan.sections)
	}
	return scan
}

func (s *bodyScan) rankFull(idf []float64) {
	maxScore := 0.0
	for i := range s.found {
		cand := &s.found[i]
		cand.score = bm25(cand, s.terms, idf, s.avgLength)
		if cand.catalog {
			cand.score *= catalogBoost
		}
		maxScore = max(maxScore, cand.score)
	}
	for i := range s.found {
		norm := 1.0
		if maxScore > 0 {
			norm = s.found[i].score / maxScore
		}
		s.found[i].score = norm * s.priorOf(s.found[i].entry)
	}
	slices.SortStableFunc(s.found, compareBody)
}

func (s *bodyScan) priorOf(e *Entry) float64 {
	if s.layoutPrior == nil {
		return prior(e)
	}
	return prior(e) * s.layoutPrior(e.Path)
}

func (s *bodyScan) bestPartial(idf []float64, limit int) []bodyCandidate {
	subjectIDF := slices.Clone(idf)
	for j := range subjectIDF {
		if !s.subject[j] {
			subjectIDF[j] = 0
		}
	}
	var best, spare, document []bodyCandidate
	rows := s.partialRows
	for _, doc := range s.partial {
		documentPrior := s.priorOf(doc.entry)
		document = document[:0]
		for _, row := range rows[:doc.rows] {
			cand := bodyCandidate{entry: doc.entry, sec: row.sec, ids: doc.ids}
			cand.score = bm25(&cand, s.terms, subjectIDF, s.avgLength) * row.share * documentPrior
			document = keepBest(document, &cand, limit)
		}
		rows = rows[doc.rows:]
		for i := range document {
			if i < partialPerDocument {
				best = keepBest(best, &document[i], limit)
			} else {
				spare = keepBest(spare, &document[i], limit)
			}
		}
	}
	best = append(best, spare[:min(len(spare), limit-len(best))]...)
	slices.SortStableFunc(best, compareBody)
	return best
}

func keepBest(best []bodyCandidate, cand *bodyCandidate, limit int) []bodyCandidate {
	i, _ := slices.BinarySearchFunc(best, *cand, compareBody)
	if i >= limit {
		return best
	}
	best = slices.Insert(best, i, *cand)
	return best[:min(len(best), limit)]
}

func compareBody(a, b bodyCandidate) int {
	if a.score != b.score {
		return cmp.Compare(b.score, a.score)
	}
	if c := cmp.Compare(a.entry.Path, b.entry.Path); c != 0 {
		return c
	}
	return cmp.Compare(a.sec.anchor, b.sec.anchor)
}

// prior scales a normalized score by declared importance, then by the
// document's standing.
func prior(e *Entry) float64 {
	return (priorFloor + (1-priorFloor)*e.Importance) * e.standing.Weight()
}

// idfs is the BM25 inverse document frequency per term over the scanned
// sections, fixed for the query.
func idfs(scan *bodyScan, n int) []float64 {
	idf := make([]float64, n)
	sections := float64(scan.sections)
	for j := range idf {
		df := float64(scan.df[j])
		idf[j] = math.Log(1 + (sections-df+0.5)/(df+0.5))
	}
	return idf
}

// bm25 scores one candidate: the text part per term plus the trail and
// document weights when the term was found there; idf is per term.
func bm25(cand *bodyCandidate, terms []string, idf []float64, avgLength float64) float64 {
	score := 0.0
	lengthNorm := 1 - bm25B + bm25B*float64(cand.sec.length)/max(avgLength, 1)
	for j, t := range terms {
		if i, ok := slices.BinarySearch(cand.sec.tokens, cand.ids[j]); ok {
			tf := float64(cand.sec.tf[i])
			score += idf[j] * tf * (bm25K1 + 1) / (tf + bm25K1*lengthNorm)
		}
		if cand.sec.trailHas(cand.ids[j]) {
			score += idf[j] * trailWeight
		}
		if cand.entry.terms.has(t) {
			score += idf[j] * docWeight
		}
	}
	return score
}

// snippet picks the line of text showing the most query terms (the first
// line when none does) and caps it at SnippetBytes on a rune boundary.
func snippet(text string, terms []string) string {
	best, bestHits := "", -1
	for line := range strings.SplitSeq(text, "\n") {
		lower := strings.ToLower(line)
		hits := 0
		for _, t := range terms {
			if strings.Contains(lower, t) {
				hits++
			}
		}
		if hits > bestHits {
			best, bestHits = line, hits
		}
	}
	if len(best) > SnippetBytes {
		best = cutAtRune(best, SnippetBytes-len("...")) + "..."
	}
	if !tagShaped.MatchString(best) {
		return best
	}
	best = tagShaped.ReplaceAllStringFunc(best, func(tag string) string {
		return " " + strings.Replace(tag[1:], ">", " ", 1)
	})
	return strings.Join(strings.Fields(best), " ")
}
