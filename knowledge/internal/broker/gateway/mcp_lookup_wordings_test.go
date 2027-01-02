package gateway

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/core"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
	"github.com/mark3labs/mcp-go/mcp"
)

func askWordings(t *testing.T, worlds []string, args map[string]any, lookup func(world, query string) (fetch.Result, error)) (res *mcp.CallToolResult, logs string) {
	t.Helper()
	cfg := mcpTestConfig()
	for _, world := range worlds {
		cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: world, Namespace: world})
	}
	g := newGatewayWithDispatcher(t, cfg, &fakeDispatcher{LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
		return lookup(r.Host, r.Query)
	}})
	captured := captureLogs(g)
	res, err := g.handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", args))
	if err != nil {
		t.Fatal(err)
	}
	return res, captured.String()
}

func rowPaths(text string) []string {
	var paths []string
	for line := range strings.Lines(text) {
		if rest, ok := strings.CutPrefix(line, "| mark://"); ok {
			path, _, _ := strings.Cut(rest, " ")
			paths = append(paths, path)
		}
	}
	return paths
}

func TestLookupWordingsMergeAcrossWorlds(t *testing.T) {
	gate := render.LookupRow{Path: "/gate_times.md", Anchor: "night", Title: "Gate", Snippet: "the gate shuts at ten"}
	res, logs := askWordings(t, []string{"team-b"}, map[string]any{"query": "opening hours", "wordings": []any{"gate shuts"}, "match": "body", "limit": float64(2)},
		func(world, query string) (fetch.Result, error) {
			switch {
			case world == "team-a":
				return fetchtest.PartialLookup(query, "/", 0, render.LookupRow{Path: "/office.md", Anchor: query[:4], Title: "Office"}), nil
			case query == "gate shuts":
				return bodyLookupResult(gate), nil
			default:
				return fetchtest.PartialLookup(query, "/", 0, render.LookupRow{Path: "/rota.md", Title: "Rota"}, gate), nil
			}
		})
	text := toolResultText(t, res)
	if got, want := rowPaths(text), []string{"team-a/office.md#open", `team-b/gate\_times.md#night`}; res.IsError || !slices.Equal(got, want) {
		t.Errorf("rows = %q, want %q\n%s", got, want, text)
	}
	if want := "note: merged from 2 wordings; rows matching only some terms: 1\n"; !strings.Contains(text, want) || strings.Contains(text, "rows after the first") {
		t.Errorf("answer lacks %q:\n%s", want, text)
	}
	if want := `"worlds":2,"found":true,"partial":false,"wordings":2`; strings.Count(logs, `"msg":"lookup outcome"`) != 1 || !strings.Contains(logs, want) {
		t.Errorf("logs lack one %s:\n%s", want, logs)
	}
}

func TestLookupWordingsNameFailures(t *testing.T) {
	args := map[string]any{"query": "opening hours", "wordings": []any{"gate shuts"}, "match": "body"}
	row := bodyLookupResult(render.LookupRow{Path: "/a.md", Title: "A"})
	down := errors.New("dial timeout")
	for name, tt := range map[string]struct {
		lookup func(world, query string) (fetch.Result, error)
		want   []string
		absent string
	}{
		"a refused wording fails no world": {func(_, query string) (fetch.Result, error) {
			if query == "gate shuts" {
				return fetchtest.Refused(protocol.StatusBadRequest, "too many terms"), nil
			}
			return row, nil
		}, []string{"status: partial", "succeeded: 2", "failed: 0", "matches: 2", "merged from 1 of 2 wordings", `note: no answer for "gate shuts" in team-a, team-b: status bad-request: `}, "## World failures"},
		"a world down for the query alone": {func(world, query string) (fetch.Result, error) {
			if world == "team-b" && query == "opening hours" {
				return fetch.Result{}, down
			}
			return row, nil
		}, []string{"status: partial", "failed: 0", "matches: 2", "merged from 2 wordings", `note: no answer for "opening hours" in team-b: dial timeout; `}, "## World failures"},
		"a world down for every wording": {func(world, query string) (fetch.Result, error) {
			if world == "team-b" {
				return fetch.Result{}, errors.New(query + " timeout")
			}
			return row, nil
		}, []string{"status: partial", "succeeded: 1", "failed: 1", "matches: 1", "| team-b | opening hours timeout; gate shuts timeout |"}, "no answer for"},
		"the query down everywhere, the wording empty": {func(_, query string) (fetch.Result, error) {
			if query == "opening hours" {
				return fetch.Result{}, down
			}
			return bodyLookupResult(), nil
		}, []string{"status: partial", "matches: 0", `no answer for "opening hours" in team-a, team-b: dial timeout`}, "## World failures"},
	} {
		res, logs := askWordings(t, []string{"team-b"}, args, tt.lookup)
		text := toolResultText(t, res)
		for _, want := range tt.want {
			if res.IsError || !strings.Contains(text, want) {
				t.Errorf("%s: answer lacks %q:\n%s", name, want, text)
			}
		}
		if strings.Contains(text, tt.absent) || strings.Contains(logs, "lookup outcome") {
			t.Errorf("%s: unexpected %q or an outcome logged:\n%s\n%s", name, tt.absent, text, logs)
		}
	}
	res, _ := askWordings(t, nil, args, func(string, string) (fetch.Result, error) { return fetch.Result{}, down })
	if got := toolResultText(t, res); !res.IsError || got != "lookup failed in all worlds: team-a: dial timeout" {
		t.Errorf("every wording failed = %s", got)
	}
}

