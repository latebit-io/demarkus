package graphstore

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/links"
)

// nodeRowRe matches a node table row: | [label](url) | title | status | N |
// Captures the link destination (not the display text) as the canonical URL.
// The title group handles backslash-escaped pipes (\|) so they aren't treated as column delimiters.
var nodeRowRe = regexp.MustCompile(`^\|\s*\[[^\]]+\]\(([^)]+)\)\s*\|\s*((?:[^\\|]|\\.)*?)\s*\|\s*(\S+)\s*\|\s*(\d+)\s*\|$`)

// edgeRowRe matches an enriched edge row: | from | to | rel | label | anchor | count |
// Rel and anchor may be empty; the label group handles escaped pipes like nodeRowRe's title.
var edgeRowRe = regexp.MustCompile(`^\|\s*(\S+)\s*\|\s*(\S+)\s*\|\s*(\S*)\s*\|\s*((?:[^\\|]|\\.)*?)\s*\|\s*(\S*)\s*\|\s*(\d+)\s*\|$`)

// Export renders the graph store as a publishable markdown document, which
// stores seed from; a crawl never reads it. Thread-safe.
func (s *Store) Export() string {
	nodes, edges := s.Snapshot()
	return BuildExport(time.Now(), nodes, edges)
}

// Snapshot returns deterministic copies of the graph's nodes and edges.
func (s *Store) Snapshot() ([]StoredNode, []StoredEdge) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	nodes := make([]StoredNode, 0, len(s.nodes))
	for _, n := range s.nodes {
		nodes = append(nodes, *n)
	}
	sort.Slice(nodes, func(i, j int) bool { return lessStoredNode(&nodes[i], &nodes[j]) })

	edges := s.liveEdgesLocked()
	sort.Slice(edges, func(i, j int) bool { return lessStoredEdge(&edges[i], &edges[j]) })
	return nodes, edges
}

// exportedLine opens the export's timestamp, the one line two renders of
// the same graph differ in.
const exportedLine = "> Exported: "

// BuildExport renders a deterministic graph export for one timestamp.
func BuildExport(exported time.Time, nodes []StoredNode, edges []StoredEdge) string {
	return buildExport(exported, slices.Clone(nodes), slices.Clone(edges))
}

// buildExport is BuildExport over slices it may sort in place.
func buildExport(exported time.Time, nodes []StoredNode, edges []StoredEdge) string {
	sort.Slice(nodes, func(i, j int) bool { return lessStoredNode(&nodes[i], &nodes[j]) })
	sort.Slice(edges, func(i, j int) bool { return lessStoredEdge(&edges[i], &edges[j]) })
	var b strings.Builder
	b.WriteString("# Document Graph\n\n")
	b.WriteString(exportedLine + exported.UTC().Format(time.RFC3339) + "\n")
	fmt.Fprintf(&b, "> Nodes: %d\n", len(nodes))
	fmt.Fprintf(&b, "> Edges: %d\n", len(edges))

	b.WriteString("\n## Nodes\n\n")
	b.WriteString("| URL | Title | Status | Links |\n")
	b.WriteString("|-----|-------|--------|-------|\n")
	for i := range nodes {
		n := &nodes[i]
		status := strings.ReplaceAll(strings.Join(strings.Fields(n.Status), "-"), "|", "-")
		if status == "" {
			status = "external"
		}
		fmt.Fprintf(&b, "| [%s](%s) | %s | %s | %d |\n",
			n.URL, n.URL, escapeCell(n.Title), status, n.LinkCount)
	}

	if len(edges) > 0 {
		b.WriteString("\n## Edges\n\n")
		b.WriteString("| From | To | Rel | Label | Anchor | Count |\n")
		b.WriteString("|------|----|-----|-------|--------|-------|")
		for _, e := range edges {
			fmt.Fprintf(&b, "\n| %s | %s | %s | %s | %s | %d |",
				e.From, e.To, e.Rel, escapeCell(e.Label), e.Anchor, max(e.Count, 1))
		}
		b.WriteString("\n")
	}

	writeExportObservations(&b, nodes)
	return b.String()
}

func lessStoredNode(a, b *StoredNode) bool {
	return a.URL < b.URL
}

func lessStoredEdge(a, b *StoredEdge) bool {
	if a.From != b.From {
		return a.From < b.From
	}
	if a.To != b.To {
		return a.To < b.To
	}
	return a.Rel < b.Rel
}

