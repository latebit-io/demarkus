package gateway

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/brokertest"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/core"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/layout"
	"github.com/latebit-io/demarkus/protocol/memtest"
	"github.com/latebit-io/demarkus/protocol/publishpolicy"
	"github.com/mark3labs/mcp-go/mcp"
)

func rulePage(version int, agent string) fetch.Result {
	return fetchtest.Head("# Rules", version, map[string]string{protocol.MetaAgent: agent})
}

func configWithTeams(teams int) *core.Config {
	cfg := hubBrandingConfig()
	for i := range teams {
		name := fmt.Sprintf("team-%d", i)
		cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: name, Profile: core.ProfileKnowledge, Namespace: name, Local: true})
	}
	return cfg
}

func instructionsOf(ctx context.Context, g *Gateway) string {
	return g.nameRulePages(ctx, g.profile.Instructions)
}

func TestInstructionsNameOnlyWrittenRulePages(t *testing.T) {
	const policy = publishpolicy.DocumentPath
	seed := rulePage(1, publishpolicy.SeedAgent)
	const other = "team-0"
	for name, tc := range map[string]struct {
		pages map[string]fetch.Result
		want  string
	}{
		"seeded and missing": {map[string]fetch.Result{"root" + policy: seed, other + policy: seed}, noRules},
		"floor written": {
			map[string]fetch.Result{"root" + policy: rulePage(1, ""), "root" + layout.DocumentPath: rulePage(3, ""), other + policy: seed},
			"First fetch with force=true mark://root" + policy + " and mark://root" + layout.DocumentPath + ".",
		},
		"seed edited": {map[string]fetch.Result{"root" + policy: rulePage(2, publishpolicy.SeedAgent)}, "First fetch with force=true mark://root" + policy + "."},
		"world written": {
			map[string]fetch.Result{"root" + policy: seed, other + policy: rulePage(1, "")},
			"First fetch with force=true the target world's own, if listed: mark://" + other + policy + ".",
		},
		"archived": {map[string]fetch.Result{"root" + policy: fetchtest.Archived()}, noRules},
		"refused":  {map[string]fetch.Result{"root" + policy: fetchtest.Refused(protocol.StatusServerError, "down")}, "First fetch with force=true mark://root" + policy + "."},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGatewayWithDispatcher(t, configWithTeams(1), &fakeDispatcher{Published: tc.pages})
			g.deps.Floor = "root"
			got := instructionsOf(t.Context(), g)
			if want := strings.Replace(knowledgeInstructions, readRules, tc.want, 1); got != want {
				t.Errorf("instructions:\n%s\nwant the sentence %q", got, tc.want)
			}
		})
	}
}

func TestInstructionsNameUnreadableRulePages(t *testing.T) {
	d := &fakeDispatcher{FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
		return fetch.Result{}, errors.New("world down")
	}}
	g := newGatewayWithDispatcher(t, hubBrandingConfig(), d)
	if got := instructionsOf(t.Context(), g); !strings.Contains(got, "mark://root"+publishpolicy.DocumentPath) {
		t.Errorf("an unreadable policy went unnamed:\n%s", got)
	}
}

func TestRulePagesReadOncePerInterval(t *testing.T) {
	d := &fakeDispatcher{Published: map[string]fetch.Result{}}
	f := newGatewayFixture(t, hubBrandingConfig(), &brokertest.FakeVerifier{Claims: brokertest.AliceClaims()}, KnowledgeProfile())
	g := f.gateway(d)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if got := instructionsOf(canceled, g); !strings.Contains(got, noRules) {
		t.Fatalf("a caller that left spoiled the shared answer:\n%s", got)
	}
	for _, call := range d.Calls().Fetch {
		if call.Host != "root" {
			t.Errorf("read reached %q, which takes no writes here", call.Host)
		}
	}
	reads := d.FetchCallCount()
	d.Lock()
	d.Published["root"+publishpolicy.DocumentPath] = rulePage(1, "")
	d.Unlock()
	if got := instructionsOf(t.Context(), g); !strings.Contains(got, noRules) || d.FetchCallCount() != reads {
		t.Errorf("reads = %d, want %d within the interval", d.FetchCallCount(), reads)
	}
	f.clock.Advance(rulePagesTTL + time.Second)
	if got := instructionsOf(t.Context(), g); strings.Contains(got, noRules) {
		t.Error("a policy written since went unnamed after the interval")
	}
}

