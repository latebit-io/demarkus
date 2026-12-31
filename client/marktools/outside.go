package marktools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/lookuptable"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
)

const (
	outsideRows = 3
	// outsideReach leaves room for rows under the scope, dropped here.
	outsideReach = 50
	// outsideWait keeps a stalled extra search from holding an answer.
	outsideWait = 5 * time.Second
)

// ShowOutside makes a scoped Lookup add rows outside it.
func (t *Tools) ShowOutside() { t.showOutside = true }

// outside skips filters and "*", which name no subject.
func (t *Tools) outside(ctx context.Context, scoped fetch.LookupRequest, verbose bool) string {
	dir := strings.TrimRight(scoped.Scope, "/") + "/"
	if !t.showOutside || dir == "/" || scoped.Filter != "" || strings.TrimSpace(scoped.Query) == "*" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, outsideWait)
	defer cancel()
	whole := scoped
	whole.Scope, whole.Limit = "/", outsideReach
	result, err := t.backend.Lookup(ctx, whole)
	columns, ok := lookuptable.HeaderOf(result.Response.Body)
	var why string
	switch {
	case err != nil:
		why = t.errText(SiteLookup, scoped.Host, err)
	case result.Response.Status != protocol.StatusOK:
		why = result.Response.Refusal()
	case !ok:
		why = "the answer has no table"
	}
	if why != "" {
		return mcpfmt.Note(fmt.Sprintf("the store outside %s was not searched: %s", dir, why))
	}
	rows := rowsOutside(result.Response.Body, dir)
	if rows == "" {
		return ""
	}
	if !verbose {
		rows = mcpfmt.CapTableTags(rows)
	}
	return fmt.Sprintf("\nBest matches outside %s:\n\n%s%s", render.Escape(dir), render.LookupHeader(columns), rows)
}

// rowsOutside keeps a table's first outsideRows rows not under dir.
func rowsOutside(body, dir string) string {
	var kept strings.Builder
	left := outsideRows
	for line := range strings.Lines(body) {
		cells, ok := lookuptable.SplitRow(line)
		if !ok || !lookuptable.IsDataRow(cells) {
			continue
		}
		if path, _ := lookuptable.SplitLocation(cells[0]); strings.HasPrefix(path, dir) {
			continue
		}
		kept.WriteString(line)
		left--
		if left == 0 {
			break
		}
	}
	return kept.String()
}
