package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/memory/history"
	"github.com/latebit-io/demarkus/client/memory/query"
	"github.com/latebit-io/demarkus/protocol/render"
)

func TestReadEventExtraction(t *testing.T) {
	input := `time=2026-01-01T23:00:00-05:00 level=INFO msg=request world=alpha verb=FETCH path="/docs/hello world.md" token_label=private
time=2026-01-01T23:00:00-05:00 level=INFO msg=request world=alpha verb=FETCH path=/health
time=2026-01-01T23:00:00-05:00 level=INFO msg="not found" world=alpha verb=FETCH path=/x
{"time":"2026-01-02T07:00:01Z","verb":"FETCH","status":"ok","world":"beta","path":"/a","user":"private"}
{"time":"2026-01-03T00:00:00Z","verb":"FETCH","world":"beta","path":"/later"}
{"time":"2026-01-02T12:00:00Z","verb":"LIST","world":"beta","path":"/"}
`
	interval, err := window("2026-01-02", "2026-01-03")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := readEvents(t.Context(), strings.NewReader(input), &out, interval); err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(rows) != 2 || strings.Contains(out.String(), "private") || !strings.Contains(rows[0], "hello world") || !strings.Contains(rows[0], `"confirmed":false`) || !strings.Contains(rows[1], `"confirmed":true`) {
		t.Fatalf("unexpected events: %s", out.String())
	}
	for _, bad := range []string{`{"verb":"FETCH"}`, `msg=request world=foo verb=FETCH path="cut`, "bad", "{"} {
		if err := readEvents(t.Context(), strings.NewReader(bad), io.Discard, interval); err == nil {
			t.Errorf("invalid log accepted: %s", bad)
		}
	}
}

func TestQueryFlagsAndShellRouting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(knowledge.SystemEnv, "")
	for _, args := range [][]string{{"-all"}, {"-where", "bad", "mark://team/"}, {"-format", "pdf", "mark://team/"}, {"-since", "2026-02-29", "mark://team/"}, {"-since", "2026-01-01", "-until", "2026-01-01", "mark://team/"}, {"-links", "-format", "urls", "mark://team/"}, {"mark://user:password@team/"}, {"mark://team/#token=secret"}} {
		if err := queryCommand(t.Context(), args, io.Discard, io.Discard); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("invalid args accepted or leaked: %v", err)
		}
	}
	t.Setenv(knowledge.SystemEnv, "https://gateway.test")
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	broker := knowledgeFlag(fs)
	if !broker.selected || broker.system != "https://gateway.test" {
		t.Fatal("shell selection ignored")
	}
	if err := fs.Parse([]string{"-knowledge", "demo"}); err != nil || broker.system != "demo" {
		t.Fatal("explicit flag did not override environment")
	}
	err := queryCommand(t.Context(), []string{"-insecure", "-all"}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "-insecure") {
		t.Fatalf("allowed direct TLS option: %v", err)
	}
}

