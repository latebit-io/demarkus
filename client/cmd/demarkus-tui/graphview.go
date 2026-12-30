package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/internal/tokens"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
	"github.com/latebit-io/demarkus/protocol/links"
	runewidth "github.com/mattn/go-runewidth"
)

// viewMode distinguishes between document reading and graph exploration.
type viewMode int

const (
	viewDocument viewMode = iota
	viewGraph
)

// graphSubView selects which data the graph view displays.
type graphSubView int

const (
	subViewLinks     graphSubView = iota // BFS tree from current doc (default)
	subViewBacklinks                     // documents linking TO current doc
	subViewTopology                      // all explored nodes by importance
)

// crawlResult is sent when the async graph crawl completes.
type crawlResult struct {
	graph *graph.Graph
	err   error
	url   string
	seq   uint64
}

type relationRefreshResult struct {
	url     string
	summary string
	seq     uint64
}

type graphSaveResult struct {
	store      *graphstore.Store
	err        error
	generation uint64
}

// graphListItem is a flattened node for display in the tree view.
type graphListItem struct {
	observation *graph.Observation
	url         string
	title       string
	status      string
	depth       int
	backlinks   int // inbound link count from the graph
	edges       []graphstore.NeighborhoodEdge
	omitted     int
}

// maxCrawlNodes caps the number of documents crawled to prevent runaway graphs.
const maxCrawlNodes = 200

func (r terminalReader) graphFetch() graphstore.FetchFunc {
	if r.system != nil {
		return knowledge.GraphFetch(r.system, r.loginID)
	}
	r.credentials.store = tokens.LoadDefault()
	return knowledge.Direct{Client: r.direct, Credentials: r.credentials}.GraphFetch()
}

func previewGraph(store *graphstore.Store, root string) *graph.Graph {
	if store == nil || store.GetNode(root) == nil {
		return nil
	}
	g := store.ToGraph()
	remaining := maxCrawlNodes - 1
	for _, edge := range g.GetEdges() {
		if edge.From != root || !strings.HasPrefix(edge.To, "mark://") || g.GetNode(edge.To) != nil {
			continue
		}
		g.AddNode(&graph.Node{URL: edge.To, Title: edge.Label, Depth: 1})
		remaining--
		if remaining == 0 {
			break
		}
	}
	return g
}

func (m model) startCrawl(ctx context.Context, url string) tea.Cmd {
	seq, gs, reader := m.crawlSeq, m.graphStore, m.reader()
	opts := graphstore.CrawlOptions{MaxDepth: 10, MaxNodes: maxCrawlNodes, Workers: 5}
	if m.system != nil {
		opts.Workers = 1
	}
	return func() tea.Msg {
		read := reader.graphFetch()
		g, err := gs.CrawlAndPersist(ctx, url, read, opts)
		if gs != nil && ctx.Err() == nil {
			if sources := gs.Backlinks(url); len(sources) > 0 {
				_, validationErr := gs.Revalidate(ctx, sources, read)
				err = errors.Join(err, validationErr)
			}
		}
		return crawlResult{graph: g, err: err, url: url, seq: seq}
	}
}

func (m *model) cancelCrawl() {
	if m.crawlCancel != nil {
		m.crawlCancel()
		m.crawlCancel = nil
		m.crawling = false
		m.crawlSeq++
	}
}

func (m model) handleRelationsToggle() (tea.Model, tea.Cmd) {
	url := links.CanonicalURL(m.currentURL)
	if url == "" {
		return m, nil
	}
	m.cancelCrawl()
	m.viewMode = viewGraph
	m.graphSubView = subViewBacklinks
	m.graphWarning = ""
	m.graphPageBack = nil
	m.graphNodes = nil
	m.graphPageCursor = ""
	m.graphPageNext = ""
	m.graphPageTotal = 0
	m.graphIdx = 0
	if err := m.loadRelationsPage(url, ""); err != nil {
		m.graphWarning = "query relations: " + err.Error()
	}
	var refresh tea.Cmd
	if m.graphStore != nil && (m.client != nil || m.system != nil) {
		ctx, cancel := context.WithCancel(context.Background())
		m.crawlCancel = cancel
		m.crawlSeq++
		refresh = m.startRelationRefresh(ctx, url)
	}
	m.showGraph()
	return m, refresh
}

func (m model) startRelationRefresh(ctx context.Context, url string) tea.Cmd {
	seq := m.crawlSeq
	store := m.graphStore
	reader := m.reader()
	return func() tea.Msg {
		urls := store.Backlinks(url)
		if len(urls) == 0 {
			return relationRefreshResult{url: url, seq: seq}
		}
		result, err := store.Revalidate(ctx, urls, reader.graphFetch())
		return relationRefreshResult{url: url, summary: graphstore.ValidationSummary(result, err), seq: seq}
	}
}

