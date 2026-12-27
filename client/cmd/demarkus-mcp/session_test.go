package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/protocol/memtest"
)

const (
	initializeLine  = `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}` + "\n"
	initializedLine = `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"
	pingLine        = `{"jsonrpc":"2.0","id":%d,"method":"ping"}` + "\n"
	answerLine      = `{"jsonrpc":"2.0","id":%d,"result":{}}` + "\n"
	changedLine     = `{"jsonrpc":"2.0","method":"notifications/tools/list_changed"}` + "\n"

	modernMeta   = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}`
	discoverLine = `{"jsonrpc":"2.0","id":%d,"method":"server/discover","params":{` + modernMeta + `}}` + "\n"
	listenLine   = `{"jsonrpc":"2.0","id":%d,"method":"subscriptions/listen","params":{` + modernMeta + `,"notifications":{"toolsListChanged":true}}}` + "\n"
	cancelLine   = `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{` + modernMeta + `,"requestId":%d}}` + "\n"
	ackLine      = `{"jsonrpc":"2.0","method":"notifications/subscriptions/acknowledged","params":{"_meta":{"io.modelcontextprotocol/subscriptionId":%d},"notifications":{"toolsListChanged":%t}}}` + "\n"
	taggedLine   = `{"jsonrpc":"2.0","method":"notifications/tools/list_changed","params":{"_meta":{"io.modelcontextprotocol/subscriptionId":%d}}}` + "\n"
)

type moves struct{ taken []handover }

func (m *moves) record(h handover, _ binary) error {
	m.taken = append(m.taken, h)
	return errors.New("recorded")
}

func testSession(t *testing.T, input string, h handover) (*session, *moves, *bytes.Buffer) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "demarkus-mcp")
	install(t, path, "old")
	file, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s, err := newSession(strings.NewReader(input), &out, binary{path: path, file: file}, h)
	if err != nil {
		t.Fatal(err)
	}
	var m moves
	s.move = m.record
	return s, &m, &out
}

func install(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path+".new", []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
}

func readLine(t *testing.T, s *session) string {
	t.Helper()
	buf := make([]byte, 64<<10)
	n, err := s.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	return string(buf[:n])
}

func answer(t *testing.T, s *session, id int) {
	t.Helper()
	if _, err := fmt.Fprintf(s, answerLine, id); err != nil {
		t.Fatal(err)
	}
}

func TestSessionStaysOnItsOwnBinary(t *testing.T) {
	s, m, _ := testSession(t, initializeLine+initializedLine+fmt.Sprintf(pingLine, 1), handover{})
	readLine(t, s)
	answer(t, s, 0)
	readLine(t, s)
	readLine(t, s)
	if len(m.taken) != 0 {
		t.Fatalf("moved without a new binary: %d", len(m.taken))
	}
}

func TestSessionHandsOverOnceIdle(t *testing.T) {
	ping := func(id int) string { return fmt.Sprintf(pingLine, id) }
	s, m, _ := testSession(t, initializeLine+initializedLine+ping(1)+ping(2)+ping(3)+ping(4), handover{})
	readLine(t, s)
	answer(t, s, 0)
	readLine(t, s)
	readLine(t, s)
	install(t, s.self.path, "new")

	readLine(t, s)
	if len(m.taken) != 0 {
		t.Fatal("moved while a request was open")
	}
	answer(t, s, 1)
	answer(t, s, 2)
	if got := readLine(t, s); got != ping(3) {
		t.Fatalf("a failed move lost the message: %q", got)
	}
	if len(m.taken) != 1 {
		t.Fatalf("moves = %d, want 1", len(m.taken))
	}
	if got := string(m.taken[0].Initialize); got != initializeLine {
		t.Errorf("initialize = %q", got)
	}
	if got, want := string(m.taken[0].Pending), initializedLine+ping(3)+ping(4); got != want {
		t.Errorf("pending = %q, want %q", got, want)
	}
	answer(t, s, 3)
	readLine(t, s)
	if len(m.taken) != 1 {
		t.Fatal("retried a binary that already failed")
	}
}

func TestSessionWaitsForOutput(t *testing.T) {
	s, m, _ := testSession(t, fmt.Sprintf(pingLine, 1), handover{})
	install(t, s.self.path, "new")
	s.outMu.Lock()
	readLine(t, s)
	s.outMu.Unlock()
	if len(m.taken) != 0 {
		t.Fatal("moved during a write")
	}
}

type onWrite func()

func (f onWrite) Write(p []byte) (int, error) {
	f()
	return len(p), nil
}

