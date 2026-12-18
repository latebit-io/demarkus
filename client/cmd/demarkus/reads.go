package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/memory/query"
)

type logEvent struct {
	Time   string `json:"time"`
	Msg    string `json:"msg"`
	World  string `json:"world"`
	Verb   string `json:"verb"`
	Path   string `json:"path"`
	Status string `json:"status"`
}

func readsCommand(ctx context.Context, args []string, out, stderr io.Writer) (err error) {
	fs := flag.NewFlagSet("reads", flag.ContinueOnError)
	fs.SetOutput(stderr)
	setUsage(fs, "usage: demarkus reads [-since DATE] [-until DATE] [server.log | -]", "Extract FETCH events from supplied Demarkus text or JSON logs as JSON Lines.", "A request without a recorded result has confirmed=false. Health probes are excluded.")
	since := fs.String("since", "", "inclusive UTC date or RFC3339 timestamp")
	until := fs.String("until", "", "exclusive UTC date or RFC3339 timestamp")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return errors.New("reads expects one log file or stdin")
	}
	interval, err := window(*since, *until)
	if err != nil {
		return err
	}
	in := os.Stdin
	if fs.NArg() == 1 && fs.Arg(0) != "-" {
		in, err = os.Open(fs.Arg(0))
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, in.Close()) }()
	}
	done := make(chan error, 1)
	go func() { done <- readEvents(ctx, in, out, interval) }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-done:
		return errors.Join(err, ctx.Err())
	}
}

func readEvents(ctx context.Context, in io.Reader, out io.Writer, interval query.Window) error {
	scan := bufio.NewScanner(in)
	scan.Buffer(nil, 1<<20)
	enc := json.NewEncoder(out)
	for n := 1; scan.Scan(); n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := strings.TrimSpace(scan.Text())
		if line == "" {
			continue
		}
		var e logEvent
		var err error
		if strings.HasPrefix(line, "{") {
			err = json.Unmarshal([]byte(line), &e)
		} else {
			err = parseLog(line, &e)
		}
		if err != nil {
			return fmt.Errorf("log line %d: %w", n, err)
		}
		if e.Verb != "FETCH" || e.Path == "/health" || (e.Msg != "" && e.Msg != "request") {
			continue
		}
		at, err := time.Parse(time.RFC3339, e.Time)
		if err != nil || e.World == "" || !strings.HasPrefix(e.Path, "/") {
			return fmt.Errorf("log line %d: FETCH requires time, world and path", n)
		}
		if !interval.Contains(at) {
			continue
		}
		at = at.UTC()
		row := map[string]any{"world": e.World, "time": at, "day": at.Format(time.DateOnly), "path": e.Path, "status": e.Status, "confirmed": e.Status == "ok"}
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	return scan.Err()
}

func parseLog(line string, e *logEvent) error {
	fields := map[string]*string{"time": &e.Time, "world": &e.World, "msg": &e.Msg, "verb": &e.Verb, "path": &e.Path, "status": &e.Status}
	for line != "" {
		key, rest, ok := strings.Cut(line, "=")
		if !ok || key == "" || strings.ContainsAny(key, " \t") {
			return errors.New("expected Demarkus log fields")
		}
		var value string
		if strings.HasPrefix(rest, "\"") {
			literal, err := strconv.QuotedPrefix(rest)
			if err != nil {
				return err
			}
			value, err = strconv.Unquote(literal)
			if err != nil {
				return err
			}
			line = rest[len(literal):]
			if line != "" && line[0] != ' ' {
				return errors.New("missing separator in log")
			}
		} else {
			value, line, _ = strings.Cut(rest, " ")
		}
		if dest := fields[key]; dest != nil {
			*dest = value
		}
		line = strings.TrimLeft(line, " ")
	}
	return nil
}
