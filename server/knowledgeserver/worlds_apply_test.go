package knowledgeserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/server/blob"
	"github.com/latebit-io/demarkus/server/internal/knowledgeconfig"
	"github.com/latebit-io/demarkus/server/internal/peerhint"
	"github.com/latebit-io/demarkus/server/internal/quicserve"
	servertls "github.com/latebit-io/demarkus/server/internal/tls"
	"github.com/latebit-io/demarkus/server/internal/worldstore"
	"github.com/latebit-io/demarkus/server/knowledgeserver/bucketworlds"
	"github.com/quic-go/quic-go"
)

// gatedStores is the harness's bucket factory with a gate per world: an open
// of a gated world fails with its error, or parks until its channel closes
// or the open's context ends.
type gatedStores struct {
	h  *worldsTestHarness
	mu sync.Mutex
	// fail and park are keyed by world name.
	fail    map[string]error
	park    map[string]chan struct{}
	entered chan string
	opens   []string
}

func newGatedStores(h *worldsTestHarness) *gatedStores {
	return &gatedStores{h: h, fail: map[string]error{}, park: map[string]chan struct{}{}, entered: make(chan string, 16)}
}

func (g *gatedStores) set(world string, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err == nil {
		delete(g.fail, world)
		return
	}
	g.fail[world] = err
}

func (g *gatedStores) parkOpens(world string) chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	release := make(chan struct{})
	g.park[world] = release
	return release
}

func (g *gatedStores) opened() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.opens)
}

