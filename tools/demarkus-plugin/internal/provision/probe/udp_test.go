package probe_test

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/provision/probe"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/provision/provisiontest"
)

func TestMain(m *testing.M) { provisiontest.Main(m) }

func TestWaitUDPRequiresLocalSocketOwnership(t *testing.T) {
	port := provisiontest.FreePort(t)
	owner := provisiontest.StartServer(t, provisiontest.BuildStub(t), provisiontest.ServerArgs{Root: t.TempDir(), Port: port})
	client, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	}()
	local := client.LocalAddr().(*net.UDPAddr).Port
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := probe.WaitUDP(ctx, os.Getpid(), local); err != nil {
		t.Fatal(err)
	}
	candidate := os.Getpid()
	got, err := probe.WaitServer(ctx, port, func() int {
		pid := candidate
		candidate = owner
		return pid
	})
	if err != nil || got != owner {
		t.Fatalf("replacement server = %d, %v, want %d", got, err, owner)
	}
	if got, err := probe.WaitServer(ctx, 0, func() int { return owner }); err != nil || got != owner {
		t.Fatalf("server with unknown port = %d, %v, want %d", got, err, owner)
	}
	cancel()
	for _, tc := range []struct{ pid, port int }{{os.Getpid(), port}, {owner, local}} {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		err := probe.WaitUDP(ctx, tc.pid, tc.port)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("foreign UDP socket %+v reported ready: %v", tc, err)
		}
	}
	if err := probe.WaitUDP(ctx, owner, port); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled wait: %v", err)
	}
}
