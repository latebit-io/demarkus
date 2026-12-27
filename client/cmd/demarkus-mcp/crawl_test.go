package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
	"github.com/mark3labs/mcp-go/mcp"
)

func TestExploreCrawlPartialResults(t *testing.T) {
	for _, mode := range []string{"mid-fetch", "failed-peer"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started := make(chan struct{})
			sc := &stubClient{FetchFn: func(ctx context.Context, r fetch.FetchRequest) (fetch.Result, error) {
				if r.Path == "/root.md" {
					return fetch.Result{Response: protocol.Response{Status: "ok", Body: "[child](/child.md)"}}, nil
				}
				if r.Path == "/child.md" {
					return fetch.Result{Response: protocol.Response{Status: "ok", Body: "[grandchild](/grandchild.md)"}}, nil
				}
				if mode == "mid-fetch" {
					close(started)
					<-ctx.Done()
					return fetch.Result{}, ctx.Err()
				}
				return fetch.Result{}, errors.New("peer disconnected")
			}}
			h := &handler{client: sc, graphStore: graphstore.New()}
			done := make(chan struct{})
			var res *mcp.CallToolResult
			var err error
			go func() {
				res, err = h.markExplore(ctx, newCallToolRequest(map[string]any{"url": "mark://host/root.md", "depth": float64(2)}))
				close(done)
			}()
			if mode == "mid-fetch" {
				select {
				case <-started:
					cancel()
				case <-time.After(time.Second):
					t.Fatal("grandchild fetch did not start")
				}
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("handler did not finish")
			}
			if err != nil || res.IsError {
				t.Fatalf("partial graph discarded: %v, %+v", err, res)
			}
			text := res.Content[0].(mcp.TextContent).Text
			reason := "caller-cancelled"
			if mode == "failed-peer" {
				reason = "fetch-failure"
			}
			for _, want := range []string{"scope: neighborhood", "outcome: partial", reason} {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q: %s", want, text)
				}
			}
			if len(h.graphStore.Backlinks("mark://host/grandchild.md")) != 1 {
				t.Fatal("crawled edge not persisted")
			}
		})
	}
}

func TestExploreCrawlRefreshesSharedDirectory(t *testing.T) {
	const root = "mark://host/guide"
	store := emptyGraphStore(t)
	store.ObserveDocument(root, graph.FetchResult{
		Status: "ok", Directory: true, Body: "[Index](index-link.md)", Metadata: map[string]string{"version": "3"},
	})
	store.ObserveDocument(root, graph.FetchResult{
		Status: "ok", Directory: true, Body: "[Old](old.md)", Metadata: map[string]string{"entries": "1"},
	})
	sc := &stubClient{FetchFn: func(_ context.Context, req fetch.FetchRequest) (fetch.Result, error) {
		if req.Path == "/guide" {
			listing := render.ListResponse(req.Path, []render.ListEntry{{Name: "docs:new.md"}}, "")
			return fetch.Result{Response: listing}, nil
		}
		return fetch.Result{Response: protocol.Response{Status: "ok", Body: "# Child"}}, nil
	}}
	h := &handler{client: sc, graphStore: store}
	res, err := h.markExplore(t.Context(), newCallToolRequest(map[string]any{"url": root, "depth": float64(2)}))
	if err != nil || res.IsError {
		t.Fatalf("crawl: %v, %+v", err, res)
	}
	if len(store.Backlinks(root+"/docs:new.md")) != 1 {
		t.Fatalf("crawl missed child: %s", resultText(t, res))
	}
	res, err = h.markExplore(t.Context(), newCallToolRequest(map[string]any{"url": root, "direction": "outgoing"}))
	if err != nil || res.IsError || !strings.Contains(resultText(t, res), root+"/docs:new.md") {
		t.Fatalf("mark_explore: %v, %+v", err, res)
	}
	node := store.GetNode(root)
	if !node.Observation.GeneratedDirectory || node.Observation.Problem != "" || len(store.Backlinks(root+"/old.md")) != 0 || len(store.Backlinks(root+"/docs:new.md")) != 1 {
		t.Fatalf("stale directory: %+v\n%s", node, resultText(t, res))
	}
	if index, edges := store.LastIndexEdges(root); index.Revision != 3 || len(edges) != 1 || edges[0].To != root+"/index-link.md" {
		t.Fatalf("lost index evidence: %+v, %+v", index, edges)
	}
}

