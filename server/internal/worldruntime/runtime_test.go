package worldruntime

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/memtest"
	"github.com/latebit-io/demarkus/server/internal/backend"
	"github.com/latebit-io/demarkus/server/internal/catalog"
	"github.com/latebit-io/demarkus/server/internal/filestore"
	"github.com/latebit-io/demarkus/server/internal/quicserve"
	servertls "github.com/latebit-io/demarkus/server/internal/tls"
	protocolstore "github.com/latebit-io/demarkus/server/store"
	"github.com/quic-go/quic-go"
)

func TestRuntimeServesHealthAndClosesBackendOnce(t *testing.T) {
	var closeCalls int
	runtime := newTestRuntime(t, &Config{
		CloseBackend: func() error {
			closeCalls++
			return nil
		},
	})
	stream := newTestStream("FETCH /health\n")
	runtime.ServeStream(context.Background(), testAddr("127.0.0.1:1234"), stream)

	response, err := protocol.ParseResponse(&stream.output)
	if err != nil {
		t.Fatalf("parse response: %v", err)
	}
	if response.Status != protocol.StatusOK {
		t.Fatalf("status = %q, want %q", response.Status, protocol.StatusOK)
	}
	if err := runtime.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := runtime.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if closeCalls != 1 {
		t.Fatalf("backend close calls = %d, want 1", closeCalls)
	}
}

// A client that stops reading must not hold the read view and a slot forever.
func TestRuntimeBoundsResponseWrite(t *testing.T) {
	timeout := 5 * time.Second
	runtime := newTestRuntime(t, &Config{RequestTimeout: timeout})
	stream := newTestStream("FETCH /health\n")
	before := time.Now()
	runtime.ServeStream(context.Background(), testAddr("127.0.0.1:1234"), stream)

	stream.mu.Lock()
	deadline := stream.writeDeadline
	stream.mu.Unlock()
	want := timeout + timeoutAnswerGrace
	if deadline.Before(before.Add(want)) || deadline.After(time.Now().Add(want)) {
		t.Errorf("write deadline = %v, want about %v from the request start", deadline, want)
	}
}

type slowStore struct{ backend.Store }

func (slowStore) OpenReadView(ctx context.Context) (backend.ReadView, error) {
	return nil, outlast(ctx)
}

func outlast(ctx context.Context) error {
	<-ctx.Done()
	time.Sleep(5 * time.Millisecond)
	return ctx.Err()
}