func TestSessionTracksAnIDReusedOnItsResponse(t *testing.T) {
	ping := fmt.Sprintf(pingLine, 1)
	s, m, _ := testSession(t, ping+ping+fmt.Sprintf(pingLine, 2), handover{})
	s.out = onWrite(func() { readLine(t, s) })
	readLine(t, s)
	answer(t, s, 1)
	install(t, s.self.path, "new")
	readLine(t, s)
	if len(m.taken) != 0 {
		t.Fatal("moved during a running call")
	}
}

func TestSessionSurvivesARemovedBinary(t *testing.T) {
	s, m, _ := testSession(t, fmt.Sprintf(pingLine, 1), handover{})
	if err := os.Remove(s.self.path); err != nil {
		t.Fatal(err)
	}
	if got := readLine(t, s); got != fmt.Sprintf(pingLine, 1) || len(m.taken) != 0 {
		t.Fatalf("read %q after %d moves", got, len(m.taken))
	}
}

func acknowledge(t *testing.T, s *session, id int, tools bool) {
	t.Helper()
	if _, err := fmt.Fprintf(s, ackLine, id, tools); err != nil {
		t.Fatal(err)
	}
}

func TestSessionHandsOverAnOpenSubscription(t *testing.T) {
	listen, ping := fmt.Sprintf(listenLine, 1), fmt.Sprintf(pingLine, 2)
	s, m, _ := testSession(t, listen+ping+ping, handover{})
	readLine(t, s)
	install(t, s.self.path, "new")
	readLine(t, s)
	if len(m.taken) != 0 {
		t.Fatal("moved before the subscription was acknowledged")
	}
	acknowledge(t, s, 1, true)
	answer(t, s, 2)
	readLine(t, s)
	if len(m.taken) != 1 {
		t.Fatalf("moves = %d, want 1", len(m.taken))
	}
	if got := string(slices.Concat(m.taken[0].Listens...)); got != listen || string(m.taken[0].Pending) != ping {
		t.Errorf("handed over %q and %q", got, m.taken[0].Pending)
	}
}

