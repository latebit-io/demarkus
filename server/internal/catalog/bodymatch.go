package catalog

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/protocol"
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
	entry    *Entry
	doc      *DocSections
	sec      *section
	ids      []termID
	catalog  bool
	score    float64
	subjects int
}

// bareSection is the row for a document matched by tags or title alone.
var bareSection = section{}

type partialRow struct {
	sec      *section
	subjects int
}

type partialDocument struct {
	entry *Entry
	doc   *DocSections
	ids   []termID
	rows  []partialRow
}

type termRows struct {
	documents []partialDocument
	rows      []partialRow
}

type bodyScan struct {
	terms       []string
	subject     []bool
	subjects    []string
	layoutPrior func(path string) float64
	found       []bodyCandidate
	partial     termRows
	leftOut     termRows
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
	partialIDF := subjectIDF(idf, scan.subject)
	found, allTerms := scan.found, len(scan.found)
	if allTerms < partialFill {
		found = append(found, scan.bestPartial(partialIDF, partialFill-allTerms)...)
	}
	matches := Matches{Total: len(found), AllTerms: allTerms, Unmatched: scan.unmatched()}
	if matches.Total < partialFill {
		weak, closest := scan.bestLeftOut(found, partialIDF, opts.weakRoom(len(found)))
		for i := range weak {
			matches.Weak = append(matches.Weak, weak[i].result(scan.subjects))
		}
		matches.LeftOut, matches.Closest = len(scan.leftOut.rows), nearMisses(closest)
	}
	if opts.Max > 0 && len(found) > opts.Max {
		found = found[:opts.Max]
	}
	matches.Rows = make([]Result, len(found))
	for i, f := range found {
		shown := words
		if i >= allTerms {
			shown = scan.subjects
		}
		matches.Rows[i] = f.result(shown)
	}
	return matches
}

func (c *bodyCandidate) result(shown []string) Result {
	return Result{
		Entry:   *c.entry,
		Anchor:  c.sec.anchor,
		Heading: c.sec.heading,
		Snippet: snippet(c.sec.text, shown),
		Terms:   c.subjects,
		doc:     c.doc,
	}
}

func (opts *Options) weakRoom(found int) int {
	switch {
	case !opts.Weak:
		return 0
	case opts.Max > 0:
		return min(opts.Max, partialFill) - found
	default:
		return partialFill - found
	}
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

func (r *termRows) add(e *Entry, doc *DocSections, ids []termID, row partialRow) {
	r.rows = append(r.rows, row)
	if n := len(r.documents); n == 0 || r.documents[n-1].entry != e {
		r.documents = append(r.documents, partialDocument{entry: e, doc: doc, ids: ids})
	}
	last := &r.documents[len(r.documents)-1]
	last.rows = r.rows[len(r.rows)-len(last.rows)-1:]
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
		if !opts.admits(e, doc, scope) {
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
			scan.found = append(scan.found, bodyCandidate{entry: e, doc: doc, sec: &bareSection, catalog: true, ids: ids})
		}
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
				scan.found = append(scan.found, bodyCandidate{entry: e, doc: doc, sec: sec, ids: ids})
			case !own || len(scan.found) >= partialFill:
			case subjects < needed && len(scan.found)+len(scan.partial.rows) >= partialFill:
			case subjects < needed:
				scan.leftOut.add(e, doc, ids, partialRow{sec: sec, subjects: subjects})
			default:
				scan.partial.add(e, doc, ids, partialRow{sec: sec, subjects: subjects})
			}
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
		cand.score = s.bm25(cand, idf)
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

func subjectIDF(idf []float64, subject []bool) []float64 {
	out := slices.Clone(idf)
	for j := range out {
		if !subject[j] {
			out[j] = 0
		}
	}
	return out
}

func nearMisses(closest []bodyCandidate) []protocol.NearMiss {
	out := make([]protocol.NearMiss, len(closest))
	for i := range closest {
		cand := &closest[i]
		out[i] = protocol.NearMiss{Terms: cand.subjects, Path: cand.entry.Path, Anchor: cand.sec.anchor}
	}
	return out
}

func (s *bodyScan) bestLeftOut(shown []bodyCandidate, idf []float64, room int) (weak, closest []bodyCandidate) {
	var document []bodyCandidate
	for _, doc := range s.leftOut.documents {
		if slices.ContainsFunc(shown, func(c bodyCandidate) bool { return c.entry == doc.entry }) {
			continue
		}
		document = s.rankRows(document[:0], doc, idf, 1)
		weak = keepBest(weak, &document[0], room)
		if len(document[0].sec.anchor) > namedAnchorBytes {
			doc.rows = slices.DeleteFunc(doc.rows, func(row partialRow) bool { return len(row.sec.anchor) > namedAnchorBytes })
			document = s.rankRows(document[:0], doc, idf, 1)
		}
		if len(document) > 0 {
			closest = keepBest(closest, &document[0], closestNamed)
		}
	}
	return weak, closest
}

func (s *bodyScan) rankRows(into []bodyCandidate, doc partialDocument, idf []float64, limit int) []bodyCandidate {
	documentPrior := s.priorOf(doc.entry)
	for _, row := range doc.rows {
		cand := bodyCandidate{entry: doc.entry, doc: doc.doc, sec: row.sec, ids: doc.ids, subjects: row.subjects}
		share := float64(row.subjects) / float64(len(s.subjects))
		cand.score = s.bm25(&cand, idf) * share * documentPrior
		into = keepBest(into, &cand, limit)
	}
	return into
}

func (s *bodyScan) bestPartial(idf []float64, limit int) []bodyCandidate {
	var best, spare, document []bodyCandidate
	for _, doc := range s.partial.documents {
		document = s.rankRows(document[:0], doc, idf, limit)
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

func (s *bodyScan) bm25(cand *bodyCandidate, idf []float64) float64 {
	score := 0.0
	lengthNorm := 1 - bm25B + bm25B*float64(cand.sec.length)/max(s.avgLength, 1)
	for j, id := range cand.ids {
		if id != absentTerm {
			if i, ok := slices.BinarySearch(cand.sec.tokens, id); ok {
				tf := float64(cand.sec.tf[i])
				score += idf[j] * tf * (bm25K1 + 1) / (tf + bm25K1*lengthNorm)
			}
			if cand.sec.trailHas(id) {
				score += idf[j] * trailWeight
			}
		}
		if s.declared[j] && cand.entry.terms.has(s.terms[j]) {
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