func TestExploreCrawlKeepsReadOrderDuringDirectoryProbe(t *testing.T) {
	const root = "mark://host/guide"
	store := emptyGraphStore(t)
	store.ObserveDocument(root, graph.FetchResult{Status: "ok", Directory: true, Metadata: map[string]string{"version": "3"}})
	sc := &stubClient{
		FetchFn: func(_ context.Context, req fetch.FetchRequest) (fetch.Result, error) {
			resp := protocol.Response{Status: "ok", Body: "# Child"}
			if req.Path == "/guide" {
				resp.Body = "[Previous](previous.md)"
				resp.Metadata = map[string]string{"version": "4"}
			}
			return fetch.Result{Response: resp}, nil
		},
		ListFn: func(_ context.Context, req fetch.ListRequest) (fetch.Result, error) {
			listing := render.ListResponse(req.Path, []render.ListEntry{{Name: "new.md"}}, "")
			if req.Path == "/guide/" {
				store.ObserveDocument(root, graph.FetchResult{Status: "ok", Body: listing.Body, Metadata: listing.Metadata, Directory: true})
			}
			return fetch.Result{Response: listing}, nil
		},
	}
	h := &handler{client: sc, graphStore: store}
	res, err := h.markExplore(t.Context(), newCallToolRequest(map[string]any{"url": root, "depth": float64(2)}))
	if err != nil || res.IsError {
		t.Fatalf("crawl: %v, %+v", err, res)
	}
	node := store.GetNode(root)
	if !node.Observation.GeneratedDirectory || node.Observation.HighestRevision != 4 || len(store.Backlinks(root+"/new.md")) != 1 || len(store.Backlinks(root+"/previous.md")) != 0 {
		t.Fatalf("delayed probe replaced newer listing: %+v", node)
	}
	if obs, edges := store.LastIndexEdges(root); obs.Revision != 4 || len(edges) != 1 || edges[0].To != root+"/previous.md" {
		t.Fatalf("lost index during concurrent listing: %+v %+v", obs, edges)
	}
}

func TestExploreKeepsSeededBacklinksWhenProbeFails(t *testing.T) {
	sc := &stubClient{
		FetchFn: func(_ context.Context, req fetch.FetchRequest) (fetch.Result, error) {
			if req.Path != "/b.md" {
				return fetch.Result{}, errors.New("peer unavailable")
			}
			return fetch.Result{Response: protocol.Response{Status: "ok", Body: "[Child](child.md)", Metadata: map[string]string{"version": "4"}}}, nil
		},
		ListFn: func(context.Context, fetch.ListRequest) (fetch.Result, error) {
			return fetch.Result{}, errors.New("LIST unavailable")
		},
		SeedFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{Status: "ok", Body: hubGraphBody()}}, nil
		},
	}
	h := &handler{client: exportOnlySeed{sc}, graphStore: emptyGraphStore(t)}
	res, err := h.markExplore(t.Context(), newCallToolRequest(map[string]any{"url": "mark://host/b.md"}))
	if err != nil || res.IsError {
		t.Fatalf("mark_explore: %v, %+v", err, res)
	}
	card := resultText(t, res)
	if !strings.Contains(card, "Page A") || !strings.Contains(card, "LIST unavailable") || len(h.graphStore.Backlinks("mark://host/child.md")) != 0 {
		t.Fatalf("invalid graph after failed directory probe: %s", card)
	}
}
