package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

const (
	handoverEnv    = "DEMARKUS_MCP_HANDOVER_FD"
	handoverFormat = "1"
	probeTimeout   = 5 * time.Second

	listenMethod  = "subscriptions/listen"
	listeningNote = "notifications/subscriptions/acknowledged"
	toolsNote     = "notifications/tools/list_changed"
	toolsChanged  = `{"jsonrpc":"2.0","method":"` + toolsNote + `"}` + "\n"
)

type handover struct {
	Initialize []byte
	Listens    [][]byte
	Pending    []byte
}

func receiveHandover() (handover, error) {
	var h handover
	raw := os.Getenv(handoverEnv)
	if raw == "" {
		return h, nil
	}
	if err := os.Unsetenv(handoverEnv); err != nil {
		return h, err
	}
	fd, err := strconv.ParseUint(raw, 10, 31)
	if err != nil {
		return h, fmt.Errorf("%s: %w", handoverEnv, err)
	}
	f := os.NewFile(uintptr(fd), "handover")
	err = errors.Join(json.NewDecoder(f).Decode(&h), f.Close())
	return h, err
}

func (h handover) store() (fd int, err error) {
	f, err := os.CreateTemp("", "demarkus-mcp-")
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if err := os.Remove(f.Name()); err != nil {
		return 0, err
	}
	if err := json.NewEncoder(f).Encode(h); err != nil {
		return 0, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	return syscall.Dup(int(f.Fd()))
}

func (h handover) exec(ctx context.Context, next binary) error {
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	probe := exec.CommandContext(probeCtx, next.path, append([]string{"-handover-format"}, os.Args[1:]...)...) //nolint:gosec // this process's own installed path
	probe.WaitDelay = time.Second
	out, err := probe.Output()
	if err != nil {
		return fmt.Errorf("probe: %w", err)
	}
	if format := strings.TrimSpace(string(out)); format != handoverFormat {
		return fmt.Errorf("handover format %q, want %q", format, handoverFormat)
	}
	fd, err := h.store()
	if err != nil {
		return fmt.Errorf("store session: %w", err)
	}
	if err := errors.Join(ctx.Err(), next.unchanged()); err != nil {
		return errors.Join(err, syscall.Close(fd))
	}
	err = syscall.Exec(next.path, os.Args, append(os.Environ(), handoverEnv+"="+strconv.Itoa(fd))) //nolint:gosec // this process's own installed path
	return errors.Join(fmt.Errorf("exec: %w", err), syscall.Close(fd))
}

type envelope struct {
	ID     mcp.RequestId `json:"id"`
	Method string        `json:"method"`
}

func (e envelope) request() bool { return e.Method != "" && !e.ID.IsNil() }

func parseEnvelope(line []byte) (e envelope, err error) {
	err = json.Unmarshal(line, &e)
	return e, err
}

type outgoing struct {
	settles   mcp.RequestId
	listening bool
	changed   []byte
}

func parseOutgoing(line []byte) (outgoing, error) {
	e, err := parseEnvelope(line)
	switch {
	case err != nil:
		return outgoing{}, err
	case e.Method == listeningNote:
		return parseListening(line)
	case e.Method != "":
		return outgoing{}, nil
	}
	return outgoing{settles: e.ID}, nil
}

type notice struct {
	JSONRPC string       `json:"jsonrpc"`
	Method  string       `json:"method"`
	Params  noticeParams `json:"params"`
}

type noticeParams struct {
	Meta json.RawMessage `json:"_meta"`
}

func parseListening(line []byte) (outgoing, error) {
	var ack struct {
		Params struct {
			noticeParams
			Notifications struct {
				ToolsListChanged bool `json:"toolsListChanged"`
			} `json:"notifications"`
		} `json:"params"`
	}
	var meta struct {
		ID mcp.RequestId `json:"io.modelcontextprotocol/subscriptionId"`
	}
	if err := json.Unmarshal(line, &ack); err != nil {
		return outgoing{}, err
	}
	if err := json.Unmarshal(ack.Params.Meta, &meta); err != nil {
		return outgoing{}, err
	}
	m := outgoing{settles: meta.ID, listening: true}
	if !ack.Params.Notifications.ToolsListChanged {
		return m, nil
	}
	var changed bytes.Buffer
	if err := json.NewEncoder(&changed).Encode(notice{JSONRPC: "2.0", Method: toolsNote, Params: ack.Params.noticeParams}); err != nil {
		return outgoing{}, err
	}
	m.changed = changed.Bytes()
	return m, nil
}

type binary struct {
	path string
	file os.FileInfo
}

func runningBinary() (binary, error) {
	path, err := os.Executable()
	if err != nil {
		return binary{}, err
	}
	file, err := os.Stat(path)
	return binary{path: path, file: file}, err
}

func (b binary) unchanged() error {
	file, err := os.Stat(b.path)
	if err == nil && !os.SameFile(file, b.file) {
		err = errors.New("installed binary changed after the probe")
	}
	return err
}

type openRequest struct {
	listen    []byte
	listening bool
}

type replay struct {
	line []byte
	envelope
}

type session struct {
	self binary
	move func(h handover, next binary) error

	replays []replay
	pending *bytes.Reader
	in      *bufio.Reader
	line    []byte

	outMu    sync.Mutex
	out      io.Writer
	replayed chan struct{}
	awaited  envelope

	mu          sync.Mutex
	open        map[string]*openRequest
	initialize  []byte
	initialized []byte
}

func newSession(in io.Reader, out io.Writer, self binary, h handover) (*session, error) {
	s := &session{
		self:     self,
		pending:  bytes.NewReader(h.Pending),
		out:      out,
		replayed: make(chan struct{}),
		open:     map[string]*openRequest{},
	}
	close(s.replayed)
	s.in = bufio.NewReader(io.MultiReader(s.pending, in))
	lines := h.Listens
	if len(h.Initialize) > 0 {
		lines = slices.Insert(lines, 0, h.Initialize)
	}
	for _, line := range lines {
		e, err := parseEnvelope(line)
		if err != nil {
			return nil, fmt.Errorf("handover request: %w", err)
		}
		if !e.request() {
			return nil, errors.New("handover carries a message that is no request")
		}
		s.replays = append(s.replays, replay{line: line, envelope: e})
	}
	return s, nil
}

func (s *session) Read(p []byte) (int, error) {
	if len(s.line) == 0 {
		line, err := s.next()
		if len(line) == 0 {
			return 0, err
		}
		s.line = line
	}
	n := copy(p, s.line)
	if s.line = s.line[n:]; len(s.line) == 0 {
		s.line = nil
	}
	return n, nil
}

func (s *session) next() ([]byte, error) {
	<-s.replayed
	if len(s.replays) > 0 {
		first := s.replays[0]
		s.replays = slices.Delete(s.replays, 0, 1)
		s.await(first.envelope)
		s.track(first.line, first.envelope)
		return first.line, nil
	}
	line, err := s.in.ReadBytes('\n')
	if len(line) == 0 {
		return nil, err
	}
	s.handOver(line)
	if s.pending.Len() == 0 {
		s.pending.Reset(nil)
	}
	if e, err := parseEnvelope(line); err == nil {
		s.track(line, e)
	}
	return line, nil
}

func (s *session) await(e envelope) {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	s.awaited, s.replayed = e, make(chan struct{})
}

func (s *session) track(line []byte, e envelope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch e.Method {
	case "initialize":
		s.initialize, s.initialized = line, nil
	case "notifications/initialized":
		s.initialized = line
	case "notifications/cancelled":
		s.cancel(line)
	}
	if !e.request() || s.open[e.ID.String()] != nil {
		return
	}
	opened := &openRequest{}
	if e.Method == listenMethod {
		opened.listen = line
	}
	s.open[e.ID.String()] = opened
}

func (s *session) cancel(line []byte) {
	var note struct {
		Params struct {
			RequestID mcp.RequestId `json:"requestId"`
		} `json:"params"`
	}
	if err := json.Unmarshal(line, &note); err != nil {
		log.Printf("read the cancelled request: %v", err)
		return
	}
	if request := s.open[note.Params.RequestID.String()]; request != nil {
		*request = openRequest{}
	}
}

func (s *session) listens() (lines [][]byte, idle bool) {
	for _, request := range s.open {
		if !request.listening {
			return nil, false
		}
		lines = append(lines, request.listen)
	}
	return lines, true
}

func (s *session) handOver(line []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	listens, idle := s.listens()
	if !idle || s.pending.Len() > 0 || s.self.file == nil {
		return
	}
	installed, err := os.Stat(s.self.path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		log.Printf("check for a newer binary: %v", err)
		return
	}
	if os.SameFile(installed, s.self.file) || !s.outMu.TryLock() {
		return
	}
	defer s.outMu.Unlock()
	s.self.file = installed
	unread, err := s.in.Peek(s.in.Buffered())
	if err == nil {
		err = s.move(handover{Initialize: s.initialize, Listens: listens, Pending: slices.Concat(s.initialized, line, unread)}, s.self)
	}
	if err != nil {
		log.Printf("staying on version %s, reconnect to use the installed binary: %v", version, err)
	}
}

func (s *session) Write(p []byte) (int, error) {
	m, err := parseOutgoing(p)
	if err != nil {
		log.Printf("pass on a message as it is: %v", err)
	}

	s.outMu.Lock()
	defer s.outMu.Unlock()
	replayed := !m.settles.IsNil() && m.settles.String() == s.awaited.ID.String()
	line := p
	switch {
	case replayed && m.listening:
		line = m.changed
	case replayed && s.awaited.Method == "initialize":
		line = []byte(toolsChanged)
	}
	if !m.settles.IsNil() {
		s.settle(m.settles, m.listening)
	}
	if len(line) > 0 {
		if _, err := s.out.Write(line); err != nil {
			return 0, err
		}
	}
	if replayed {
		s.awaited = envelope{}
		close(s.replayed)
	}
	return len(p), nil
}

func (s *session) settle(id mcp.RequestId, listening bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !listening {
		delete(s.open, id.String())
		return
	}
	if request := s.open[id.String()]; request != nil {
		request.listening = request.listen != nil
	}
}

func serve(server *mcpserver.MCPServer, self binary, h handover) error {
	s, err := newSession(os.Stdin, os.Stdout, self, h)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	s.move = func(h handover, next binary) error { return h.exec(ctx, next) }
	return mcpserver.NewStdioServer(server).Listen(ctx, s, s)
}