func TestLookupWordingsUniteWorldNotes(t *testing.T) {
	row := render.LookupRow{Path: "/a.md", Title: "A"}
	full := func(l render.Lookup) (fetch.Result, error) {
		l.Query, l.Scope, l.Match, l.Total = "q", "/docs/", protocol.MatchBody, 1
		return fetch.Result{Response: l.Response([]render.LookupRow{row})}, nil
	}
	res, _ := askWordings(t, []string{"team-b", "team-c", "team-d", "team-e"}, map[string]any{"url": "/docs/", "query": "opening hours", "wordings": []any{"gate shuts"}, "match": "body", "filter": "based-on=/s.md,links-to=/x.md"},
		func(world, query string) (fetch.Result, error) {
			if query == "opening hours" {
				return full(render.Lookup{Pins: true, Links: true, AllTerms: 1, Unmatched: []string{"opening"}})
			}
			switch world {
			case "team-b":
				return fetchtest.Lookup(query, "/docs/", protocol.MatchCatalog, row), nil
			case "team-c":
				return full(render.Lookup{Links: true, AllTerms: 1, Unmatched: []string{"gate"}})
			case "team-d":
				return full(render.Lookup{Pins: true, AllTerms: 1, Unmatched: []string{"gate"}})
			case "team-e":
				return fetchtest.Refused(protocol.StatusNotFound, "/docs/ not found"), nil
			}
			return full(render.Lookup{Pins: true, Links: true, AllTerms: 1, Unmatched: []string{"gate"}})
		})
	text := toolResultText(t, res)
	for _, want := range []string{
		"answered from the catalog (no body match): team-b;", mcpfmt.PinsMissingNote + ": team-b, team-c\n", mcpfmt.LinksMissingNote + ": team-b, team-d\n",
		"no /docs/ in: team-e\n", "matched nothing",
	} {
		if res.IsError || !strings.Contains(text, want) {
			t.Errorf("answer lacks %q:\n%s", want, text)
		}
	}
}