func TestHandshakesCarryRulePages(t *testing.T) {
	t.Parallel()
	r := newWatchSystem(t).replica()
	versions := map[string]string{"discover": "", "initialize": mcp.ProtocolVersion20250618}
	expect := func(want string) {
		t.Helper()
		for name, version := range versions {
			if _, result := readerClient(t, r, "alice", version); !strings.Contains(result.Instructions, want) {
				t.Errorf("%s: want %q in\n%s", name, want, result.Instructions)
			}
		}
	}
	expect(noRules)
	ctx := protocol.WithGrant(t.Context(), protocol.Grant{Label: "test", Paths: []string{"/**"}})
	written, err := r.composite.Publish(ctx, fetch.WriteRequest{
		Host: watchWorld, Path: publishpolicy.DocumentPath, ExpectedVersion: 1, Body: "# Policy\n\nOur rules.\n\nstrictness: warn\n",
		Metadata: map[string]string{"tags": "category:governance", "importance": "1"},
	})
	if err != nil || !protocol.IsWriteSuccess(written.Response.Status) {
		t.Fatalf("publish policy: %v %+v", err, written.Response)
	}
	r.gateway.rules.mu.Lock()
	r.gateway.rules.until = time.Time{}
	r.gateway.rules.mu.Unlock()
	expect("the target world's own, if listed: mark://" + watchWorld + publishpolicy.DocumentPath + ".")
}

func TestMemoryHandshakeReadsNoRulePages(t *testing.T) {
	d := &fakeDispatcher{}
	cfg := brokertest.NewMemoryConfig()
	for i := range cfg.Worlds {
		cfg.Worlds[i].Local = true
	}
	g := newMemoryGateway(t, cfg, d)
	request := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"` + mcp.ProtocolVersion20250618 + `","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	resp, ok := g.mcpServer.HandleMessage(withAliceClaims(t.Context()), []byte(request)).(mcp.JSONRPCResponse)
	if !ok {
		t.Fatal("initialize was refused")
	}
	result, ok := resp.Result.(mcp.InitializeResult)
	if !ok {
		t.Fatalf("result is %T, want InitializeResult", resp.Result)
	}
	if result.Instructions != memoryInstructions || d.FetchCallCount() != 0 {
		t.Errorf("memory instructions changed, or %d reads", d.FetchCallCount())
	}
}

func TestTooManyWorldsReadNoRulePages(t *testing.T) {
	d := &fakeDispatcher{}
	g := newGatewayWithDispatcher(t, configWithTeams(maxRuleWorlds+1), d)
	if got := instructionsOf(t.Context(), g); got != knowledgeInstructions || d.FetchCallCount() != 0 {
		t.Errorf("reads = %d, want none and the general rule:\n%s", d.FetchCallCount(), got)
	}
}

func TestRulePagesKeepOnlyTheSentence(t *testing.T) {
	const pageSize = 256 << 10
	d := &fakeDispatcher{FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
		return fetchtest.Head(strings.Repeat("x", pageSize), 2, nil), nil
	}}
	f := newGatewayFixture(t, configWithTeams(maxRuleWorlds-1), &brokertest.FakeVerifier{Claims: brokertest.AliceClaims()}, KnowledgeProfile())
	g := f.gateway(d)
	refresh := func() {
		for range 3 {
			f.clock.Advance(rulePagesTTL + time.Second)
			instructionsOf(t.Context(), g)
		}
		d.FetchCalls = nil
	}
	refresh()
	growth := memtest.Retained(refresh)
	runtime.KeepAlive(g)
	if !strings.Contains(g.rules.line, "mark://team-0"+layout.DocumentPath) {
		t.Fatalf("pages went unread: %s", g.rules.line)
	}
	if growth > pageSize/2 {
		t.Errorf("refreshes retained %d bytes, a page has %d", growth, pageSize)
	}
}
