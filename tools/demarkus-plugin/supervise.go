package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

const (
	setupBudget = 300 * time.Second
	writeBudget = 12 * time.Second
	killGrace   = 2 * time.Second
)

func supervise(ctx context.Context, cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = killGrace
	signalGroup := func(sig syscall.Signal) error {
		err := syscall.Kill(-cmd.Process.Pid, sig)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.Cancel = func() error { return signalGroup(syscall.SIGTERM) }
	err := cmd.Run()
	if cmd.Process != nil && (err != nil || ctx.Err() != nil) {
		if killErr := signalGroup(syscall.SIGKILL); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
			err = errors.Join(err, killErr)
		}
	}
	if ctx.Err() != nil {
		return errors.Join(ctx.Err(), err)
	}
	return err
}

func runHelper(args []string, budget time.Duration, input io.Reader, output io.Writer) error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	parent, stop := signal.NotifyContext(context.Background(), syscall.SIGHUP, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...) //nolint:gosec // Only relaunch this executable.
	cmd.Stdin = input
	cmd.Stdout = output
	cmd.Stderr = os.Stderr
	return supervise(ctx, cmd)
}

func prepareMemory(configuredOnly bool) error {
	args := []string{"provision"}
	if configuredOnly {
		args = append(args, "if-configured")
	}
	err := runHelper(args, setupBudget, nil, os.Stderr)
	if errors.Is(err, context.Canceled) {
		return err
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] Provisioning failed. Trying existing memory.", err)
	}
	return nil
}