func saveGraphCache(store *graphstore.Store) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return store.SaveContext(ctx)
}

func saveGraphStore(store *graphstore.Store, generation uint64) tea.Cmd {
	return func() tea.Msg {
		return graphSaveResult{store: store, err: saveGraphCache(store), generation: generation}
	}
}

type finalGraphSave struct {
	save func()
}

func finishGraphSave(store *graphstore.Store) *finalGraphSave {
	return &finalGraphSave{save: sync.OnceFunc(func() {
		if err := saveGraphCache(store); err != nil {
			fmt.Fprintln(os.Stderr, "Could not save a previous login's graph cache. Reopen the affected pages to rebuild their links.")
		}
	})}
}

func (job *finalGraphSave) run() tea.Msg {
	job.save()
	return job
}

func flattenGraph(g *graph.Graph, rootURL string) []graphListItem {
	if g == nil {
		return nil
	}
	root := g.GetNode(rootURL)
	if root == nil {
		return nil
	}

	outgoing, inDegrees := g.Adjacency()

	var items []graphListItem
	visited := map[string]bool{rootURL: true}
	queue := []string{rootURL}

	for len(queue) > 0 {
		url := queue[0]
		queue = queue[1:]

		n := g.GetNode(url)
		if n == nil {
			continue
		}

		status := n.Status
		if n.Incomplete {
			status = "partial"
		}
		items = append(items, graphListItem{
			url:         n.URL,
			title:       n.Title,
			status:      status,
			depth:       n.Depth,
			backlinks:   inDegrees[n.URL],
			observation: &n.Observation,
		})

		for _, neighbor := range outgoing[url] {
			if !visited[neighbor] {
				visited[neighbor] = true
				queue = append(queue, neighbor)
			}
		}
	}

	return items
}

type graphNeighborhoodPage struct {
	items      []graphListItem
	nextCursor string
	total      int
}

const graphNeighborhoodPageSize = 20

func graphNeighborhoodList(gs *graphstore.Store, url string, opts graphstore.NeighborhoodOptions) (graphNeighborhoodPage, error) {
	if gs == nil {
		return graphNeighborhoodPage{}, nil
	}
	page, err := gs.Neighborhood(url, opts)
	if err != nil {
		return graphNeighborhoodPage{}, err
	}
	items := make([]graphListItem, 0, len(page.Rows))
	for i := range page.Rows {
		row := &page.Rows[i]
		observation := row.Node.Observation
		var observed *graph.Observation
		if observation != (graph.Observation{}) {
			observed = &observation
		}
		items = append(items, graphListItem{
			url:         row.Node.URL,
			title:       row.Node.Title,
			status:      row.Node.Status,
			observation: observed,
			edges:       row.Edges,
			omitted:     row.OmittedEdges,
		})
	}
	return graphNeighborhoodPage{items: items, nextCursor: page.NextCursor, total: page.TotalRows}, nil
}

func (m *model) loadRelationsPage(url, cursor string) error {
	page, err := graphNeighborhoodList(m.graphStore, url, graphstore.NeighborhoodOptions{
		Direction: graphstore.NeighborhoodBoth,
		PageSize:  graphNeighborhoodPageSize,
		Cursor:    cursor,
	})
	if err != nil {
		return err
	}
	m.graphNodes = page.items
	m.graphPageCursor = cursor
	m.graphPageNext = page.nextCursor
	m.graphPageTotal = page.total
	m.graphIdx = 0
	return nil
}

// topologyList returns all nodes from the store sorted by backlink count descending.
func topologyList(gs *graphstore.Store) []graphListItem {
	if gs == nil {
		return nil
	}
	nodes := gs.AllNodes()
	degrees := gs.ToGraph().InDegrees()
	items := make([]graphListItem, 0, len(nodes))
	for i := range nodes {
		n := &nodes[i]
		items = append(items, graphListItem{
			url:         n.URL,
			title:       n.Title,
			status:      n.Status,
			backlinks:   degrees[n.URL],
			observation: &n.Observation,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].backlinks != items[j].backlinks {
			return items[i].backlinks > items[j].backlinks
		}
		return items[i].url < items[j].url
	})
	return items
}

const graphCursor = "> "

