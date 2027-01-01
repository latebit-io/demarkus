package fetch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/quic-go/quic-go"
)

const shareWait = 250 * time.Millisecond

var errClientClosed = errors.New("client is closed")

type sharedDial struct {
	started time.Time
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	conn    *quic.Conn
	err     error
}

func (d *sharedDial) settle(conn *quic.Conn, err error) {
	d.conn, d.err = conn, err
	d.cancel()
	close(d.done)
}

func (c *Client) acquire(ctx context.Context, host string) (*quic.Conn, error) {
	arrived := time.Now()
	conn, d, err := c.claim(ctx, host)
	for d != nil {
		older := d.started.Before(arrived)
		var overdue <-chan time.Time
		if older {
			overdue = time.After(time.Until(d.started.Add(shareWait)))
		}
		select {
		case <-d.done:
		case <-overdue:
			if next := c.switchDial(ctx, host, d); next != nil {
				d = next
				continue
			}
		case <-ctx.Done():
			c.abandonDial(host, d)
			return nil, c.dialError(host, context.Cause(ctx))
		}
		if d.err == nil || !older {
			return d.conn, d.err
		}
		conn, d, err = c.claim(ctx, host)
	}
	return conn, err
}

func (c *Client) claim(ctx context.Context, host string) (*quic.Conn, *sharedDial, error) {
	c.mu.Lock()
	for conn := c.conns[host]; conn != nil; conn = c.conns[host] {
		if conn.Context().Err() == nil {
			c.inflight[conn]++
			c.unparkLocked(conn)
			c.mu.Unlock()
			return conn, nil, nil
		}
		c.mu.Unlock()
		c.evict(host, conn)
		c.mu.Lock()
	}
	defer c.mu.Unlock()
	if c.closed {
		return nil, nil, errClientClosed
	}
	return nil, c.joinDialLocked(ctx, host), nil
}

func (c *Client) joinDialLocked(ctx context.Context, host string) *sharedDial {
	if running := c.dials[host]; len(running) > 0 {
		if latest := running[len(running)-1]; time.Since(latest.started) < shareWait {
			latest.waiters++
			return latest
		}
	}
	dialCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.opts.DialTimeout)
	d := &sharedDial{started: time.Now(), done: make(chan struct{}), cancel: cancel, waiters: 1}
	c.dials[host] = append(c.dials[host], d)
	go func() {
		conn, err := c.dial(dialCtx, host)
		c.finishDial(host, d, conn, err)
	}()
	return d
}

func (c *Client) switchDial(ctx context.Context, host string, d *sharedDial) (next *sharedDial) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Contains(c.dials[host], d) {
		return nil
	}
	d.waiters--
	return c.joinDialLocked(ctx, host)
}

func (c *Client) abandonDial(host string, d *sharedDial) {
	c.mu.Lock()
	running := slices.Contains(c.dials[host], d)
	if running {
		d.waiters--
		c.cancelUnwaitedLocked(host)
	}
	c.mu.Unlock()
	if !running && d.conn != nil {
		c.release(host, d.conn)
	}
}

func (c *Client) cancelUnwaitedLocked(host string) {
	running := c.dials[host]
	if slices.ContainsFunc(running, func(d *sharedDial) bool { return d.waiters > 0 }) {
		return
	}
	delete(c.dials, host)
	for _, d := range running {
		d.cancel()
	}
}

func (c *Client) finishDial(host string, d *sharedDial, conn *quic.Conn, err error) {
	c.mu.Lock()
	running := c.dials[host]
	awaited := slices.Contains(running, d)
	switch {
	case awaited && err != nil:
		c.dials[host] = slices.DeleteFunc(running, func(other *sharedDial) bool { return other == d })
		c.cancelUnwaitedLocked(host)
		d.settle(nil, err)
	case awaited:
		delete(c.dials, host)
		c.conns[host] = conn
		for _, waiting := range running {
			c.inflight[conn] += waiting.waiters
			waiting.settle(conn, nil)
		}
	}
	c.mu.Unlock()
	if !awaited && conn != nil {
		c.closeConn(conn)
	}
}

func (c *Client) dial(ctx context.Context, host string) (*quic.Conn, error) {
	endpoint := c.endpoint(host)
	tlsConf := c.tlsConf.Clone()
	tlsConf.InsecureSkipVerify = tlsConf.InsecureSkipVerify || endpoint.Insecure
	tlsConf.ServerName = endpoint.ServerName
	conn, err := quic.DialAddr(ctx, endpoint.DialAddress, tlsConf, c.quicConf)
	if err != nil {
		return nil, c.dialError(host, err)
	}
	return conn, nil
}

func (c *Client) endpoint(host string) Endpoint {
	endpoint := c.opts.Endpoints[host]
	if endpoint.DialAddress == "" {
		endpoint.DialAddress = host
	}
	if endpoint.ServerName == "" {
		endpoint.ServerName = AuthorityHostname(host)
	}
	return endpoint
}

func (c *Client) dialError(host string, err error) error {
	if address := c.endpoint(host).DialAddress; address != host {
		return fmt.Errorf("dial %s via %s: %w", host, address, err)
	}
	return fmt.Errorf("dial %s: %w", host, err)
}
