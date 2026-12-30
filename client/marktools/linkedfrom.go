package marktools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/client/memory/lookupexpand"
	"github.com/latebit-io/demarkus/protocol/provenance"
)

const (
	linkedFromLimit    = 100
	linkedFromWait     = time.Second
	maxLinkedFrom      = 3
	maxLinkedFromRels  = 3
	maxLinkedFromRel   = 32
	maxLinkedFromBytes = 160
)

type linkedFromAnswer struct {
	line string
	err  error
}

func (t *Tools) startLinkedFrom(ctx context.Context, target Target, written string) (wait func(time.Duration) linkedFromAnswer) {
	done := make(chan linkedFromAnswer, 1)
	detached := context.WithoutCancel(ctx)
	go func() { done <- t.linkedFrom(detached, target, written) }()
	return func(most time.Duration) linkedFromAnswer {
		ctx, cancel := context.WithTimeout(ctx, most)
		defer cancel()
		select {
		case answer := <-done:
			return answer
		case <-ctx.Done():
			return linkedFromAnswer{err: ctx.Err()}
		}
	}
}

func (t *Tools) linkedFrom(ctx context.Context, target Target, written string) linkedFromAnswer {
	doc := provenance.DocumentOf(strings.TrimRight(target.Path, "/"))
	listed, err := t.incoming(ctx, target.at(cmp.Or(doc, "/")), incomingQuery{by: "relates-to", limit: linkedFromLimit, wait: linkedFromWait})
	if err != nil {
		if !errors.Is(err, errNotListed) {
			t.warnf("list the relations to %s%s: %v", target.Host, doc, err)
		}
		return linkedFromAnswer{err: err}
	}
	prefix := listed.Authority
	if strings.HasPrefix(written, "mark://") {
		prefix = ""
	}
	return linkedFromAnswer{line: linkedFromLine(listed, prefix)}
}

func linkedFromLine(listed *graphstore.Incoming, prefix string) string {
	type source struct {
		name string
		rank int
	}
	var sources []source
	for i := range listed.Documents {
		doc := &listed.Documents[i]
		name, err := url.PathUnescape(strings.TrimPrefix(doc.URL, listed.Authority))
		var rels []string
		for _, link := range doc.Links {
			if link.Rel != "" && len(link.Rel) <= maxLinkedFromRel && !slices.Contains(rels, link.Rel) {
				rels = append(rels, link.Rel)
			}
		}
		if len(rels) == 0 || err != nil || len(name) > maxLinkedFromBytes {
			continue
		}
		slices.SortStableFunc(rels, func(a, b string) int { return cmp.Compare(lookupexpand.RelationRank(a), lookupexpand.RelationRank(b)) })
		shown := strings.Join(rels[:min(len(rels), maxLinkedFromRels)], ", ")
		sources = append(sources, source{strings.TrimPrefix(doc.URL, prefix) + " (" + shown + ")", lookupexpand.RelationRank(rels[0])})
	}
	slices.SortStableFunc(sources, func(a, b source) int { return cmp.Compare(a.rank, b.rank) })
	parts := make([]string, 0, maxLinkedFrom)
	for _, s := range sources[:min(len(sources), maxLinkedFrom)] {
		parts = append(parts, s.name)
	}
	line, rest := strings.Join(parts, ", "), listed.Total-len(parts)
	switch {
	case rest <= 0:
		return line
	case line == "":
		return fmt.Sprintf("%d in mark_explore", rest)
	}
	return fmt.Sprintf("%s; %d more in mark_explore", line, rest)
}

// Expander reads one budgeted lookup's documents, one at a time.
type Expander struct {
	tools  *Tools
	silent map[string]bool
	wait   time.Duration
}

// Expander starts one budgeted lookup's reads.
func (t *Tools) Expander() *Expander {
	return &Expander{tools: t, silent: make(map[string]bool), wait: linkedFromWait}
}

// Document reads location, waiting for relations while time is left.
func (x *Expander) Document(ctx context.Context, target Target, location string) (lookupexpand.Document, error) { //nolint:gocritic // target by value, like Resolve
	var linkedFrom func(time.Duration) linkedFromAnswer
	if x.wait > 0 && !x.silent[target.Host] {
		linkedFrom = x.tools.startLinkedFrom(ctx, target, location)
	}
	doc, err := fetchBody(x.tools.backend.Fetch(ctx, fetch.FetchRequest{Host: target.Host, Path: target.Path, Token: x.tools.readToken(ctx, target.Host)}))
	if err != nil || linkedFrom == nil {
		return doc, err
	}
	started := time.Now()
	answer := linkedFrom(x.wait)
	x.wait -= time.Since(started)
	doc.LinkedFrom = answer.line
	x.silent[target.Host] = errors.Is(answer.err, errNotListed) || errors.Is(answer.err, errRefused) || errors.Is(answer.err, context.DeadlineExceeded)
	return doc, nil
}
