package knowledge

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
	"golang.org/x/oauth2"
)

// Reader owns one authenticated MCP session across page reads.
type Reader struct {
	system   System
	lifetime context.Context
	stop     context.CancelFunc
	gate     chan struct{}
	conn     *client.Client
	token    string
	retryAt  atomic.Pointer[time.Time]
}

// NewReader opens a session lazily on the first read.
func (s System) NewReader() *Reader {
	ctx, stop := context.WithCancel(context.Background())
	return &Reader{system: s, lifetime: ctx, stop: stop, gate: make(chan struct{}, 1)}
}

// Origin identifies the selected gateway.
func (b *Reader) Origin() string { return b.system.Origin() }

// Close cancels navigation and waits for any pending rotation.
func (b *Reader) Close() error {
	b.stop()
	b.gate <- struct{}{}
	defer func() { <-b.gate }()
	return b.disconnect()
}

func (b *Reader) disconnect() error {
	if b.conn == nil {
		return nil
	}
	c := b.conn
	b.conn = nil
	b.token = ""
	return c.Close()
}

// Read runs a single command with its own session.
func (s System) Read(ctx context.Context, r Request) (text string, err error) {
	b := s.NewReader()
	defer func() { err = errors.Join(err, b.Close()) }()
	return b.Read(ctx, r)
}

// Read reuses the session while its credential remains valid.
func (b *Reader) Read(ctx context.Context, r Request) (string, error) {
	return b.run(ctx, r, readPage)
}

type readFunc func(context.Context, *client.Client, string, map[string]any) (string, error)

func (b *Reader) run(ctx context.Context, r Request, read readFunc) (string, error) {
	tool, args, err := r.tool()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	stop := context.AfterFunc(b.lifetime, cancel)
	defer stop()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case b.gate <- struct{}{}:
	}
	defer func() { <-b.gate }()
	if err := b.lifetime.Err(); err != nil {
		return "", err
	}
	token, err := b.system.bearer(ctx, r.LoginID)
	if errors.Is(err, ErrLoginChanged) {
		return "", errors.Join(err, b.disconnect())
	}
	if err != nil {
		return "", err
	}
	if err := b.connect(ctx, token); err != nil {
		return "", err
	}
	text, err := read(ctx, b.conn, tool, args)
	if !errors.Is(err, transport.ErrSessionTerminated) {
		return text, err
	}
	if err := b.disconnect(); err != nil {
		return "", err
	}
	if err := b.connect(ctx, token); err != nil {
		return "", err
	}
	return read(ctx, b.conn, tool, args)
}

func (b *Reader) connect(ctx context.Context, token string) error {
	if b.conn != nil && b.token == token {
		return nil
	}
	if err := b.disconnect(); err != nil {
		return err
	}
	hc := httpClient()
	auth := &oauth2.Transport{Source: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})}
	hc.Transport = &retryTransport{base: auth, retryAt: &b.retryAt}
	stream, err := transport.NewStreamableHTTP(b.Origin()+"/mcp", transport.WithHTTPBasicClient(hc))
	if err != nil {
		return err
	}
	c := client.NewClient(stream, client.WithDiscoverTimeout(hc.Timeout))
	if err := c.Start(ctx); err != nil {
		return errors.Join(err, c.Close())
	}
	var init mcp.InitializeRequest
	init.Params.ClientInfo = mcp.Implementation{Name: "demarkus-terminal", Version: "1"}
	handshake, cancel := context.WithTimeout(ctx, hc.Timeout)
	defer cancel()
	if _, err := c.Initialize(handshake, init); err != nil {
		return errors.Join(fmt.Errorf("connect to %s: %w", b.Origin(), err), c.Close())
	}
	b.conn, b.token = c, token
	return nil
}