func (g *gatedStores) factory() worldstore.Factory {
	return bucketworlds.ForWorlds(func(ctx context.Context, world *knowledgeconfig.WorldConfig) (blob.Store, error) {
		g.mu.Lock()
		g.opens = append(g.opens, world.Name)
		err, release := g.fail[world.Name], g.park[world.Name]
		g.mu.Unlock()
		if release != nil {
			g.entered <- world.Name
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if err != nil {
			return nil, err
		}
		return g.h.memory(world.Name)
	})
}

// openGated opens a harness over fragment (resilient) or an inline world
// list (static) with gated stores.
func openGated(t *testing.T, worlds string, resilient bool) (*worldsTestHarness, *gatedStores) {
	t.Helper()
	h := newHarness(t.TempDir())
	stores := newGatedStores(h)
	section := "worlds:\n" + worlds
	if resilient {
		h.writeFragment(t, section)
		section = "worldsFile: worlds.yaml\n"
	}
	if err := h.open(t, section, stores.factory()); err != nil {
		t.Fatalf("open harness: %v", err)
	}
	return h, stores
}

var errStoreDown = errors.New("store unreachable")

// A replacement that fails to open must not take down the world it would
// have replaced: the live runtime keeps serving its config and its route.
func TestFailedReplacementKeepsTheLiveWorldServing(t *testing.T) {
	for _, resilient := range []bool{true, false} {
		tokens := writeTokens(t, t.TempDir(), "alice")
		h, stores := openGated(t, worldFragment("alice", testWorldID, tokens, true), resilient)
		live := h.runtime(t, "alice")
		var retired []string
		h.manager.beforeRetire = func(name string) { retired = append(retired, name) }

		stores.set("alice", errStoreDown)
		err := h.manager.apply(changedWorlds(h, "alice"))
		if resilient && err != nil {
			t.Fatalf("resilient apply: %v", err)
		}
		if !resilient && !errors.Is(err, errStoreDown) {
			t.Fatalf("static apply: err = %v, want the open failure", err)
		}
		if len(retired) != 0 || h.runtime(t, "alice") != live {
			t.Fatalf("resilient=%v: the live world was retired (%v) or swapped on a failed replacement", resilient, retired)
		}
		if !h.routes("alice.memory.svc.cluster.local") {
			t.Fatalf("resilient=%v: the world lost its route on a failed replacement", resilient)
		}

		// The store recovers; the replacement lands and only then the old one goes.
		stores.set("alice", nil)
		if resilient {
			h.manager.retryPending()
		} else if err := h.manager.apply(changedWorlds(h, "alice")); err != nil {
			t.Fatalf("apply after recovery: %v", err)
		}
		if h.runtime(t, "alice") == live || !slices.Equal(retired, []string{"alice"}) {
			t.Fatalf("resilient=%v: replacement did not take over after recovery (retired %v)", resilient, retired)
		}
		if got := h.world(t, "alice").Limits.MaxWatches; got != 512 {
			t.Fatalf("live config MaxWatches = %d, want the replacement's 512", got)
		}
	}
}

// changedWorlds is the harness's world set with name's watch cap lowered.
func changedWorlds(h *worldsTestHarness, name string) []knowledgeconfig.WorldConfig {
	worlds := slices.Clone(h.config.Worlds)
	for index := range worlds {
		if worlds[index].Name == name {
			worlds[index].Limits.MaxWatches = 512
		}
	}
	return worlds
}

// Worlds open outside the manager's lock: a store that hangs must not hold
// up peer hints, a drain or a count, and shutdown must end the open.
func TestSlowOpenDoesNotHoldTheManagerLockAndShutdownEndsIt(t *testing.T) {
	dir := t.TempDir()
	h, stores := openGated(t, worldFragment("alice", testWorldID, writeTokens(t, dir, "alice"), true), true)
	stores.parkOpens("bob")
	both := append(slices.Clone(h.config.Worlds), bobWorld(t, h, dir))

	applied := make(chan error, 1)
	go func() { applied <- h.manager.apply(both) }()
	<-stores.entered

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.manager.Hint(peerhint.Hint{WorldID: testWorldID, Sequence: 1})
		h.manager.Drain()
		if got := h.manager.WorldCount(); got != 1 {
			t.Errorf("WorldCount during a slow open = %d, want 1", got)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("hint, drain or count waited on a world that is still opening")
	}

	// Shutdown: the watch context ends, and with it the open.
	h.stop()
	select {
	case err := <-applied:
		if err != nil {
			t.Fatalf("apply after shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not end the pending open")
	}
}

// bobWorld is a second bucket world for the harness.
func bobWorld(t *testing.T, h *worldsTestHarness, tokensDir string) knowledgeconfig.WorldConfig {
	t.Helper()
	bob := *h.world(t, "alice")
	bob.Name, bob.Authorities = "bob", []string{"bob.memory.svc.cluster.local"}
	bob.Bucket.URL, bob.Bucket.WorldID = "gs://memory-bob", testWorldIDB
	bob.Auth.TokensFile = writeTokens(t, tokensDir, "bob")
	return bob
}

// A world already pending is the retry loop's: an apply that does not
// change it must not wait on its unreachable store again.
func TestApplyLeavesAnUnchangedPendingWorldToTheRetryLoop(t *testing.T) {
	dir := t.TempDir()
	h, stores := openGated(t, worldFragment("alice", testWorldID, writeTokens(t, dir, "alice"), true), true)
	stores.set("bob", errStoreDown)
	both := append(slices.Clone(h.config.Worlds), bobWorld(t, h, dir))
	if err := h.manager.apply(both); err != nil {
		t.Fatal(err)
	}
	before := len(stores.opened())
	if err := h.manager.apply(both); err != nil {
		t.Fatal(err)
	}
	if got := len(stores.opened()); got != before {
		t.Fatalf("an unchanged apply opened %d stores again; the pending world is the retry loop's", got-before)
	}
	stores.set("bob", nil)
	h.manager.retryPending()
	if !h.routes("bob.memory.svc.cluster.local") {
		t.Fatal("the retry loop did not bring the pending world up")
	}
}

// A world set applied after Close must not reopen worlds nobody will close.
func TestApplyAfterCloseIsRefused(t *testing.T) {
	h, stores := openGated(t, worldFragment("alice", testWorldID, writeTokens(t, t.TempDir(), "alice"), true), true)
	worlds := slices.Clone(h.config.Worlds)
	h.manager.Close()
	before := len(stores.opened())
	if err := h.manager.apply(worlds); !errors.Is(err, errManagerClosed) {
		t.Fatalf("apply after Close: err = %v, want errManagerClosed", err)
	}
	h.manager.retryPending()
	if got := len(stores.opened()); got != before || h.manager.WorldCount() != 0 {
		t.Fatalf("a closed manager opened %d stores and holds %d worlds", got-before, h.manager.WorldCount())
	}
}

// The broker's private worlds must be gated on every world set, not only at
// start: an ungated one is refused, and what is live under its name stays.
func TestRequireGateRefusesUngatedWorldsOnEveryApply(t *testing.T) {
	dir := t.TempDir()
	gated := worldFragment("alice", testWorldID, writeTokens(t, dir, "alice"), true) + "    gated: true\n"
	h, _ := openGated(t, gated, true)
	private := func(authority string) bool { return strings.HasSuffix(authority, ".memory.svc.cluster.local") }
	if err := h.manager.requireGate(private); err != nil {
		t.Fatalf("requireGate over gated worlds: %v", err)
	}
	live := h.runtime(t, "alice")

	// A reload ungates alice and adds an ungated bob.
	ungated := slices.Clone(h.config.Worlds)
	ungated[0].Gated = false
	ungated = append(ungated, bobWorld(t, h, dir))
	ungated[1].Gated = false
	if err := h.manager.apply(ungated); err != nil {
		t.Fatalf("resilient apply: %v", err)
	}
	if h.runtime(t, "alice") != live || !h.world(t, "alice").Gated {
		t.Fatal("an ungating reload replaced the gated runtime")
	}
	if h.routes("bob.memory.svc.cluster.local") {
		t.Fatal("an ungated private world was opened and routed")
	}

	// Gated, bob is admitted.
	ungated[1].Gated = true
	if err := h.manager.apply([]knowledgeconfig.WorldConfig{*h.world(t, "alice"), ungated[1]}); err != nil {
		t.Fatal(err)
	}
	if !h.routes("bob.memory.svc.cluster.local") {
		t.Fatal("the gated world was not opened")
	}
}

// Installing the rule over a world already served ungated is an error: the
// broker must not start beside a private world on the capability listener.
func TestRequireGateFailsOverALiveUngatedWorld(t *testing.T) {
	h, _ := openGated(t, worldFragment("alice", testWorldID, writeTokens(t, t.TempDir(), "alice"), true), false)
	err := h.manager.requireGate(func(string) bool { return true })
	if !errors.Is(err, errUngated) || !strings.Contains(err.Error(), "alice") {
		t.Fatalf("requireGate over an ungated live world: err = %v", err)
	}
	// Static mode refuses the world set outright.
	if err := h.manager.apply(changedWorlds(h, "alice")); !errors.Is(err, errUngated) {
		t.Fatalf("static apply of an ungated private world: err = %v", err)
	}
}

// A file store is its directory's one writer: the old one closes before the
// replacement opens, and a replacement that cannot open brings it back.
func TestFileWorldReplacementNeverOpensTwoStores(t *testing.T) {
	dir := t.TempDir()
	tokens := writeTokens(t, dir, "team")
	h := newHarness(dir)
	files := worldStores(nil)
	var mu sync.Mutex
	open, most := 0, 0
	var failNext error
	counting := func(ctx context.Context, world *knowledgeconfig.WorldConfig, hooks worldstore.Hooks) (worldstore.Store, error) {
		mu.Lock()
		err := failNext
		failNext = nil
		mu.Unlock()
		if err != nil {
			return nil, err
		}
		store, err := files(ctx, world, hooks)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		open++
		most = max(most, open)
		mu.Unlock()
		return &countedStore{Store: store, closed: func() {
			mu.Lock()
			open--
			mu.Unlock()
		}}, nil
	}
	if err := h.open(t, "worlds:\n"+fileWorldFragment("team", filepath.Join(dir, "team"), tokens, false), counting); err != nil {
		t.Fatal(err)
	}

	changed := slices.Clone(h.config.Worlds)
	changed[0].Limits.MaxWatches = 512
	if err := h.manager.apply(changed); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if most != 1 {
		t.Fatalf("%d file stores were open on one directory at once", most)
	}
	if !h.routes("team.example.com") || h.world(t, "team").Limits.MaxWatches != 512 {
		t.Fatal("the replacement is not serving")
	}

	// The next replacement cannot open: the previous config comes back.
	mu.Lock()
	failNext = errStoreDown
	mu.Unlock()
	changed[0].Limits.MaxWatches = 256
	if err := h.manager.apply(changed); !errors.Is(err, errStoreDown) {
		t.Fatalf("failed replace: err = %v, want the open failure", err)
	}
	if most != 1 {
		t.Fatalf("%d file stores were open on one directory at once", most)
	}
	if !h.routes("team.example.com") || h.world(t, "team").Limits.MaxWatches != 512 {
		t.Fatalf("after a failed replacement the world serves MaxWatches %d routed=%v; want the previous 512, routed",
			h.world(t, "team").Limits.MaxWatches, h.routes("team.example.com"))
	}
}

// countedStore reports its close.
type countedStore struct {
	worldstore.Store
	closed func()
}

func (c *countedStore) Close() error {
	err := c.Store.Close()
	c.closed()
	return err
}

var health = protocol.Request{Verb: protocol.VerbFetch, Path: "/health"}

type heldRequest struct {
	conn              *quic.Conn
	stream            *quic.Stream
	taken             atomic.Bool
	admitted, release chan struct{}
}

func (held *heldRequest) gates(string) (protocol.Gate, error) {
	return func(ctx context.Context, _ protocol.Request) (protocol.Grant, error) {
		if held.taken.CompareAndSwap(false, true) {
			close(held.admitted)
			select {
			case <-held.release:
			case <-ctx.Done():
				return protocol.Grant{}, ctx.Err()
			}
		}
		return protocol.Grant{Label: "eve"}, nil
	}, nil
}

func (h *worldsTestHarness) holdRequest(t *testing.T, authority string) *heldRequest {
	t.Helper()
	held := &heldRequest{admitted: make(chan struct{}), release: make(chan struct{})}
	held.conn = dialBearer(t, serveWorlds(t, gatedSelector(h.manager.Router().Selector(), held.gates)), authority)
	stream, err := held.conn.OpenStreamSync(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Write([]byte("FETCH /health\n")); err != nil {
		t.Fatal(err)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	held.stream = stream
	select {
	case <-held.admitted:
	case <-time.After(5 * time.Second):
		t.Fatal("the server never admitted the held request")
	}
	return held
}

func (h *worldsTestHarness) startReload(t *testing.T, worlds string) <-chan error {
	t.Helper()
	h.writeFragment(t, "worlds:\n"+worlds)
	reloaded := make(chan error, 1)
	go func() { reloaded <- h.manager.Reload() }()
	return reloaded
}

func (held *heldRequest) finishReload(t *testing.T, reloaded <-chan error) {
	t.Helper()
	close(held.release)
	if err := <-reloaded; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got, err := protocol.ParseResponse(held.stream); err != nil || got.Status != protocol.StatusOK {
		t.Errorf("request in flight: %+v, %v", got, err)
	}
}

func TestConnectionsFollowAReplacedWorld(t *testing.T) {
	dir := t.TempDir()
	alice, bob := writeTokens(t, dir, "alice"), writeTokens(t, dir, "bob")
	bobWorld := worldFragment("bob", testWorldIDB, bob, true)
	h := newWorldsHarness(t, "worlds:\n"+worldFragment("alice", testWorldID, alice, true)+bobWorld)
	open := func(string) (protocol.Gate, error) {
		return func(context.Context, protocol.Request) (protocol.Grant, error) {
			return protocol.Grant{Label: "eve"}, nil
		}, nil
	}
	reload := func(worlds string) {
		t.Helper()
		h.writeFragment(t, "worlds:\n"+worlds)
		if err := h.manager.Reload(); err != nil {
			t.Errorf("reload: %v", err)
		}
	}
	route := h.manager.Router().Selector()
	selectors := []quicserve.Selector{route, gatedSelector(route, open)}
	conns, addrs := make([]*quic.Conn, 0, len(selectors)), make([]string, 0, len(selectors))
	for _, selector := range selectors {
		addr := serveWorlds(t, selector)
		addrs = append(addrs, addr)
		conns = append(conns, dialBearer(t, addr, bearerAuthority))
	}
	check := func(stage, want string) {
		t.Helper()
		for i, conn := range conns {
			if got := exchange(t, conn, health); got.Status != want {
				t.Errorf("%s, listener %d: status %q, want %q", stage, i, got.Status, want)
			}
		}
	}
	fresh := func(stage string) {
		t.Helper()
		for i, addr := range addrs {
			if got := exchange(t, dialBearer(t, addr, bearerAuthority), health); got.Status != protocol.StatusOK {
				t.Errorf("%s, listener %d: fresh connection: status %q", stage, i, got.Status)
			}
		}
	}

	check("before", protocol.StatusOK)
	reload(worldFragment("alice", testWorldID, alice, false) + bobWorld)
	check("replaced", protocol.StatusOK)
	reload(strings.Replace(worldFragment("alice", testWorldID, alice, true), "gs://memory-alice", "gs://moved-alice", 1) + bobWorld)
	check("same world ID in another bucket", protocol.StatusServerError)
	fresh("moved bucket")
	reload(worldFragment("alice", testWorldID, alice, true) + bobWorld)
	check("original bucket back", protocol.StatusOK)
	reload(bobWorld)
	check("removed", protocol.StatusServerError)
	carol := strings.Replace(worldFragment("carol", "72b471f7-8d38-4c89-b44a-6f4f8b1a4f48", writeTokens(t, dir, "carol"), true), "- carol.", "- alice.", 1)
	reload(carol + bobWorld)
	check("authority given to another world", protocol.StatusServerError)
	fresh("other world")
	reload(worldFragment("alice", testWorldID, alice, true) + bobWorld)
	check("added back", protocol.StatusOK)
}

func TestReplacedWorldAnswersTheRequestInFlight(t *testing.T) {
	alice := writeTokens(t, t.TempDir(), "alice")
	h := newWorldsHarness(t, "worlds:\n"+worldFragment("alice", testWorldID, alice, true))
	held := h.holdRequest(t, bearerAuthority)
	old := h.runtime(t, "alice")

	reloaded := h.startReload(t, worldFragment("alice", testWorldID, alice, false))
	eventually(t, "the old world to retire", old.Retired)
	if got := exchange(t, held.conn, health); got.Status != protocol.StatusOK {
		t.Errorf("request during the drain: status %q", got.Status)
	}
	held.finishReload(t, reloaded)
}

func TestReloadRetiresEveryWorldBeforeDraining(t *testing.T) {
	dir := t.TempDir()
	alice, bob := writeTokens(t, dir, "alice"), writeTokens(t, dir, "bob")
	aliceWorld := worldFragment("alice", testWorldID, alice, true)
	h := newWorldsHarness(t, "worlds:\n"+aliceWorld+worldFragment("bob", testWorldIDB, bob, true))
	aliceConn := dialBearer(t, serveWorlds(t, h.manager.Router().Selector()), bearerAuthority)
	if got := exchange(t, aliceConn, health); got.Status != protocol.StatusOK {
		t.Fatalf("before the reload: status %q", got.Status)
	}
	held := h.holdRequest(t, otherAuthority)

	reloaded := h.startReload(t, aliceWorld+"    gated: true\n")
	got := exchange(t, aliceConn, health)
	for deadline := time.Now().Add(2 * time.Second); got.Status == protocol.StatusOK && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		got = exchange(t, aliceConn, health)
	}
	if got.Status != protocol.StatusNotPermitted {
		t.Errorf("gated world on an open connection: status %q, want not-permitted", got.Status)
	}
	select {
	case err := <-reloaded:
		t.Errorf("reload ended before the held request: %v", err)
	default:
	}
	held.finishReload(t, reloaded)
}

func TestFileWorldSwapDoesNotWaitForOtherWorlds(t *testing.T) {
	dir, content := t.TempDir(), t.TempDir()
	leaving := fileWorldFragment("leaving", filepath.Join(content, "leaving"), writeTokens(t, dir, "leaving"), false)
	changed := fileWorldFragment("changed", filepath.Join(content, "changed"), writeTokens(t, dir, "changed"), false)
	h := newHarness(dir)
	h.writeFragment(t, "worlds:\n"+leaving+changed)
	if err := h.open(t, "worldsFile: worlds.yaml\n", worldStores(bucketworlds.ForWorlds(noBuckets))); err != nil {
		t.Fatal(err)
	}
	changedConn := dialBearer(t, serveWorlds(t, h.manager.Router().Selector()), "changed.example.com")
	if got := exchange(t, changedConn, health); got.Status != protocol.StatusOK {
		t.Fatalf("before the reload: status %q", got.Status)
	}
	held := h.holdRequest(t, "leaving.example.com")
	old := h.runtime(t, "changed")

	reloaded := h.startReload(t, changed+"    limits:\n      maxWatches: 512\n")
	deadline := time.Now().Add(2 * time.Second)
	for !old.Retired() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	got := exchange(t, changedConn, health)
	for got.Status != protocol.StatusOK && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		got = exchange(t, changedConn, health)
	}
	if !old.Retired() || got.Status != protocol.StatusOK {
		t.Errorf("changed world: retired = %v, status %q while another world drains; want true and ok", old.Retired(), got.Status)
	}
	if got := exchange(t, held.conn, health); got.Status != protocol.StatusServerError {
		t.Errorf("removed world: status %q, want server-error", got.Status)
	}
	held.finishReload(t, reloaded)
}

func TestFileWorldOpensOnlyAVacatedDirectory(t *testing.T) {
	for name, next := range map[string]struct{ world, dir string }{
		"a live world moves in":  {world: "live", dir: "shared"},
		"the world is renamed":   {world: "renamed", dir: "shared"},
		"nothing shares the dir": {world: "live", dir: "other"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, content := t.TempDir(), t.TempDir()
			world := func(name, dir string) string {
				return fileWorldFragment(name, filepath.Join(content, dir), filepath.Join(content, name+".toml"), false)
			}
			for _, name := range []string{"leaving", "live", "renamed"} {
				writeTokens(t, content, name)
			}
			var events []string
			stores := worldStores(bucketworlds.ForWorlds(noBuckets))
			h := newHarness(dir)
			h.writeFragment(t, "worlds:\n"+world("leaving", "shared")+world("live", "own"))
			if err := h.open(t, "worldsFile: worlds.yaml\n", func(ctx context.Context, w *knowledgeconfig.WorldConfig, hooks worldstore.Hooks) (worldstore.Store, error) {
				events = append(events, "open "+w.Name+" "+filepath.Base(w.Dir))
				return stores(ctx, w, hooks)
			}); err != nil {
				t.Fatal(err)
			}
			h.manager.beforeRetire = func(name string) { events = append(events, "close "+name) }
			events = nil

			h.writeFragment(t, "worlds:\n"+world(next.world, next.dir))
			if err := h.manager.Reload(); err != nil {
				t.Fatalf("reload: %v", err)
			}
			opened, closed := slices.Index(events, "open "+next.world+" "+next.dir), slices.Index(events, "close leaving")
			if opened < 0 || closed < 0 || (next.dir == "shared" && closed > opened) {
				t.Errorf("events = %q, want leaving closed before its directory opens", events)
			}
			h.manager.beforeRetire = nil
		})
	}
}

func TestStagedWorldGoesLiveWithItsCurrentTokens(t *testing.T) {
	for name, tt := range map[string]struct {
		next       string
		unreadable bool
	}{
		"a later reload":            {next: "leaving"},
		"a directory takeover":      {next: "renamed"},
		"an unreadable tokens file": {next: "leaving", unreadable: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir, content := t.TempDir(), t.TempDir()
			world := func(name, dir string) string {
				return fileWorldFragment(name, filepath.Join(content, dir), filepath.Join(content, name+".toml"), false)
			}
			grant := func(name, secret string) {
				t.Helper()
				tokens := fmt.Sprintf("[tokens.w]\nhash = %q\npaths = [\"/*\"]\noperations = [\"publish\"]\n", protocol.HashToken(secret))
				if err := os.WriteFile(filepath.Join(content, name+".toml"), []byte(tokens), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for name, secret := range map[string]string{"live": "revoked", "staged": "revoked", "leaving": "leaving", "renamed": "renamed"} {
				grant(name, secret)
			}
			live, staged := world("live", "live"), world("staged", "staged")
			h := newHarness(dir)
			reload := func(worlds string) {
				t.Helper()
				h.writeFragment(t, "worlds:\n"+worlds)
				if err := h.manager.Reload(); err != nil {
					t.Fatalf("reload: %v", err)
				}
			}
			h.writeFragment(t, "worlds:\n"+live+world("leaving", "shared"))
			if err := h.open(t, "worldsFile: worlds.yaml\n", worldStores(bucketworlds.ForWorlds(noBuckets))); err != nil {
				t.Fatal(err)
			}
			reload(live + world("leaving", "shared") + staged)
			if h.routes("staged.example.com") {
				t.Fatal("a world sharing a live token went live")
			}

			grant("live", "live")
			grant("staged", "staged")
			if err := h.manager.Tokens().Reload(); err != nil {
				t.Fatalf("token reload: %v", err)
			}
			if tt.unreadable {
				if err := os.WriteFile(filepath.Join(content, "staged.toml"), []byte("not [valid toml"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var retired []string
			h.manager.beforeRetire = func(name string) { retired = append(retired, name) }
			reload(live + world(tt.next, "shared") + staged)
			h.manager.beforeRetire = nil
			if got := h.routes("staged.example.com"); got == tt.unreadable {
				t.Errorf("staged world routed = %v, want %v", got, !tt.unreadable)
			}
			if !h.routes("live.example.com") {
				t.Error("live world lost its route")
			}
			if tt.unreadable {
				if len(retired) != 0 {
					t.Errorf("retired = %q, want none", retired)
				}
				return
			}
			if hashes := h.tokens(t, "staged").Hashes(); !slices.Equal(hashes, []string{protocol.HashToken("staged")}) {
				t.Errorf("staged world went live with tokens %q, want only its current one", hashes)
			}
		})
	}
}

func TestRefusedRequestsFreeTheirStreams(t *testing.T) {
	dir := t.TempDir()
	alice, bob := writeTokens(t, dir, "alice"), writeTokens(t, dir, "bob")
	bobWorld := worldFragment("bob", testWorldIDB, bob, true)
	h := newWorldsHarness(t, "worlds:\n"+worldFragment("alice", testWorldID, alice, true)+bobWorld)
	conn := dialBearer(t, serveWorlds(t, h.manager.Router().Selector()), bearerAuthority)
	if got := exchange(t, conn, health); got.Status != protocol.StatusOK {
		t.Fatalf("before the removal: status %q", got.Status)
	}
	h.writeFragment(t, "worlds:\n"+bobWorld)
	if err := h.manager.Reload(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	upload := protocol.Request{Verb: protocol.VerbPublish, Path: "/a.md", Body: strings.Repeat("x", protocol.MaxBodyLength)}
	for i := range 3 * serveWorldsStreams {
		if got := exchange(t, conn, upload); got.Status != protocol.StatusServerError {
			t.Fatalf("refusal %d: status %q", i, got.Status)
		}
	}
}

const serveWorldsStreams = 4

func serveWorlds(t *testing.T, selector quicserve.Selector) string {
	t.Helper()
	tlsConfig, err := servertls.GenerateDevConfig()
	if err != nil {
		t.Fatal(err)
	}
	server, err := quicserve.Listen(quicserve.Config{Address: "127.0.0.1:0", TLSConfig: tlsConfig, QUICConfig: &quic.Config{MaxIncomingStreams: serveWorldsStreams}, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(context.Background(), selector) }()
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Errorf("close listener: %v", err)
		}
		if err := <-served; !errors.Is(err, quicserve.ErrServerClosed) {
			t.Errorf("serve: %v", err)
		}
	})
	return server.Addr().String()
}