func TestResumedSessionReplaysOneRequestAtATime(t *testing.T) {
	ping := fmt.Sprintf(pingLine, 7)
	s, _, out := testSession(t, "", handover{
		Initialize: []byte(initializeLine),
		Listens:    [][]byte{fmt.Appendf(nil, listenLine, 1), fmt.Appendf(nil, listenLine, 2), fmt.Appendf(nil, listenLine, 3)},
		Pending:    []byte(initializedLine + ping),
	})
	lines := make(chan string)
	go func() {
		defer close(lines)
		buf := make([]byte, 4096)
		for {
			n, err := s.Read(buf)
			if errors.Is(err, io.EOF) {
				return
			}
			if err != nil {
				t.Error(err)
				return
			}
			lines <- string(buf[:n])
		}
	}()
	expect := func(want string) {
		t.Helper()
		if got := <-lines; got != want {
			t.Fatalf("read %q, want %q", got, want)
		}
		if want == initializedLine || want == ping {
			return
		}
		select {
		case got := <-lines:
			t.Fatalf("read %q before %q was settled", got, want)
		case <-time.After(20 * time.Millisecond):
		}
	}
	expect(initializeLine)
	answer(t, s, 0)
	expect(fmt.Sprintf(listenLine, 1))
	acknowledge(t, s, 9, true)
	acknowledge(t, s, 1, true)
	expect(fmt.Sprintf(listenLine, 2))
	acknowledge(t, s, 2, false)
	expect(fmt.Sprintf(listenLine, 3))
	answer(t, s, 3)
	expect(initializedLine)
	expect(ping)
	answer(t, s, 7)
	acknowledge(t, s, 1, true)
	want := changedLine + fmt.Sprintf(ackLine, 9, true) + fmt.Sprintf(taggedLine, 1) +
		fmt.Sprintf(answerLine, 3) + fmt.Sprintf(answerLine, 7) + fmt.Sprintf(ackLine, 1, true)
	if got := out.String(); got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestCancelledSubscriptionIsNotHandedOver(t *testing.T) {
	ping := fmt.Sprintf(pingLine, 2)
	s, m, _ := testSession(t, fmt.Sprintf(listenLine, 1)+fmt.Sprintf(cancelLine, 1)+ping+ping, handover{})
	readLine(t, s)
	acknowledge(t, s, 1, true)
	readLine(t, s)
	install(t, s.self.path, "new")
	readLine(t, s)
	if len(m.taken) != 0 {
		t.Fatal("moved before the cancelled subscription was answered")
	}
	answer(t, s, 1)
	answer(t, s, 2)
	readLine(t, s)
	if len(m.taken) != 1 || len(m.taken[0].Listens) != 0 {
		t.Fatalf("moves = %+v, want one without subscriptions", m.taken)
	}
}

func TestReusedIDKeepsItsSubscription(t *testing.T) {
	listen := fmt.Sprintf(listenLine, 1)
	s, m, _ := testSession(t, listen+fmt.Sprintf(pingLine, 1)+fmt.Sprintf(pingLine, 2), handover{})
	readLine(t, s)
	acknowledge(t, s, 1, true)
	readLine(t, s)
	install(t, s.self.path, "new")
	readLine(t, s)
	if len(m.taken) != 1 || string(slices.Concat(m.taken[0].Listens...)) != listen {
		t.Fatalf("moves = %+v, want one with the subscription", m.taken)
	}
}

func TestSecondInitializeReplacesTheFirst(t *testing.T) {
	again := strings.Replace(initializeLine, `"id":0`, `"id":5`, 1)
	ping := fmt.Sprintf(pingLine, 6)
	s, m, _ := testSession(t, initializeLine+initializedLine+again+ping, handover{})
	readLine(t, s)
	answer(t, s, 0)
	readLine(t, s)
	readLine(t, s)
	answer(t, s, 5)
	install(t, s.self.path, "new")
	readLine(t, s)
	if len(m.taken) != 1 || string(m.taken[0].Initialize) != again || string(m.taken[0].Pending) != ping {
		t.Fatalf("moves = %+v, want the second initialize and no old notice", m.taken)
	}
}

func TestResumedSessionMovesOnlyWithAllPendingInput(t *testing.T) {
	lines := make([]string, 500)
	for id := range lines {
		lines[id] = fmt.Sprintf(pingLine, id)
	}
	s, m, _ := testSession(t, "", handover{Pending: []byte(strings.Join(lines, ""))})
	install(t, s.self.path, "new")
	for id, line := range lines {
		if got := readLine(t, s); got != line {
			t.Fatalf("read %q, want %q", got, line)
		}
		if len(m.taken) == 1 {
			if got, want := string(m.taken[0].Pending), strings.Join(lines[id:], ""); got != want {
				t.Fatalf("moved with %d bytes of input, want %d", len(got), len(want))
			}
			return
		}
		answer(t, s, id)
	}
	t.Fatal("never moved")
}

func TestReplayToleratesConcurrentOutput(t *testing.T) {
	listens := make([][]byte, 50)
	for id := range listens {
		listens[id] = fmt.Appendf(nil, listenLine, id)
	}
	s, _, _ := testSession(t, "", handover{Listens: listens})
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				if _, err := fmt.Fprintf(s, answerLine, 99); err != nil {
					t.Error(err)
					return
				}
			}
		}
	}()
	for id := range listens {
		readLine(t, s)
		acknowledge(t, s, id, true)
	}
	close(stop)
	<-stopped
}

func TestSessionPassesOnMessagesItCannotRead(t *testing.T) {
	s, _, out := testSession(t, "", handover{})
	want := `{"jsonrpc":"2.0","id":true,"result":{}}` + "\n" +
		strings.Replace(ackLine, `%d`, `[1]`, 1) + "not json\n"
	want = strings.Replace(want, "%t", "true", 1)
	for line := range strings.Lines(want) {
		if n, err := io.WriteString(s, line); err != nil || n != len(line) {
			t.Fatalf("write %q = %d, %v", line, n, err)
		}
	}
	if out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}
}

func TestHandoverLeavesNothingBehind(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	want := handover{Initialize: []byte(initializeLine), Listens: [][]byte{[]byte("listen")}, Pending: []byte("pending")}
	fd, err := want.store()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(handoverEnv, strconv.Itoa(fd))
	got, err := receiveHandover()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("received %+v, want %+v", got, want)
	}
	if _, set := os.LookupEnv(handoverEnv); set {
		t.Error("child processes inherit the handover variable")
	}
	var stat syscall.Stat_t
	if err := syscall.Fstat(fd, &stat); !errors.Is(err, syscall.EBADF) {
		t.Errorf("descriptor still open: %v", err)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("left %v, %v", left, err)
	}
}

