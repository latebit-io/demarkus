package marktools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/lookuptable"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/layout"
	"github.com/latebit-io/demarkus/protocol/render"
)

const (
	outsideRows     = 3
	outsideLimit    = 50
	partialRowLimit = 10
	outsideWait     = time.Second
)

var errOutsideLate = fmt.Errorf("no answer %v after the directory's own", outsideWait)

// ShowOutside makes a project Lookup add rows outside it.
func (t *Tools) ShowOutside() { t.showOutside = true }

func (t *Tools) startOutside(ctx context.Context, scoped fetch.LookupRequest, verbose bool) (finish func(answered bool) string) {
	dir, isProject := projectDir(scoped.Scope)
	if !t.showOutside || !isProject || scoped.Filter != "" || strings.TrimSpace(scoped.Query) == "*" {
		return func(bool) string { return "" }
	}
	ctx, cancel := context.WithCancelCause(ctx)
	found := make(chan string, 1)
	go func() { found <- t.outside(ctx, scoped, dir, verbose) }()
	return func(answered bool) string {
		defer cancel(nil)
		if !answered {
			cancel(nil)
			<-found
			return ""
		}
		late := time.AfterFunc(outsideWait, func() { cancel(errOutsideLate) })
		defer late.Stop()
		return <-found
	}
}

func projectDir(scope string) (dir string, ok bool) {
	name := strings.Trim(path.Clean("/"+scope), "/")
	dir = "/" + name + "/"
	usual := layout.Default()
	inProject := strings.Contains(name, "/") || layout.IsADRDir(dir) || usual.JournalDir(dir) || dir == "/"+usual.Plans
	return dir, name != "" && !inProject
}

func (t *Tools) outside(ctx context.Context, scoped fetch.LookupRequest, dir string, verbose bool) string {
	whole := scoped
	whole.Scope, whole.Limit = "/", outsideLimit
	result, err := t.backend.Lookup(ctx, whole)
	shown := render.Escape(dir)
	notSearched := func(why string) string {
		return mcpfmt.Note(fmt.Sprintf("the store outside %s was not searched: %s", shown, why))
	}
	if err != nil {
		if errors.Is(context.Cause(ctx), errOutsideLate) {
			err = errOutsideLate
		}
		return notSearched(t.errText(SiteLookup, scoped.Host, err))
	}
	if result.Response.Status != protocol.StatusOK {
		return notSearched(result.Response.Refusal())
	}
	columns, ok := lookuptable.HeaderOf(result.Response.Body)
	if !ok {
		return notSearched("the answer has no table")
	}
	allTerms, err := fetch.AllTerms(result.Response, math.MaxInt)
	if err != nil {
		return notSearched(err.Error())
	}
	found := rowsOutside(result.Response.Body, dir, allTerms)
	var out strings.Builder
	if found.kept > 0 {
		rows := found.rows
		if !verbose {
			rows = mcpfmt.CapTableTags(rows)
		}
		fmt.Fprintf(&out, "\nBest matches outside %s:\n\n%s%s", shown, render.LookupHeader(columns), rows)
	}
	switch found.full {
	case found.kept:
	case 0:
		out.WriteString(mcpfmt.Note(fmt.Sprintf("every row outside %s matches only some terms", shown)))
	default:
		out.WriteString(mcpfmt.Note(fmt.Sprintf("outside %s, rows after the first %d match only some terms", shown, found.full)))
	}
	limit := outsideLimit
	if result.Response.Metadata["match"] == protocol.MatchBody && allTerms < partialRowLimit {
		limit = partialRowLimit
	}
	if found.kept < outsideRows && found.seen >= limit {
		out.WriteString(mcpfmt.Note(fmt.Sprintf("matches outside %s may be missing: its own rows filled that search; use other words or search another directory", shown)))
	}
	return out.String()
}

type outsideFound struct {
	rows             string
	seen, kept, full int
}

func rowsOutside(body, dir string, allTerms int) outsideFound {
	var found outsideFound
	var rows strings.Builder
	for line := range strings.Lines(body) {
		cells, ok := lookuptable.SplitRow(line)
		if !ok || !lookuptable.IsDataRow(cells) {
			continue
		}
		found.seen++
		if docPath, _ := lookuptable.SplitLocation(cells[0]); strings.HasPrefix(docPath, dir) {
			continue
		}
		rows.WriteString(line)
		found.kept++
		if found.seen <= allTerms {
			found.full++
		}
		if found.kept == outsideRows {
			break
		}
	}
	found.rows = rows.String()
	return found
}
