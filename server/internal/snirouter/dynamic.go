package snirouter

import (
	"crypto/tls"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/latebit-io/demarkus/server/internal/quicserve"
	"github.com/quic-go/quic-go"
)

// Dynamic is an atomically swappable Router: the QUIC listener keeps one
// selector and handshake hook for life while the world set changes
// underneath. Swap validates before publishing, so routing never breaks.
type Dynamic struct {
	swapMu  sync.Mutex
	current atomic.Pointer[Router]
}

// NewDynamic builds a Dynamic router from the initial mappings.
func NewDynamic(mappings []Mapping) (*Dynamic, error) {
	dynamic := &Dynamic{}
	if err := dynamic.Swap(mappings); err != nil {
		return nil, err
	}
	return dynamic, nil
}

// Swap atomically replaces the mapping set. On error the previous set
// stays live.
func (d *Dynamic) Swap(mappings []Mapping) error {
	return d.SwapWith(mappings, func() error { return nil })
}

// SwapWith publishes the mapping set once commit succeeds.
func (d *Dynamic) SwapWith(mappings []Mapping, commit func() error) error {
	router, err := New(mappings)
	if err != nil {
		return err
	}
	d.swapMu.Lock()
	defer d.swapMu.Unlock()
	if err := commit(); err != nil {
		return err
	}
	d.current.Store(router)
	return nil
}

// Selector returns a stable quicserve selector backed by the current set.
func (d *Dynamic) Selector() quicserve.Selector {
	return d.Select
}

// Select routes against the mapping set current at call time.
func (d *Dynamic) Select(connection *quic.Conn) (quicserve.Endpoint, error) {
	if connection == nil {
		return nil, errors.New("snirouter: QUIC connection is nil")
	}
	return d.Lookup(connection.ConnectionState().TLS.ServerName)
}

// HandshakeHook mirrors Router.HandshakeHook against the current set.
func (d *Dynamic) HandshakeHook(config *tls.Config) (func(*tls.ClientHelloInfo) (*tls.Config, error), error) {
	return handshakeHook(config, d.Lookup)
}

// Lookup routes serverName against the mapping set current at call time;
// an in-process caller reaches a world's endpoint through it without a
// connection.
func (d *Dynamic) Lookup(serverName string) (quicserve.Endpoint, error) {
	router := d.current.Load()
	if router == nil {
		return nil, errors.New("snirouter: no mappings published")
	}
	return router.lookup(serverName)
}