func TestStopSignalDuringAHandover(t *testing.T) {
	installed := buildBinary(t, "1.0.0")
	started := filepath.Join(t.TempDir(), "started")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, installed, "-no-cache")
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := stderrFile(t)
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := stdioClient{t: t, in: in, out: bufio.NewReader(out), stderr: stderr}
	c.send(fmt.Sprintf(listenLine, 1))
	c.expect(1, fmt.Sprintf(ackLine, 1, true))
	slow := "#!/bin/sh\ntouch '" + started + "'\nsleep 4\necho " + handoverFormat + "\n"
	if err := os.WriteFile(installed+".new", []byte(slow), 0o700); err != nil { //nolint:gosec // executable test script
		t.Fatal(err)
	}
	if err := os.Rename(installed+".new", installed); err != nil {
		t.Fatal(err)
	}
	for id := 2; ; id++ {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("the new binary was never probed")
		}
		c.send(fmt.Sprintf(discoverLine, id))
		time.Sleep(100 * time.Millisecond)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	signalled := time.Now()
	if _, err := io.Copy(io.Discard, out); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		t.Fatalf("ignored the stop signal: %v\n%s", err, c.logs())
	}
	if took := time.Since(signalled); took > 3*time.Second {
		t.Errorf("stopped after %s", took)
	}
}

func TestSessionMatchesEquivalentIDs(t *testing.T) {
	for asked, answered := range map[string]string{"1.0": "1", "1e2": "100", `"a\u0062"`: `"ab"`} {
		request := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":"ping"}`+"\n", asked)
		s, m, _ := testSession(t, request+fmt.Sprintf(pingLine, 2), handover{})
		readLine(t, s)
		if _, err := fmt.Fprintf(s, `{"jsonrpc":"2.0","id":%s,"result":{}}`+"\n", answered); err != nil {
			t.Fatal(err)
		}
		install(t, s.self.path, "new")
		readLine(t, s)
		if len(m.taken) != 1 {
			t.Errorf("id %s stayed open after answer %s", asked, answered)
		}
	}
}