func TestRowWriterFormats(t *testing.T) {
	revision := history.Revision{Version: 3, Modified: time.Unix(100, 0).UTC()}
	row := &query.Row{World: "team", URL: "mark://team/a.md", Title: "First\nSecond\tcol", Revision: revision, Changes: &query.Changes{Known: true, Added: []query.Link{{To: "mark://team/b.md"}}}}
	for _, format := range []string{"json", "jsonl", "tsv", "urls"} {
		var buf bytes.Buffer
		w := rowWriter{out: &buf, format: format}
		for range 2 {
			if err := w.visit(row); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.finish(); err != nil {
			t.Fatal(err)
		}
		switch format {
		case "json":
			if !json.Valid(buf.Bytes()) {
				t.Fatal(buf.String())
			}
		case "jsonl":
			if bytes.Count(buf.Bytes(), []byte("\n")) != 2 {
				t.Fatal(buf.String())
			}
		case "tsv":
			if strings.Count(buf.String(), "\n") != 3 || strings.Count(buf.String(), "\t") != 36 || !strings.Contains(buf.String(), "day\tuser\tagent\tstatus") {
				t.Fatal(buf.String())
			}
		case "urls":
			if strings.Count(buf.String(), "a.md/v3\n") != 2 {
				t.Fatal(buf.String())
			}
		}
	}
	buf := bytes.Buffer{}
	w := rowWriter{out: &buf, format: "json", links: true}
	if err := w.visit(row); err != nil {
		t.Fatal(err)
	}
	row.Changes = &query.Changes{}
	if err := w.visit(row); err != nil {
		t.Fatal(err)
	}
	if err := w.finish(); err == nil || !json.Valid(buf.Bytes()) || !strings.Contains(buf.String(), `"change":"added"`) {
		t.Fatalf("missing incomplete signal: %v %s", err, buf.String())
	}
}

func TestStructuredReadResults(t *testing.T) {
	var b bytes.Buffer
	for _, tc := range []struct{ action, key string }{
		{"list", "entries"}, {"versions", "versions"}, {"lookup", "matches"},
	} {
		r := fetchtest.ListPage("/", "more", "file.md", "folder/")
		raw := "mark://team/"
		switch tc.action {
		case "versions":
			r = fetchtest.Versions("/doc.md", 3)
			raw += "doc.md"
		case "lookup":
			r = fetchtest.Lookup("build", "/", "body", render.LookupRow{Path: "/file name.md", Anchor: "deps", Title: "Build", Snippet: "a snippet"})
		}
		b.Reset()
		if err := encodeRead(&b, tc.action, raw, r.Response); err != nil {
			t.Fatal(err)
		}
		var data map[string]any
		if err := json.Unmarshal(b.Bytes(), &data); err != nil || data[tc.key] == nil {
			t.Fatalf("bad %s output: %s", tc.action, b.String())
		}
	}
	if !strings.Contains(b.String(), "mark://team/file%20name.md#deps") {
		t.Fatal(b.String())
	}
	if err := queryCommand(t.Context(), []string{"-h"}, io.Discard, io.Discard); !errors.Is(err, flag.ErrHelp) {
		t.Fatal(err)
	}
}

func TestStructuredReadUsesCleanAddressesAndLosslessBinary(t *testing.T) {
	var out bytes.Buffer
	resp := fetchtest.Lookup("x", "/", "", render.LookupRow{Path: "/a.md", Title: "Title"}).Response
	if err := encodeRead(&out, "lookup", "mark://team/?token=private", resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"tags":[]`) || strings.Contains(out.String(), "private") {
		t.Fatal(out.String())
	}
	out.Reset()
	resp = fetchtest.Head("\xff\x00", 1, nil).Response
	if err := encodeRead(&out, "fetch", "mark://team/a", resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"body_base64":"/wA="`) || strings.Contains(out.String(), `"body":`) {
		t.Fatal(out.String())
	}
}

func TestReadsCancellationWithIdleInput(t *testing.T) {
	in, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := errors.Join(writer.Close(), in.Close()); err != nil {
			t.Error(err)
		}
	}()
	old := os.Stdin
	os.Stdin = in
	defer func() { os.Stdin = old }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- readsCommand(ctx, []string{"-"}, io.Discard, io.Discard) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation blocked on idle stdin")
	}
}

func TestArchiveURLAndLinkActor(t *testing.T) {
	const raw = "mark://team/gone.md/v1"
	revision := history.Revision{Version: 1}
	r := query.Row{URL: raw, Path: "/gone.md/v1", Revision: revision, Archived: true, Pinned: true, Metadata: map[string]string{"version": "1", "current-version": "3"}, Agent: "tool", Links: []query.Link{{To: "mark://team/a.md"}}}
	for _, format := range []string{"urls", "jsonl", "tsv"} {
		var out bytes.Buffer
		w := rowWriter{out: &out, format: format, links: format != "urls"}
		if err := w.visit(&r); err != nil {
			t.Fatal(err)
		}
		switch format {
		case "urls":
			if out.String() != raw+"\n" {
				t.Fatal(out.String())
			}
		case "jsonl":
			if !strings.Contains(out.String(), `"user":"","agent":"tool"`) {
				t.Fatal(out.String())
			}
		case "tsv":
			if !strings.Contains(out.String(), "\tuser\tagent\n") || !strings.HasSuffix(out.String(), "\t\ttool\n") {
				t.Fatal(out.String())
			}
		}
	}
}

func TestStructuredListingCanonicalizesDecodedScope(t *testing.T) {
	res := fetchtest.ListPage("/fixture/adr/", "", "guide.md", "other/")
	var out bytes.Buffer
	if err := encodeRead(&out, "list", "mark://team/fixture/%2e/adr//", res.Response); err != nil {
		t.Fatal(err)
	}
	var data struct{ Entries []entryJSON }
	if err := json.Unmarshal(out.Bytes(), &data); err != nil || len(data.Entries) != 2 || data.Entries[0].URL != "mark://team/fixture/adr/guide.md" || data.Entries[1].URL != "mark://team/fixture/adr/other/" {
		t.Fatalf("%s %v", out.String(), err)
	}
	if err := encodeRead(&out, "list", "mark://team/disallowed/%2e%2e/fixture/adr/", res.Response); err == nil {
		t.Fatal("accepted traversal")
	}
}

func TestArchivedVersionNamedDocumentURL(t *testing.T) {
	var out bytes.Buffer
	w := rowWriter{out: &out, format: "urls"}
	revision := history.Revision{Version: 2}
	row := query.Row{URL: "mark://team/api/v2", Path: "/api/v2", Revision: revision, Archived: true, Metadata: map[string]string{"version": "2", "current-version": "2"}}
	if err := w.visit(&row); err != nil {
		t.Fatal(err)
	}
	if out.String() != "mark://team/api/v2/v2\n" {
		t.Fatalf("unreadable archive URL: %s", out.String())
	}
}