// escapeCell escapes characters that would break markdown table formatting.
// Backslashes are escaped first so that subsequent escapes are unambiguous.
func escapeCell(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

// unescapeCell reverses escapeCell in reverse order.
func unescapeCell(s string) string {
	s = strings.ReplaceAll(s, `\|`, "|")
	s = strings.ReplaceAll(s, `\\`, `\`)
	return s
}

// ParseExport extracts nodes and edges from an exported graph markdown document.
// It follows the same table-parsing pattern as the index package.
func ParseExport(body string) ([]StoredNode, []StoredEdge) {
	var nodes []StoredNode
	var edges []StoredEdge

	inTable := false
	headerSeen := false
	section := "" // "nodes" or "edges"

	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimSpace(line)

		// Detect section headers.
		if strings.HasPrefix(trimmed, "## Nodes") {
			section = "nodes"
			inTable = false
			headerSeen = false
			continue
		}
		if strings.HasPrefix(trimmed, "## Edges") {
			section = "edges"
			inTable = false
			headerSeen = false
			continue
		}

		if !strings.HasPrefix(trimmed, "|") {
			inTable = false
			headerSeen = false
			continue
		}

		if !inTable {
			inTable = true
			headerSeen = false
			continue
		}
		if !headerSeen {
			headerSeen = true
			continue
		}

		switch section {
		case "nodes":
			m := nodeRowRe.FindStringSubmatch(trimmed)
			if m == nil {
				continue
			}
			linkCount, err := strconv.Atoi(m[4])
			if err != nil {
				linkCount = 0 // digits only per the regex: an overflow reads as zero links
			}
			// Cloned: a kept row must not hold the whole export body.
			nodes = append(nodes, StoredNode{
				URL:       strings.Clone(m[1]),
				Title:     strings.Clone(unescapeCell(m[2])),
				Status:    strings.Clone(m[3]),
				LinkCount: linkCount,
			})
		case "edges":
			if m := edgeRowRe.FindStringSubmatch(trimmed); m != nil {
				count, err := strconv.Atoi(m[6])
				if err != nil {
					count = 0 // digits only per the regex: an overflow falls to the floor of one below
				}
				edges = append(edges, StoredEdge{
					From:   strings.Clone(m[1]),
					To:     strings.Clone(m[2]),
					Rel:    strings.Clone(m[3]),
					Label:  strings.Clone(unescapeCell(m[4])),
					Anchor: strings.Clone(m[5]),
					Count:  max(count, 1),
				})
			}
		}
	}

	if err := readExportObservations(body, nodes); err != nil {
		// The permissive parser cannot return errors; retain unknown freshness.
		for i := range nodes {
			nodes[i].Observation = graph.Observation{}
			nodes[i].Etag = ""
		}
	}
	return nodes, edges
}

// ParseExportStrict validates a generated export before parsing it.
func ParseExportStrict(body string) ([]StoredNode, []StoredEdge, error) {
	if len(body) > protocol.MaxBodyLength {
		return nil, nil, fmt.Errorf("graph export exceeds body limit: %d", len(body))
	}
	if firstNonemptyExportLine(body) != "# Document Graph" {
		return nil, nil, errors.New("graph export title is invalid")
	}
	meta := make(map[string]string)
	for line := range strings.SplitSeq(body, "\n") {
		if !strings.HasPrefix(line, "> ") {
			continue
		}
		key, value, ok := strings.Cut(strings.TrimPrefix(line, "> "), ": ")
		if !ok || value == "" {
			return nil, nil, fmt.Errorf("invalid graph export metadata %q", line)
		}
		if key != "Exported" && key != "Nodes" && key != "Edges" {
			return nil, nil, fmt.Errorf("unknown graph export metadata %q", key)
		}
		if _, duplicate := meta[key]; duplicate {
			return nil, nil, fmt.Errorf("duplicate graph export metadata %q", key)
		}
		meta[key] = value
	}
	exported, err := time.Parse(time.RFC3339, meta["Exported"])
	if err != nil {
		return nil, nil, fmt.Errorf("invalid graph export time: %w", err)
	}
	if exported.Year() < 1 || exported.Year() > 9999 {
		return nil, nil, errors.New("invalid graph export year")
	}
	declaredNodes, err := strconv.Atoi(meta["Nodes"])
	if err != nil || declaredNodes < 0 {
		return nil, nil, errors.New("invalid graph export node count")
	}
	declaredEdges, err := strconv.Atoi(meta["Edges"])
	if err != nil || declaredEdges < 0 {
		return nil, nil, errors.New("invalid graph export edge count")
	}
	if err := validateExportTables(body, declaredEdges > 0); err != nil {
		return nil, nil, err
	}
	nodes, edges := ParseExport(body)
	if err := readExportObservations(body, nodes); err != nil {
		return nil, nil, err
	}
	if len(nodes) != declaredNodes || len(edges) != declaredEdges {
		return nil, nil, fmt.Errorf("graph export count mismatch: got %d nodes/%d edges, want %d/%d",
			len(nodes), len(edges), declaredNodes, declaredEdges)
	}
	if err := normalizeStrictExport(nodes, edges); err != nil {
		return nil, nil, err
	}
	return nodes, edges, nil
}

func normalizeStrictExport(nodes []StoredNode, edges []StoredEdge) error {
	seenNodes := make(map[string]struct{}, len(nodes))
	for i := range nodes {
		if err := validateSnapshotURL(nodes[i].URL); err != nil {
			return err
		}
		nodes[i].URL = links.CanonicalURL(nodes[i].URL)
		if _, duplicate := seenNodes[nodes[i].URL]; duplicate {
			return fmt.Errorf("duplicate graph node %q", nodes[i].URL)
		}
		seenNodes[nodes[i].URL] = struct{}{}
	}
	seenEdges := make(map[edgeKey]struct{}, len(edges))
	for i := range edges {
		if err := validateSnapshotURL(edges[i].From); err != nil {
			return err
		}
		if err := validateSnapshotURL(edges[i].To); err != nil {
			return err
		}
		edges[i].From = links.CanonicalURL(edges[i].From)
		edges[i].To = links.CanonicalURL(edges[i].To)
		key := edges[i].key()
		if _, duplicate := seenEdges[key]; duplicate {
			return fmt.Errorf("duplicate graph edge %q -> %q", edges[i].From, edges[i].To)
		}
		seenEdges[key] = struct{}{}
	}
	return nil
}

func validateExportTables(body string, requireEdges bool) error { //nolint:gocyclo // strict state-machine validation stays linear
	section := ""
	rowIndex := 0
	foundNodes, foundEdges := false, false
	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimSpace(line)
		switch trimmed {
		case "## Nodes":
			if foundNodes {
				return errors.New("duplicate graph nodes table")
			}
			section, rowIndex, foundNodes = "nodes", 0, true
			continue
		case "## Edges":
			if foundEdges {
				return errors.New("duplicate graph edges table")
			}
			if section == "nodes" && rowIndex < 2 {
				return errors.New("graph nodes table is incomplete")
			}
			section, rowIndex, foundEdges = "edges", 0, true
			continue
		}
		if section == "" || !strings.HasPrefix(trimmed, "|") {
			continue
		}
		rowIndex++
		if rowIndex == 1 {
			want := "| URL | Title | Status | Links |"
			if section == "edges" {
				want = "| From | To | Rel | Label | Anchor | Count |"
			}
			if trimmed != want {
				return fmt.Errorf("invalid graph %s header", section)
			}
			continue
		}
		if rowIndex == 2 {
			cells := strings.Split(strings.Trim(trimmed, "|"), "|")
			wantColumns := 4
			if section == "edges" {
				wantColumns = 6
			}
			if len(cells) != wantColumns {
				return fmt.Errorf("invalid graph %s separator", section)
			}
			for _, cell := range cells {
				cell = strings.TrimSpace(cell)
				if len(cell) < 3 || strings.Trim(cell, "-") != "" {
					return fmt.Errorf("invalid graph %s separator", section)
				}
			}
			continue
		}
		if section == "nodes" {
			match := nodeRowRe.FindStringSubmatch(trimmed)
			if match == nil {
				return fmt.Errorf("invalid graph node row %q", trimmed)
			}
			if _, err := strconv.Atoi(match[4]); err != nil {
				return fmt.Errorf("invalid graph node link count %q", match[4])
			}
			continue
		}
		match := edgeRowRe.FindStringSubmatch(trimmed)
		if match == nil {
			return fmt.Errorf("invalid graph edge row %q", trimmed)
		}
		count, err := strconv.Atoi(match[6])
		if err != nil || count < 1 {
			return fmt.Errorf("invalid graph edge count %q", match[6])
		}
	}
	if section != "" && rowIndex < 2 {
		return fmt.Errorf("graph %s table is incomplete", section)
	}
	if !foundNodes || (requireEdges && !foundEdges) {
		return errors.New("graph export table is missing")
	}
	return nil
}

func firstNonemptyExportLine(body string) string {
	for line := range strings.SplitSeq(body, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}