func TestResumedSessionReleasesPendingInput(t *testing.T) {
	var s *session
	retained := memtest.Retained(func() {
		pending := append(bytes.Repeat([]byte("x"), 8<<20), '\n')
		var err error
		if s, err = newSession(strings.NewReader(""), io.Discard, binary{}, handover{Pending: pending}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(make([]byte, 9<<20)); err != nil {
			t.Fatal(err)
		}
	})
	if retained > 256<<10 {
		t.Errorf("resumed session retains %d bytes of read input", retained)
	}
	runtime.KeepAlive(s)
}

func TestSessionTellsLargeIDsApart(t *testing.T) {
	const id = 1 << 53
	s, m, _ := testSession(t, fmt.Sprintf(pingLine+pingLine+pingLine, id, id+1, 1), handover{})
	readLine(t, s)
	readLine(t, s)
	answer(t, s, id)
	install(t, s.self.path, "new")
	readLine(t, s)
	if len(m.taken) != 0 {
		t.Fatal("moved while a request was open")
	}
}

func TestSessionIgnoresABinaryOverwrittenInPlace(t *testing.T) {
	s, m, _ := testSession(t, fmt.Sprintf(pingLine, 1), handover{})
	if err := os.WriteFile(s.self.path, []byte("longer than before"), 0o600); err != nil {
		t.Fatal(err)
	}
	readLine(t, s)
	if len(m.taken) != 0 {
		t.Fatal("ran a binary the old process still maps")
	}
}

func TestSessionServesWithoutItsOwnBinary(t *testing.T) {
	s, m, _ := testSession(t, fmt.Sprintf(pingLine, 1), handover{})
	s.self.file = nil
	if got := readLine(t, s); got != fmt.Sprintf(pingLine, 1) || len(m.taken) != 0 {
		t.Fatalf("read %q after %d moves", got, len(m.taken))
	}
}

func TestSessionRetainsNoTraffic(t *testing.T) {
	var s *session
	reader, writer := io.Pipe()
	body := strings.Repeat("x", 1<<20)
	retained := memtest.Retained(func() {
		var err error
		if s, err = newSession(reader, io.Discard, binary{}, handover{}); err != nil {
			t.Fatal(err)
		}
		s.self.path = filepath.Join(t.TempDir(), "absent")
		buf := make([]byte, 2<<20)
		for id := range 20 {
			go func() {
				if _, err := fmt.Fprintf(writer, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"body":%q}}`+"\n", id, body); err != nil {
					t.Error(err)
				}
			}()
			if _, err := s.Read(buf); err != nil {
				t.Fatal(err)
			}
			answer(t, s, id)
		}
	})
	if retained > 256<<10 {
		t.Errorf("session retains %d bytes after 20 MiB of requests", retained)
	}
	runtime.KeepAlive(s)
	runtime.KeepAlive(body)
}

func TestHandoverRefusesAnUnsupportedBinary(t *testing.T) {
	for name, script := range map[string]string{
		"older release": "#!/bin/sh\necho 'flag provided but not defined' >&2\nexit 2\n",
		"other format":  "#!/bin/sh\necho 999\n",
		"dropped flag":  "#!/bin/sh\n[ $# = 1 ] && echo 1 || exit 2\n",
		"swapped file":  "#!/bin/sh\nmv \"$0.next\" \"$0\"\necho 1\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "demarkus-mcp")
			for file, content := range map[string]string{path: script, path + ".next": "#!/bin/sh\nexit 3\n"} {
				if err := os.WriteFile(file, []byte(content), 0o700); err != nil { //nolint:gosec // executable stub
					t.Fatal(err)
				}
			}
			file, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := (handover{}).exec(t.Context(), binary{path: path, file: file}); err == nil {
				t.Fatal("handed over to a binary that cannot resume")
			}
		})
	}
}

type stdioClient struct {
	t      *testing.T
	in     io.WriteCloser
	out    *bufio.Reader
	stderr *os.File
}

func (c stdioClient) logs() string {
	c.t.Helper()
	logs, err := os.ReadFile(c.stderr.Name())
	if err != nil {
		c.t.Fatal(err)
	}
	return string(logs)
}

func stderrFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	})
	return f
}

func (c stdioClient) send(line string) {
	c.t.Helper()
	if _, err := io.WriteString(c.in, line); err != nil {
		c.t.Fatal(err)
	}
}

func (c stdioClient) receive(count int) string {
	c.t.Helper()
	var all strings.Builder
	for range count {
		line, err := c.out.ReadString('\n')
		if err != nil {
			c.t.Fatalf("read: %v after %q\n%s", err, all.String(), c.logs())
		}
		all.WriteString(line)
	}
	return all.String()
}

func (c stdioClient) expect(count int, wants ...string) {
	c.t.Helper()
	got := c.receive(count)
	for _, want := range wants {
		if strings.Count(got, want) != 1 {
			c.t.Fatalf("want %s once in %s\n%s", want, got, c.logs())
		}
	}
}

func (c stdioClient) sendUntilMoved(request, notice string) {
	c.t.Helper()
	for id := 100; ; id += 2 {
		c.send(fmt.Sprintf(request, id) + fmt.Sprintf(request, id+1))
		got := c.receive(2)
		moved := strings.Contains(got, notice)
		if moved {
			got += c.receive(1)
		}
		for _, answered := range []int{id, id + 1} {
			if strings.Count(got, fmt.Sprintf(`"id":%d,"result"`, answered)) != 1 {
				c.t.Fatalf("want one answer to %d in %s\n%s", answered, got, c.logs())
			}
		}
		if moved {
			return
		}
		time.Sleep(time.Duration(id) * time.Millisecond)
	}
}

func TestReplacedBinaryTakesOverTheSession(t *testing.T) {
	const (
		legacyToolList = `{"jsonrpc":"2.0","id":%d,"method":"tools/list"}` + "\n"
		toolList       = `{"jsonrpc":"2.0","id":%d,"method":"tools/list","params":{` + modernMeta + `}}` + "\n"
	)
	for _, tt := range []struct {
		name string
		run  func(c stdioClient, replace func())
	}{
		{"initialize", func(c stdioClient, replace func()) {
			c.send(initializeLine)
			c.expect(1, `"version":"1.0.0"`)
			c.send(initializedLine)
			replace()
			c.sendUntilMoved(legacyToolList, changedLine)
			c.send(strings.Replace(initializeLine, `"id":0`, `"id":3`, 1))
			c.expect(1, `"version":"2.0.0"`)
		}},
		{"open subscription", func(c stdioClient, replace func()) {
			c.send(fmt.Sprintf(discoverLine, 0))
			c.expect(1, `"version":"1.0.0"`)
			c.send(fmt.Sprintf(listenLine, 1))
			c.expect(1, fmt.Sprintf(ackLine, 1, true))
			replace()
			c.sendUntilMoved(toolList, fmt.Sprintf(taggedLine, 1))
			c.send(fmt.Sprintf(discoverLine, 3))
			c.expect(1, `"version":"2.0.0"`)
			c.send(fmt.Sprintf(cancelLine, 1))
			c.expect(1, `"id":1,"result"`)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			installed, released := buildBinary(t, "1.0.0"), buildBinary(t, "2.0.0")
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, installed, "-no-cache")
			cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
			stderr := stderrFile(t)
			cmd.Stderr = stderr
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			c := stdioClient{t: t, in: in, out: bufio.NewReader(out), stderr: stderr}
			tt.run(c, func() {
				if err := os.Rename(released, installed); err != nil {
					t.Fatal(err)
				}
			})
			if err := in.Close(); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("exit: %v\n%s", err, c.logs())
			}
		})
	}
}