func renderGraphView(items []graphListItem, selectedIdx, width int) string {
	if len(items) == 0 {
		return "\n  No nodes discovered.\n"
	}

	var b strings.Builder
	b.WriteString("\n  Document Graph\n\n")

	for i, item := range items {
		label := item.title
		if label == "" {
			label = item.url
		}

		icon := statusIcon(item.status)

		// Indentation: 4 spaces per depth level.
		indent := strings.Repeat("    ", item.depth)

		// Tree connector.
		connector := ""
		if item.depth > 0 {
			connector = "├─ "
		}

		cursor := "  "
		if i == selectedIdx {
			cursor = graphCursor
		}

		// Backlink density indicator.
		density := ""
		if item.backlinks > 0 {
			density = fmt.Sprintf(" [%d←]", item.backlinks)
		}

		line := fmt.Sprintf("%s%s%s%s %s%s%s", cursor, indent, connector, icon, label, density, item.observation.Annotation())

		// Truncate to terminal cells (CJK/emoji are double-width).
		if width > 5 {
			line = truncateCells(hiddentext.Reveal(line), width-2)
		}

		b.WriteString(line)
		b.WriteByte('\n')
	}

	b.WriteString("\n  [Enter] navigate  [r] backlinks  [t] topology  [d/Esc] close  [q] quit\n")
	return b.String()
}

// truncateCells truncates s to maxCells terminal cells (double-width runes
// must not overflow), "..." tail. Truncate returns s unchanged when it fits;
// the <3 branch guards its tail-wider-than-width edge (bare "...").
func truncateCells(s string, maxCells int) string {
	if maxCells < 3 {
		return runewidth.Truncate(s, maxCells, "")
	}
	return runewidth.Truncate(s, maxCells, "...")
}

func statusIcon(status string) string {
	switch status {
	case "ok":
		return "●"
	case "not-found":
		return "○"
	case "error":
		return "✗"
	case "external":
		return "→"
	case "partial":
		return "◐"
	default:
		return "○"
	}
}

// renderBacklinksView renders grouped cached relations for the viewport.
func renderBacklinksView(items []graphListItem, selectedIdx, width int) string {
	var b strings.Builder
	b.WriteString("\n  Relations\n\n")

	if len(items) == 0 {
		b.WriteString("  No relations found.\n  Ordinary reads and graph crawls populate this view.\n")
		b.WriteString("\n  [d] links  [t] topology  [ / ] pages  [Esc] close  [q] quit\n")
		return b.String()
	}

	for i, item := range items {
		label := item.title
		if label == "" {
			label = item.url
		}
		icon := statusIcon(item.status)

		cursor := "  "
		if i == selectedIdx {
			cursor = graphCursor
		}

		line := fmt.Sprintf("%s%s %s%s", cursor, icon, label, item.observation.Annotation())
		if width > 5 {
			line = truncateCells(hiddentext.Reveal(line), width-2)
		}
		b.WriteString(line)
		b.WriteByte('\n')
		for j := range item.edges {
			edge := &item.edges[j]
			direction := "outgoing"
			if edge.Edge.From == item.url {
				direction = "incoming"
			}
			relation := edge.Edge.Rel
			if relation == "" {
				relation = "link"
			}
			source := edge.Edge.From
			if edge.Edge.Anchor != "" {
				source += "#" + edge.Edge.Anchor
			}
			detail := fmt.Sprintf("      %s [%s] source %s%s", direction, relation, source, edge.Source.Observation.Annotation())
			if width > 7 {
				detail = truncateCells(hiddentext.Reveal(detail), width-2)
			}
			b.WriteString(detail)
			b.WriteByte('\n')
		}
		if item.omitted > 0 {
			fmt.Fprintf(&b, "      +%d more edges\n", item.omitted)
		}
	}

	b.WriteString("\n  [Enter] navigate  [d] links  [t] topology  [ / ] pages  [Esc] close  [q] quit\n")
	return b.String()
}