func TestLookupWordingsJudgeRowsAndWords(t *testing.T) {
	gate, both := render.LookupRow{Path: "/gate.md", Title: "Gate shuts"}, render.LookupRow{Path: "/both.md", Title: "B"}
	hours, other := render.LookupRow{Path: "/hours.md", Title: "H"}, render.LookupRow{Path: "/other.md", Title: "O"}
	alpha, beta := render.LookupRow{Path: "/long.md", Title: "Long › Alpha"}, render.LookupRow{Path: "/long.md", Title: "Long › Beta"}
	unmatched := func(query, word string) fetch.Result {
		l := render.Lookup{Query: query, Scope: "/", Match: protocol.MatchBody, Unmatched: []string{word}}
		return fetch.Result{Response: l.Response(nil)}
	}
	for name, tt := range map[string]struct {
		query, wording fetch.Result
		note           string
		rows           []string
	}{
		"a catalog row holds every word of its wording": {
			unmatched("opening hours", "opening"), fetchtest.Lookup("gate shuts", "/", protocol.MatchCatalog, gate),
			"\nnote: merged from 2 wordings\n", []string{"team-a/gate.md"},
		},
		"the query's full match leads": {
			bodyLookupResult(hours, both), bodyLookupResult(both),
			"\nnote: merged from 2 wordings\n", []string{"team-a/hours.md", "team-a/both.md"},
		},
		"each query's unmatched words are named": {
			unmatched("opening hours", "opening"), unmatched("gate shuts", "gate"),
			render.UnmatchedNote([]string{"opening", "gate"}), nil,
		},
		"full in any answer is full": {
			fetchtest.PartialLookup("opening hours", "/", 0, gate), bodyLookupResult(other, gate),
			"\nnote: merged from 2 wordings\n", []string{"team-a/gate.md", "team-a/other.md"},
		},
		"sections without an anchor stay apart": {
			bodyLookupResult(alpha, beta), bodyLookupResult(beta),
			"\nnote: merged from 2 wordings\n", []string{"team-a/long.md", "team-a/long.md"},
		},
	} {
		res, _ := askWordings(t, nil, map[string]any{"query": "opening hours", "wordings": []any{"gate shuts"}, "match": "body"}, func(_, query string) (fetch.Result, error) {
			if query == "gate shuts" {
				return tt.wording, nil
			}
			return tt.query, nil
		})
		if text := toolResultText(t, res); res.IsError || !strings.Contains(text, tt.note) || !slices.Equal(rowPaths(text), tt.rows) {
			t.Errorf("%s: want rows %q and %q:\n%s", name, tt.rows, tt.note, text)
		}
	}
}

func TestLookupWordingsAskTenRowsAndLeadOnlyBodyMatches(t *testing.T) {
	var mu sync.Mutex
	limits := make(map[int]bool)
	cfg := mcpTestConfig()
	g := newGatewayWithDispatcher(t, cfg, &fakeDispatcher{LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
		mu.Lock()
		limits[r.Limit] = true
		mu.Unlock()
		both := render.LookupRow{Path: "/both.md", Title: "opening hours gate shuts"}
		if r.Query == "gate shuts" {
			return lookupResult(both), nil
		}
		return lookupResult(render.LookupRow{Path: "/hours.md", Title: "opening hours"}, both), nil
	}})
	res, err := g.handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "opening hours", "wordings": []any{"gate shuts"}, "limit": float64(2)}))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := rowPaths(toolResultText(t, res)), []string{"team-a/both.md", "team-a/hours.md"}; !slices.Equal(got, want) {
		t.Errorf("catalog rows = %q, want %q", got, want)
	}
	if len(limits) != 1 || !limits[10] {
		t.Errorf("asked for %v rows per wording, want 10", limits)
	}
}

func TestLookupWordingsCanceledNamesEveryWorld(t *testing.T) {
	ctx, cancel := context.WithCancel(withAliceClaims(t.Context()))
	defer cancel()
	g := newGatewayWithDispatcher(t, mcpTestConfig(), &fakeDispatcher{LookupFn: func(ctx context.Context, _ fetch.LookupRequest) (fetch.Result, error) {
		cancel()
		<-ctx.Done()
		return fetch.Result{}, ctx.Err()
	}})
	worlds := []core.WorldConfig{{Name: "team-a"}, {Name: "team-b"}}
	for i, results := range g.lookupAllWorlds(ctx, worlds, fetch.LookupRequest{}, []string{"opening hours", "gate shuts", "closing time"}) {
		if len(results) != len(worlds) {
			t.Errorf("wording %d reports %d worlds, want %d", i+1, len(results), len(worlds))
		}
	}
}

func TestLookupWordingsBudget(t *testing.T) {
	long := "# Handbook\n\n## Access\n\nthe gate shuts at ten\n\n## Rest\n\n" + strings.Repeat("filler text\n", 1200)
	var fetched []string
	g := newGatewayWithDispatcher(t, mcpTestConfig(), &fakeDispatcher{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			if r.Query == "gate shuts" {
				return fetchtest.PartialLookup(r.Query, "/", 0, render.LookupRow{Path: "/some.md", Title: "S"}), nil
			}
			return bodyLookupResult(render.LookupRow{Path: "/handbook.md", Title: "Handbook"}), nil
		},
		FetchFn: func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
			fetched = append(fetched, r.Path)
			body := "# T\n\ntext\n"
			if r.Path == "/handbook.md" {
				body = long
			}
			return fetchtest.Head(body, 1, map[string]string{"rel-supersedes": "/old.md"}), nil
		},
	})
	res, err := g.handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "opening hours", "wordings": []any{"gate shuts"}, "match": "body", "budget": float64(1500)}))
	if err != nil {
		t.Fatal(err)
	}
	if want, text := ">>> mark://team-a/handbook.md/v1#access\n\n## Access", toolResultText(t, res); res.IsError || !strings.Contains(text, want) || !slices.Equal(fetched, []string{"/handbook.md", "/some.md", "/old.md"}) {
		t.Errorf("fetched %q, want both rows then the related document, and %q in:\n%s", fetched, want, text)
	}
}