func TestRequestTimeoutIsAnswered(t *testing.T) {
	const timeout = 20 * time.Millisecond
	slowGate := newTestRuntime(t, &Config{RequestTimeout: timeout})
	gated, err := slowGate.Endpoint("a.example").(Gatable).Gated(func(string) (protocol.Gate, error) {
		return func(ctx context.Context, _ protocol.Request) (protocol.Grant, error) {
			return protocol.Grant{}, outlast(ctx)
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, endpoint := range map[string]quicserve.Endpoint{
		"gate":  gated,
		"store": newTestRuntime(t, &Config{RequestTimeout: timeout, Store: slowStore{}}),
	} {
		t.Run(name, func(t *testing.T) {
			stream := newTestStream("FETCH /a.md\n")
			endpoint.ServeStream(t.Context(), testAddr("127.0.0.1:1234"), stream)
			if got := responseStatus(t, stream); got != protocol.StatusServerError {
				t.Fatalf("status = %q, want server-error", got)
			}
		})
	}
}

func TestRuntimeRejectsStreamsAfterClose(t *testing.T) {
	runtime := newTestRuntime(t, &Config{})
	if err := runtime.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	stream := newTestStream("FETCH /health\n")
	runtime.ServeStream(context.Background(), testAddr("127.0.0.1:1234"), stream)
	if !stream.isClosed() {
		t.Fatal("stream accepted after runtime close")
	}
	if got := responseStatus(t, stream); got != protocol.StatusServerError {
		t.Fatalf("status = %q, want server-error", got)
	}
}

func TestRuntimeReloadKeepsLastValidTokens(t *testing.T) {
	tokensFile := t.TempDir() + "/tokens.toml"
	writeFile(t, tokensFile, tokenConfig("first"))
	runtime := newTestRuntime(t, &Config{TokensFile: tokensFile})
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	first := runtime.Tokens()

	writeFile(t, tokensFile, "invalid = [")
	if err := runtime.ReloadTokens(); err == nil {
		t.Fatal("ReloadTokens accepted malformed file")
	}
	if runtime.Tokens() != first {
		t.Fatal("malformed reload replaced current tokens")
	}

	writeFile(t, tokensFile, tokenConfig("second"))
	if err := runtime.ReloadTokens(); err != nil {
		t.Fatalf("ReloadTokens: %v", err)
	}
	wantHash := protocol.HashToken("second")
	if got := runtime.Tokens().Hashes(); len(got) != 1 || got[0] != wantHash {
		t.Fatalf("token hashes = %v, want [%s]", got, wantHash)
	}
}

func TestRuntimeOpensWithoutTokensFileAndWatchesForIt(t *testing.T) {
	dir := t.TempDir()
	tokensFile := dir + "/tokens.toml"
	staticFile := dir + "/static-tokens.toml"
	writeFile(t, staticFile, tokenConfig("static"))
	runtime := newTestRuntime(t, &Config{TokensFile: tokensFile, StaticTokensFile: staticFile, OptionalTokensFiles: true})
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})

	publish := func(token string) string {
		return serveStatus(t, runtime, "PUBLISH /"+token+".md\n---\nauth: "+token+"\n---\n# Doc\n")
	}
	if status := publish("static"); status != protocol.StatusCreated {
		t.Fatalf("static token publish status = %q, want %q", status, protocol.StatusCreated)
	}
	if status := publish("runtime"); status != protocol.StatusUnauthorized {
		t.Fatalf("publish before the tokens file exists = %q, want %q", status, protocol.StatusUnauthorized)
	}

	// The watcher sees the file land in the directory it already watches.
	writeFile(t, tokensFile, tokenConfig("runtime"))
	deadline := time.Now().Add(5 * time.Second)
	for {
		if status := publish("runtime"); status == protocol.StatusCreated {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("tokens file created after the open was never loaded")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRuntimeRejectsStaticTokensFileOutsideTokensDirectory(t *testing.T) {
	tokensFile := t.TempDir() + "/tokens.toml"
	staticFile := t.TempDir() + "/static-tokens.toml"
	writeFile(t, tokensFile, tokenConfig("runtime"))
	writeFile(t, staticFile, tokenConfig("static"))
	_, err := New(&Config{
		Store:            filestore.New(mustOpenStore(t), catalog.New()),
		TokensFile:       tokensFile,
		StaticTokensFile: staticFile,
		Logger:           slog.New(slog.DiscardHandler),
	})
	if err == nil || !strings.Contains(err.Error(), "must share the directory") {
		t.Fatalf("New: got %v, want directory mismatch error", err)
	}
}

func mustOpenStore(t *testing.T) *protocolstore.Store {
	t.Helper()
	documents := protocolstore.New(t.TempDir())
	return documents
}

func TestRuntimesIsolateTokensAndDocuments(t *testing.T) {
	firstTokens := t.TempDir() + "/tokens.toml"
	secondTokens := t.TempDir() + "/tokens.toml"
	writeFile(t, firstTokens, tokenConfig("first"))
	writeFile(t, secondTokens, tokenConfig("second"))
	first := newTestRuntime(t, &Config{TokensFile: firstTokens})
	second := newTestRuntime(t, &Config{TokensFile: secondTokens})
	t.Cleanup(func() {
		if err := first.Close(); err != nil {
			t.Errorf("close first runtime: %v", err)
		}
		if err := second.Close(); err != nil {
			t.Errorf("close second runtime: %v", err)
		}
	})

	publish := "PUBLISH /doc.md\n---\nauth: first\n---\n# First\n"
	if status := serveStatus(t, first, publish); status != protocol.StatusCreated {
		t.Fatalf("first publish status = %q, want %q", status, protocol.StatusCreated)
	}
	if status := serveStatus(t, second, publish); status != protocol.StatusUnauthorized {
		t.Fatalf("cross-world publish status = %q, want %q", status, protocol.StatusUnauthorized)
	}
	if status := serveStatus(t, second, "FETCH /doc.md\n"); status != protocol.StatusNotFound {
		t.Fatalf("cross-world fetch status = %q, want %q", status, protocol.StatusNotFound)
	}
}

func TestRuntimeCloseDrainsActiveStream(t *testing.T) {
	runtime := newTestRuntime(t, &Config{})
	reader := &blockingReader{started: make(chan struct{}), release: make(chan struct{})}
	stream := &testStream{Reader: reader}
	served := make(chan struct{})
	go func() {
		runtime.ServeStream(context.Background(), testAddr("127.0.0.1:1234"), stream)
		close(served)
	}()
	<-reader.started

	closed := make(chan error, 1)
	go func() { closed <- runtime.Close() }()
	select {
	case err := <-closed:
		t.Fatalf("Close returned before stream drained: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(reader.release)
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not return after stream drained")
	}
	<-served
}

func holdSlot(t *testing.T, runtime *Runtime) (release func()) {
	t.Helper()
	entered, leave, served := make(chan struct{}), make(chan struct{}), make(chan struct{})
	gated, err := runtime.Endpoint("w").(Gatable).Gated(func(string) (protocol.Gate, error) {
		return func(context.Context, protocol.Request) (protocol.Grant, error) {
			close(entered)
			<-leave
			return protocol.Grant{}, nil
		}, nil
	})
	if err != nil {
		t.Fatalf("Gated: %v", err)
	}
	go func() {
		gated.ServeStream(context.Background(), testAddr("127.0.0.1:1234"), newTestStream("FETCH /health\n"))
		close(served)
	}()
	<-entered
	return func() {
		close(leave)
		<-served
	}
}

func TestRuntimeLogsConcurrencyRefusalFloodOnce(t *testing.T) {
	runtime := newTestRuntime(t, &Config{MaxConcurrent: 1, RequestTimeout: 10 * time.Millisecond})
	var logs bytes.Buffer
	runtime.logger = slog.New(slog.NewTextHandler(&logs, nil))
	release := holdSlot(t, runtime)
	for i := range 5 {
		if status := serveStatusFrom(context.Background(), runtime, testAddr("127.0.0.1:1234")); status != protocol.StatusRateLimited {
			t.Fatalf("stream %d: status = %q, want %q", i, status, protocol.StatusRateLimited)
		}
	}
	release()
	if got := strings.Count(logs.String(), "concurrency limited"); got != 1 {
		t.Fatalf("logged %d refusal lines, want 1:\n%s", got, logs.String())
	}
}

func TestRuntimeLimitsConcurrentStreams(t *testing.T) {
	runtime := newTestRuntime(t, &Config{MaxConcurrent: 1, RequestTimeout: 10 * time.Millisecond})
	release := holdSlot(t, runtime)
	second := newTestStream("FETCH /health\n")
	runtime.ServeStream(context.Background(), testAddr("127.0.0.1:1234"), second)
	response, err := protocol.ParseResponse(&second.output)
	if err != nil {
		t.Fatalf("parse response: %v", err)
	}
	if response.Status != protocol.StatusRateLimited {
		t.Fatalf("status = %q, want %q", response.Status, protocol.StatusRateLimited)
	}
	if second.deadlineAtFirstWrite.IsZero() {
		t.Error("concurrency refusal was written with no write deadline")
	}
	release()
	if err := runtime.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestRuntimeOverQUIC(t *testing.T) {
	runtime := newTestRuntime(t, &Config{})
	serverTLS, err := servertls.GenerateDevConfig()
	if err != nil {
		t.Fatalf("GenerateDevConfig: %v", err)
	}
	server, err := quicserve.Listen(quicserve.Config{
		Address:   "127.0.0.1:0",
		TLSConfig: serverTLS,
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Errorf("server Close: %v", err)
		}
		if err := runtime.Close(); err != nil {
			t.Errorf("runtime Close: %v", err)
		}
	})
	serveResult := make(chan error, 1)
	go func() {
		serveResult <- server.Serve(context.Background(), func(*quic.Conn) (quicserve.Endpoint, error) {
			return runtime, nil
		})
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	clientTLS := &tls.Config{
		InsecureSkipVerify: true, // Test certificate is self-signed.
		NextProtos:         []string{protocol.ALPN},
	}
	connection, err := quic.DialAddr(ctx, server.Addr().String(), clientTLS, nil)
	if err != nil {
		t.Fatalf("DialAddr: %v", err)
	}
	stream, err := connection.OpenStreamSync(ctx)
	if err != nil {
		t.Fatalf("OpenStreamSync: %v", err)
	}
	if _, err := io.WriteString(stream, "FETCH /health\n"); err != nil {
		t.Fatalf("write request: %v", err)
	}
	if err := stream.Close(); err != nil {
		t.Fatalf("close request: %v", err)
	}
	response, err := protocol.ParseResponse(stream)
	if err != nil {
		t.Fatalf("ParseResponse: %v", err)
	}
	if response.Status != protocol.StatusOK {
		t.Fatalf("status = %q, want %q", response.Status, protocol.StatusOK)
	}
	if err := connection.CloseWithError(0, "test complete"); err != nil {
		t.Fatalf("close connection: %v", err)
	}
	if err := server.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := <-serveResult; !errors.Is(err, quicserve.ErrServerClosed) {
		t.Fatalf("Serve error = %v, want ErrServerClosed", err)
	}
	if err := runtime.Close(); err != nil {
		t.Fatalf("runtime Close: %v", err)
	}
}

func newTestRuntime(t *testing.T, config *Config) *Runtime {
	t.Helper()
	documents := protocolstore.New(t.TempDir())
	lookup := catalog.New()
	store := filestore.New(documents, lookup)
	if config.Store == nil {
		config.Store = store
	}
	config.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	runtime, err := New(config)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return runtime
}

func tokenConfig(hash string) string {
	return "[tokens.test]\n" +
		"hash = \"" + protocol.HashToken(hash) + "\"\n" +
		"paths = [\"/*\"]\n" +
		"operations = [\"publish\"]\n"
}

func serveStatus(t *testing.T, runtime *Runtime, request string) string {
	t.Helper()
	return serveStatusIn(context.Background(), t, runtime, request)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

type testStream struct {
	io.Reader
	output        bytes.Buffer
	mu            sync.Mutex
	closed        bool
	readDeadline  time.Time
	writeDeadline time.Time
	// deadlineAtFirstWrite is the write deadline in force when output began.
	deadlineAtFirstWrite time.Time
	firstWrite           time.Time
	wrote                bool
}

func newTestStream(request string) *testStream {
	return &testStream{Reader: strings.NewReader(request)}
}

func (s *testStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	if !s.wrote {
		s.wrote = true
		s.deadlineAtFirstWrite = s.writeDeadline
		s.firstWrite = time.Now()
	}
	expired := !s.writeDeadline.IsZero() && time.Now().After(s.writeDeadline)
	s.mu.Unlock()
	if expired {
		return 0, os.ErrDeadlineExceeded
	}
	return s.output.Write(p)
}
func (s *testStream) SetReadDeadline(deadline time.Time) error {
	s.mu.Lock()
	s.readDeadline = deadline
	s.mu.Unlock()
	return nil
}
func (s *testStream) SetWriteDeadline(deadline time.Time) error {
	s.mu.Lock()
	s.writeDeadline = deadline
	s.mu.Unlock()
	return nil
}
func (s *testStream) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	return nil
}
func (s *testStream) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

type testAddr string

func (a testAddr) Network() string { return "test" }
func (a testAddr) String() string  { return string(a) }

var _ net.Addr = testAddr("")

type blockingReader struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *blockingReader) Read([]byte) (int, error) {
	r.once.Do(func() { close(r.started) })
	<-r.release
	return 0, io.EOF
}

// A gated world answers no ungated stream, the capability listener's shape;
// a gated connection and an in-process exchange serve it as before.
func TestRuntimeRequiresGateOnGatedWorld(t *testing.T) {
	runtime := newTestRuntime(t, &Config{RequireGate: true})
	remote := testAddr("127.0.0.1:1234")

	ungated := newTestStream("FETCH /health\n")
	runtime.ServeStream(context.Background(), remote, ungated)
	response, err := protocol.ParseResponse(&ungated.output)
	if err != nil {
		t.Fatalf("parse ungated response: %v", err)
	}
	if response.Status != protocol.StatusNotPermitted {
		t.Fatalf("ungated status = %q, want %q", response.Status, protocol.StatusNotPermitted)
	}

	admit := func(string) (protocol.Gate, error) {
		return func(context.Context, protocol.Request) (protocol.Grant, error) { return protocol.Grant{}, nil }, nil
	}
	gatable := runtime.Endpoint("w").(Gatable)
	gated, err := gatable.Gated(admit)
	if err != nil {
		t.Fatalf("Gated: %v", err)
	}
	stream := newTestStream("FETCH /health\n")
	gated.ServeStream(context.Background(), remote, stream)
	if response, err = protocol.ParseResponse(&stream.output); err != nil || response.Status != protocol.StatusOK {
		t.Fatalf("gated response = %q, %v; want ok", response.Status, err)
	}

	exchanger := runtime.Endpoint("w").(Exchanger)
	response, err = exchanger.Exchange(context.Background(), remote, protocol.Request{Verb: protocol.VerbFetch, Path: "/health"})
	if err != nil || response.Status != protocol.StatusOK {
		t.Fatalf("in-process exchange = %q, %v; want ok", response.Status, err)
	}
	// The in-process watch door is a parsed request on a stream: authorized
	// by the caller, so the gate requirement does not apply.
	served := newTestStream("")
	exchanger.ServeRequest(context.Background(), remote, protocol.Request{Verb: protocol.VerbFetch, Path: "/health"}, served)
	if response, err = protocol.ParseResponse(&served.output); err != nil || response.Status != protocol.StatusOK {
		t.Fatalf("in-process ServeRequest = %q, %v; want ok", response.Status, err)
	}
	if !gatable.RequiresGate() {
		t.Fatal("endpoint does not report the gate requirement")
	}
}

// An IP waiting out its rate holds no concurrency slot: another IP is served
// at once, not after the first IP's wait.
func TestRuntimeRateWaitHoldsNoSlot(t *testing.T) {
	runtime := newTestRuntime(t, &Config{MaxConcurrent: 1, RateLimit: 0.05, RateBurst: 1, RequestTimeout: time.Minute})
	slow := testAddr("192.0.2.1:1234")
	if status := serveStatusFrom(context.Background(), runtime, slow); status != protocol.StatusOK {
		t.Fatalf("first request = %q, want ok", status)
	}
	// The same IP again: its token is twenty seconds away.
	waitCtx, stopWaiting := context.WithCancel(context.Background())
	waited := make(chan string, 1)
	go func() { waited <- serveStatusFrom(waitCtx, runtime, slow) }()
	time.Sleep(50 * time.Millisecond)

	served := make(chan string, 1)
	go func() { served <- serveStatusFrom(context.Background(), runtime, testAddr("192.0.2.2:1234")) }()
	select {
	case status := <-served:
		if status != protocol.StatusOK {
			t.Errorf("other IP = %q, want ok", status)
		}
	case <-time.After(5 * time.Second):
		t.Error("other IP waited behind an IP that was waiting out its rate")
	}
	stopWaiting()
	if status := <-waited; status != protocol.StatusRateLimited {
		t.Errorf("rate-limited request = %q, want %q", status, protocol.StatusRateLimited)
	}
}

func serveStatusFrom(ctx context.Context, runtime *Runtime, remote net.Addr) string {
	stream := newTestStream("FETCH /health\n")
	runtime.ServeStream(ctx, remote, stream)
	response, err := protocol.ParseResponse(&stream.output)
	if err != nil {
		return "unparsed: " + err.Error()
	}
	return response.Status
}

func TestRuntimeHalfOpenRequestsHoldNoSlot(t *testing.T) {
	runtime := newTestRuntime(t, &Config{MaxConcurrent: 1, RequestTimeout: time.Minute})
	remote := testAddr("192.0.2.1:1234")
	var held sync.WaitGroup
	release := make(chan struct{})
	for range 8 {
		reader := &blockingReader{started: make(chan struct{}), release: release}
		held.Go(func() { runtime.ServeStream(context.Background(), remote, &testStream{Reader: reader}) })
		<-reader.started
	}
	served := make(chan string, 1)
	go func() { served <- serveStatusFrom(context.Background(), runtime, remote) }()
	select {
	case status := <-served:
		if status != protocol.StatusOK {
			t.Errorf("same IP beside half-open requests = %q, want ok", status)
		}
	case <-time.After(5 * time.Second):
		t.Error("request waited behind half-open requests")
	}
	close(release)
	held.Wait()
}

var largeRequest = "PUBLISH /a.md\n" + strings.Repeat("a", 2*smallRequest)

type countingReader struct {
	io.Reader
	read atomic.Int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.read.Add(int64(n))
	return n, err
}

func responseStatus(t *testing.T, stream *testStream) string {
	t.Helper()
	response, err := protocol.ParseResponse(&stream.output)
	if err != nil {
		t.Fatalf("parse response: %v", err)
	}
	return response.Status
}

func upload(t *testing.T, runtime *Runtime, ip string) string {
	t.Helper()
	stream := newTestStream(largeRequest)
	runtime.ServeStream(context.Background(), testAddr(ip+":1234"), stream)
	if !stream.deadlineAtFirstWrite.After(stream.firstWrite) {
		t.Error("answer was written past its write deadline")
	}
	return responseStatus(t, stream)
}

func stallUpload(runtime *Runtime, ip string) (finish func()) {
	tail := &blockingReader{started: make(chan struct{}), release: make(chan struct{})}
	served := make(chan struct{})
	go func() {
		stream := &testStream{Reader: io.MultiReader(strings.NewReader(largeRequest), tail)}
		runtime.ServeStream(context.Background(), testAddr(ip+":1234"), stream)
		close(served)
	}()
	<-tail.started
	return func() {
		close(tail.release)
		<-served
	}
}

func TestRuntimeCapsLargeUploads(t *testing.T) {
	runtime := newTestRuntime(t, &Config{MaxConcurrent: 2, RequestTimeout: 200 * time.Millisecond})
	finishFirst := stallUpload(runtime, "192.0.2.1")
	if got := upload(t, runtime, "192.0.2.1"); got != protocol.StatusRateLimited {
		t.Errorf("second upload from one IP = %q, want %q", got, protocol.StatusRateLimited)
	}
	if got := serveStatusFrom(context.Background(), runtime, testAddr("192.0.2.1:1234")); got != protocol.StatusOK {
		t.Errorf("small request beside an upload = %q, want ok", got)
	}
	if got := upload(t, runtime, "192.0.2.2"); got == protocol.StatusRateLimited {
		t.Error("another IP's upload was refused below the world's cap")
	}
	finishSecond := stallUpload(runtime, "192.0.2.2")
	if got := upload(t, runtime, "192.0.2.3"); got != protocol.StatusRateLimited {
		t.Errorf("upload over the world's cap = %q, want %q", got, protocol.StatusRateLimited)
	}
	finishFirst()
	finishSecond()
	if got := upload(t, runtime, "192.0.2.1"); got == protocol.StatusRateLimited {
		t.Error("the IP stayed limited after its upload ended")
	}
}

func TestRuntimeUploadKeepsItsPermitUntilItHasASlot(t *testing.T) {
	runtime := newTestRuntime(t, &Config{MaxConcurrent: 1, RequestTimeout: time.Minute})
	releaseSlot := holdSlot(t, runtime)
	var served sync.WaitGroup
	start := func(ip string, until int64) *countingReader {
		reader := &countingReader{Reader: strings.NewReader(largeRequest)}
		served.Go(func() {
			runtime.ServeStream(context.Background(), testAddr(ip+":1234"), &testStream{Reader: reader})
		})
		for deadline := time.Now().Add(5 * time.Second); reader.read.Load() < until; {
			if time.Now().After(deadline) {
				t.Fatalf("%s read %d bytes, want %d", ip, reader.read.Load(), until)
			}
			time.Sleep(time.Millisecond)
		}
		return reader
	}
	start("192.0.2.1", int64(len(largeRequest)))
	waiting := start("192.0.2.1", smallRequest)
	time.Sleep(50 * time.Millisecond)
	if got := waiting.read.Load(); got != smallRequest {
		t.Errorf("read %d bytes beside an upload awaiting its slot, want %d", got, smallRequest)
	}
	releaseSlot()
	served.Wait()
	if got := waiting.read.Load(); got != int64(len(largeRequest)) {
		t.Errorf("read %d bytes once the slot was free, want %d", got, len(largeRequest))
	}
}

func TestRuntimeEndsHalfOpenRequest(t *testing.T) {
	runtime := newTestRuntime(t, &Config{MaxConcurrent: 1, RequestTimeout: 500 * time.Millisecond})
	client, server := net.Pipe()
	served := make(chan struct{})
	go func() {
		runtime.ServeStream(context.Background(), testAddr("192.0.2.1:1234"), server)
		close(served)
	}()
	if err := client.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("SetDeadline: %v", err)
	}
	if _, err := io.WriteString(client, "FETCH /hea"); err != nil {
		t.Fatalf("write: %v", err)
	}
	response, err := protocol.ParseResponse(client)
	if err != nil || response.Status != protocol.StatusServerError {
		t.Errorf("half-open request = %q, %v; want %q", response.Status, err, protocol.StatusServerError)
	}
	if err := client.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
	<-served
}

type answeringStream struct {
	*testStream
	onWrite func()
}

func (s *answeringStream) Write(p []byte) (int, error) {
	s.onWrite()
	return s.testStream.Write(p)
}

func TestRuntimeAnswersAFailedUploadWithoutItsPermit(t *testing.T) {
	runtime := newTestRuntime(t, &Config{MaxConcurrent: 1, RequestTimeout: time.Minute})
	unfinished := io.MultiReader(strings.NewReader(largeRequest), iotest.ErrReader(os.ErrDeadlineExceeded))
	stream := &answeringStream{testStream: &testStream{Reader: unfinished}}
	stream.onWrite = func() {
		if !runtime.uploads.world.TryAcquire(2) {
			t.Error("the failed upload kept its permit while it was answered")
			return
		}
		runtime.uploads.world.Release(2)
	}
	runtime.ServeStream(context.Background(), testAddr("192.0.2.1:1234"), stream)
	if got := responseStatus(t, stream.testStream); got != protocol.StatusServerError {
		t.Errorf("unfinished upload = %q, want %q", got, protocol.StatusServerError)
	}
}

func TestRuntimeUploadCapCountsAnIPv6NetworkOnce(t *testing.T) {
	runtime := newTestRuntime(t, &Config{MaxConcurrent: 1, RequestTimeout: 200 * time.Millisecond})
	finish := stallUpload(runtime, "[2001:db8::1]")
	if got := upload(t, runtime, "[2001:db8::2]"); got != protocol.StatusRateLimited {
		t.Errorf("upload from the same /64 = %q, want %q", got, protocol.StatusRateLimited)
	}
	if got := upload(t, runtime, "[2001:db8:0:1::1]"); got == protocol.StatusRateLimited {
		t.Error("one client's stalled upload blocked another network")
	}
	finish()
}

type pausedReader struct {
	stream *testStream
	first  io.Reader
	pause  time.Duration
	rest   io.Reader
}

func (r *pausedReader) Read(p []byte) (int, error) {
	if n, err := r.first.Read(p); err == nil {
		return n, nil
	}
	if r.pause > 0 {
		left := time.Until(r.stream.readDeadline)
		time.Sleep(min(r.pause, left))
		if left < r.pause {
			return 0, os.ErrDeadlineExceeded
		}
		r.pause = 0
	}
	return r.rest.Read(p)
}

func TestRuntimeLatePermitLeavesTimeToRead(t *testing.T) {
	const timeout = 2 * time.Second
	runtime := newTestRuntime(t, &Config{MaxConcurrent: 1, RequestTimeout: timeout})
	finish := stallUpload(runtime, "192.0.2.1")
	stream := &testStream{}
	stream.Reader = &pausedReader{
		stream: stream,
		first:  strings.NewReader("PUBLISH /a.md\n" + strings.Repeat("a", smallRequest)),
		pause:  timeout * 6 / 10,
		rest:   strings.NewReader("a"),
	}
	time.AfterFunc(timeout/2, finish)
	runtime.ServeStream(context.Background(), testAddr("192.0.2.1:1234"), stream)
	if got := responseStatus(t, stream); got == protocol.StatusServerError || got == protocol.StatusRateLimited {
		t.Errorf("upload with a late permit = %q, want it read", got)
	}
}

func TestRuntimeBoundsReadsWithoutARequestTimeout(t *testing.T) {
	runtime := newTestRuntime(t, &Config{MaxConcurrent: 1})
	stream := newTestStream("FETCH /health\n")
	request := runtime.incoming(context.Background(), testAddr("192.0.2.1:1234"), stream, runtime.logger)
	first := stream.readDeadline
	if !first.After(time.Now()) {
		t.Fatalf("read deadline = %v, want one ahead", first)
	}
	time.Sleep(time.Millisecond)
	if _, err := request.Read(make([]byte, 8)); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !stream.readDeadline.After(first) {
		t.Error("progress did not extend the read deadline")
	}
}

func TestUploadGateForgetsIdlePeers(t *testing.T) {
	const peers = 20_000
	gate := newUploadGate(peers)
	retained := memtest.Retained(func() {
		releases := make([]func(), 0, peers)
		for i := range peers {
			release, err := gate.acquire(t.Context(), fmt.Sprintf("2001:db8::%x", i))
			if err != nil {
				t.Fatalf("acquire %d: %v", i, err)
			}
			releases = append(releases, release)
		}
		for _, release := range releases {
			release()
		}
	})
	if len(gate.peers) != 0 {
		t.Errorf("gate keeps %d idle peers, want none", len(gate.peers))
	}
	if retained > 256<<10 {
		t.Errorf("gate retains %d bytes after %d past peers, want at most 256 KiB", retained, peers)
	}
	goruntime.KeepAlive(gate)
}

func TestSameServerNeedsAnIdentity(t *testing.T) {
	endpoint := func(identity string) quicserve.Endpoint {
		return newTestRuntime(t, &Config{Identity: identity}).Endpoint("a.example")
	}
	for _, tt := range []struct {
		current, next string
		want          bool
	}{{"a", "a", true}, {"a", "b", false}, {"", "", false}} {
		if got := endpoint(tt.current).(quicserve.Retirer).SameServer(endpoint(tt.next)); got != tt.want {
			t.Errorf("SameServer(%q, %q) = %v, want %v", tt.current, tt.next, got, tt.want)
		}
	}
}