// renderTopologyView renders all explored nodes sorted by importance.
func renderTopologyView(items []graphListItem, selectedIdx, width int) string {
	var b strings.Builder
	b.WriteString("\n  Topology (all explored nodes)\n\n")

	if len(items) == 0 {
		b.WriteString("  No nodes in graph store.\n  Navigate to a document and press 'd' to crawl its links.\n")
		b.WriteString("\n  [d] links  [r] backlinks  [Esc] close  [q] quit\n")
		return b.String()
	}

	for i, item := range items {
		label := item.title
		if label == "" {
			label = item.url
		}
		icon := statusIcon(item.status)

		density := ""
		if item.backlinks > 0 {
			density = fmt.Sprintf(" [%d←]", item.backlinks)
		}

		cursor := "  "
		if i == selectedIdx {
			cursor = graphCursor
		}

		line := fmt.Sprintf("%s%s %s%s%s", cursor, icon, label, density, item.observation.Annotation())
		if width > 5 {
			line = truncateCells(hiddentext.Reveal(line), width-2)
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}

	b.WriteString("\n  [Enter] navigate  [d] links  [r] backlinks  [Esc] close  [q] quit\n")
	return b.String()
}

func (m *model) closeGraph() {
	m.cancelCrawl()
	m.viewMode = viewDocument
	m.graphData, m.graphNodes = nil, nil
	m.graphPageCursor, m.graphPageNext, m.graphWarning = "", "", ""
	m.graphPageBack, m.graphPageTotal, m.graphIdx = nil, 0, 0
}

func (m *model) selectedGraphURL() string {
	if m.graphIdx >= 0 && m.graphIdx < len(m.graphNodes) {
		return m.graphNodes[m.graphIdx].url
	}
	return ""
}

func (m *model) selectGraphURL(url string) {
	m.graphIdx = 0
	for i := range m.graphNodes {
		if m.graphNodes[i].url == url {
			m.graphIdx = i
			return
		}
	}
}

func (m model) handleGraphKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m.quit()
	case "esc", "d":
		if msg.String() == "d" && m.graphSubView != subViewLinks {
			return m.handleGraphToggle()
		}
		m.closeGraph()
		if m.histIdx >= 0 {
			m.reshow()
		} else if m.ready {
			m.viewport.SetContent("\n  No document loaded.\n  Use the address bar to load a document.\n")
		}
		return m, nil
	case "r":
		return m.handleRelationsToggle()
	case "t":
		m.graphSubView = subViewTopology
		m.graphPageBack = nil
		m.graphNodes = topologyList(m.graphStore)
		m.graphIdx = 0
		m.showGraph()
		return m, nil
	case "]", "[":
		return m.handleRelationsPageKey(msg.String())
	case "j", "down":
		if m.graphIdx < len(m.graphNodes)-1 {
			m.graphIdx++
			m.showGraph()
		}
		return m, nil
	case "k", "up":
		if m.graphIdx > 0 {
			m.graphIdx--
			m.showGraph()
		}
		return m, nil
	case "enter":
		if target := m.selectedGraphURL(); target != "" {
			m.closeGraph()
			if isExternalURL(target) && m.histIdx >= 0 {
				m.reshow()
				if m.err != nil {
					return m, nil
				}
			}
			return m.followLink(target)
		}
		return m, nil
	}
	return m, nil
}

func (m model) handleRelationsPageKey(key string) (tea.Model, tea.Cmd) {
	if m.graphSubView != subViewBacklinks {
		return m, nil
	}
	if key == "]" && m.graphPageNext != "" {
		current, next := m.graphPageCursor, m.graphPageNext
		if err := m.loadRelationsPage(links.CanonicalURL(m.currentURL), next); err != nil {
			m.graphWarning = "query relations: " + err.Error()
		} else {
			m.graphPageBack = append(m.graphPageBack, current)
		}
	}
	if key == "[" && len(m.graphPageBack) > 0 {
		last := len(m.graphPageBack) - 1
		previous := m.graphPageBack[last]
		if err := m.loadRelationsPage(links.CanonicalURL(m.currentURL), previous); err != nil {
			m.graphWarning = "query relations: " + err.Error()
		} else {
			m.graphPageBack = m.graphPageBack[:last]
		}
	}
	m.showGraph()
	return m, nil
}

func (m *model) showGraph() {
	if !m.ready {
		return
	}
	view := m.renderCurrentGraphSubView()
	m.viewport.SetContent(view)
	m.viewport.SetXOffset(0)
	if m.graphIdx == 0 {
		m.viewport.GotoTop()
	}
	if pos := strings.LastIndex(view, "\n"+graphCursor); pos >= 0 {
		row := strings.Count(view[:pos+1], "\n")
		offset := min(m.viewport.YOffset(), row)
		m.viewport.SetYOffset(max(offset, row-m.viewport.Height()+1))
	}
}

func (m model) renderCurrentGraphSubView() string {
	if m.crawling && len(m.graphNodes) == 0 && m.graphSubView == subViewLinks {
		return "\n  Crawling document links..."
	}
	prefix := ""
	if m.graphData != nil && m.graphData.Outcome != nil {
		prefix = m.graphData.Outcome.Summary() + "\n"
	}
	if m.graphWarning != "" {
		prefix += "warning: " + m.graphWarning + "\n"
	}
	view := ""
	switch m.graphSubView {
	case subViewBacklinks:
		prefix += fmt.Sprintf("relations: %d documents\n", m.graphPageTotal)
		view = renderBacklinksView(m.graphNodes, m.graphIdx, m.width)
	case subViewTopology:
		view = renderTopologyView(m.graphNodes, m.graphIdx, m.width)
	default:
		view = renderGraphView(m.graphNodes, m.graphIdx, m.width)
	}
	return hiddentext.Reveal(prefix + view)
}