func TestLookupWordingsNameClosestUnshown(t *testing.T) {
	answer := func(shown, closest string) fetch.Result {
		l := render.Lookup{Query: "q", Scope: "/", Match: protocol.MatchBody, LeftOut: 5, Closest: []protocol.NearMiss{{Terms: 1, Path: closest, Anchor: "s"}}}
		return fetch.Result{Response: l.Response([]render.LookupRow{{Path: shown, Title: "T"}})}
	}
	for limit, want := range map[int][]string{1: {"mark://team-a/a\\_b.md#s", "mark://team-a/c.md#s"}, 2: {"mark://team-a/c.md#s"}} {
		res, _ := askWordings(t, nil, map[string]any{"query": "opening hours", "wordings": []any{"gate shuts"}, "match": "body", "limit": float64(limit)}, func(_, query string) (fetch.Result, error) {
			if query == "gate shuts" {
				return answer("/a_b.md", "/c.md"), nil
			}
			return answer("/d.md", "/a_b.md"), nil
		})
		if text := toolResultText(t, res); !strings.Contains(text, render.LeftOutNote(5, want)) {
			t.Errorf("limit %d: want the documents without a row named, %q:\n%s", limit, want, text)
		}
	}
}

func TestLookupWordingsShareTheFanoutBound(t *testing.T) {
	worlds := []string{"team-b", "team-c", "team-d", "team-e", "team-f", "team-g"}
	var running, peak atomic.Int32
	var mu sync.Mutex
	asked := make(map[string]int)
	res, _ := askWordings(t, worlds, map[string]any{"query": "one thing", "wordings": []any{"two things", "three things", "four things"}}, func(_, query string) (fetch.Result, error) {
		now := running.Add(1)
		defer running.Add(-1)
		for old := peak.Load(); now > old && !peak.CompareAndSwap(old, now); old = peak.Load() {
		}
		mu.Lock()
		asked[query]++
		mu.Unlock()
		time.Sleep(time.Millisecond)
		return lookupResult(), nil
	})
	if res.IsError || peak.Load() > lookupAllWorkers {
		t.Errorf("peak %d lookups at once, want at most %d", peak.Load(), lookupAllWorkers)
	}
	for _, query := range []string{"one thing", "two things", "three things", "four things"} {
		if asked[query] != len(worlds)+1 {
			t.Errorf("%q asked %d times, want once per world", query, asked[query])
		}
	}
}

func TestLookupWordingsCountAWordingFailingTwoWaysOnce(t *testing.T) {
	res, _ := askWordings(t, []string{"team-b"}, map[string]any{"query": "opening hours", "wordings": []any{"gate shuts"}, "verbose": true}, func(world, query string) (fetch.Result, error) {
		if query == "gate shuts" {
			return fetch.Result{}, errors.New("dial " + world)
		}
		return lookupResult(), nil
	})
	if text := toolResultText(t, res); res.IsError || !strings.Contains(text, "wordings-failed: 1\n") {
		t.Errorf("want one failed wording:\n%s", text)
	}
}

func TestLookupWordingsInOneWorldLogOnlyCompleteAnswers(t *testing.T) {
	args := map[string]any{"url": "mark://team-a/", "query": "opening hours", "wordings": []any{"gate shuts"}}
	for failing, want := range map[string]bool{"": true, "gate shuts": false} {
		res, logs := askWordings(t, nil, args, func(_, query string) (fetch.Result, error) {
			if query == failing {
				return fetch.Result{}, errors.New("dial timeout")
			}
			return lookupResult(render.LookupRow{Path: "/a.md", Title: "A"}), nil
		})
		if logged := strings.Contains(logs, `"world":"team-a","found":true,"partial":false,"wordings":2`); res.IsError || logged != want || strings.Contains(logs, "lookup outcome") != want {
			t.Errorf("failing %q: logged = %v, want %v:\n%s", failing, logged, want, logs)
		}
	}
}
