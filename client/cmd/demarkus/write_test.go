package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/docwrite"
	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/protocol"
)

func cliDoc(backend docwrite.Backend) *docwrite.Doc {
	return &docwrite.Doc{
		Backend: backend, Host: "host:6309", Path: "/doc.md", ReadToken: "tok",
		Write: docwrite.SendOnce("tok"),
	}
}

func conflicted(current, base string) *fetchtest.Client {
	return &fetchtest.Client{
		PublishFn: func(context.Context, fetch.WriteRequest) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusConflict, Metadata: map[string]string{"server-version": "6"}}}, nil
		},
		FetchFn: func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
			body, version := current, "6"
			if strings.HasSuffix(r.Path, "/v5") {
				body, version = base, "5"
			}
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Body: body, Metadata: map[string]string{"version": version}}}, nil
		},
	}
}

// Decision 4: a publish says which version it replaces, or says -force.
func TestPublishNeedsAVersionOrForce(t *testing.T) {
	backend := &fetchtest.Client{}
	_, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbPublish, doc: cliDoc(backend), body: "# Doc"})
	if err == nil || !strings.Contains(err.Error(), "-expected-version") || !strings.Contains(err.Error(), "-force") {
		t.Fatalf("err = %v, want it to name both ways out", err)
	}
	_, err = runWrite(t.Context(), &cliWrite{verb: protocol.VerbPublish, doc: cliDoc(backend), body: "# Doc", expectedVersion: new(-1)})
	if err == nil || len(backend.PublishCalls) != 0 {
		t.Fatalf("err = %v, publishes = %d: a negative version is not a way to skip the check any more", err, len(backend.PublishCalls))
	}

	forced, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbPublish, doc: cliDoc(backend), body: "# Doc", force: true})
	if err != nil || forced.code != 0 || len(backend.PublishCalls) != 1 || backend.PublishCalls[0].ExpectedVersion != -1 {
		t.Fatalf("forced = %+v, %v, calls = %+v", forced, err, backend.PublishCalls)
	}
	created, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbPublish, doc: cliDoc(backend), body: "# Doc", expectedVersion: new(0)})
	if err != nil || created.code != 0 || backend.PublishCalls[1].ExpectedVersion != 0 {
		t.Fatalf("create only = %+v, %v", created, err)
	}
}

// C8: a conflict hands back a merged candidate, as the MCP tool does.
func TestPublishConflictPrintsAMergeCandidate(t *testing.T) {
	w := &cliWrite{verb: protocol.VerbPublish, doc: cliDoc(conflicted("a\nb\nC\n", "a\nb\nc\n")), body: "a\nB\nc\n", expectedVersion: new(5)}
	got, err := runWrite(t.Context(), w)
	if err != nil {
		t.Fatal(err)
	}
	if got.code != 1 || got.stdout != "a\nB\nC\n" {
		t.Errorf("outcome = %+v, want the candidate on stdout and a failing exit", got)
	}
	for _, want := range []string{"[merge-candidate]", "your-version=5", "current-version=6", "publish-at-version=6", "has-markers=false"} {
		if !strings.Contains(got.notice, want) {
			t.Errorf("notice %q missing %q", got.notice, want)
		}
	}

	w.onConflict = "fail"
	failed, err := runWrite(t.Context(), w)
	if err != nil || failed.code != 1 || failed.status != protocol.StatusConflict || failed.stdout != "" {
		t.Errorf("fail mode = %+v, %v, want the bare conflict", failed, err)
	}
}

// C9: append learns the version itself, as the MCP tool does.
func TestAppendResolvesItsVersion(t *testing.T) {
	backend := &fetchtest.Client{
		VersionsFn: func(context.Context, fetch.VersionsRequest) (fetch.Result, error) {
			return fetchtest.Versions("/doc.md", 7), nil
		},
	}
	got, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbAppend, doc: cliDoc(backend), body: "more"})
	if err != nil || got.code != 0 || backend.AppendCalls[0].ExpectedVersion != 7 {
		t.Fatalf("append = %+v, %v, calls = %+v", got, err, backend.AppendCalls)
	}
	explicit, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbAppend, doc: cliDoc(backend), body: "more", expectedVersion: new(3)})
	if err != nil || explicit.code != 0 || backend.AppendCalls[1].ExpectedVersion != 3 || len(backend.VersionsCalls) != 1 {
		t.Fatalf("explicit = %+v, %v", explicit, err)
	}
}

func TestAnUnknownOutcomeSaysDoNotResend(t *testing.T) {
	lost := fmt.Errorf("read response: %w", protocol.ErrOutcomeUnknown)
	backend := &fetchtest.Client{
		ArchiveFn: func(context.Context, fetch.ArchiveRequest) (fetch.Result, error) { return fetch.Result{}, lost },
		FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Metadata: map[string]string{"version": "3"}}}, nil
		},
	}
	_, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbArchive, doc: cliDoc(backend)})
	if !errors.Is(err, protocol.ErrOutcomeUnknown) || !strings.Contains(err.Error(), "may have landed") {
		t.Fatalf("err = %v, want the unknown outcome with the advice", err)
	}
}

func TestAnUnreadBaseNeverSaysTheWriteMayHaveLanded(t *testing.T) {
	backend := &fetchtest.Client{FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
		return fetch.Result{}, fetchtest.LostResponse()
	}}
	_, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbPublish, doc: cliDoc(backend), body: "x", expectedVersion: new(3)})
	if err == nil || !strings.Contains(err.Error(), "nothing published") || strings.Contains(err.Error(), "may have landed") || !strings.Contains(err.Error(), "-replace-metadata") || len(backend.PublishCalls) != 0 {
		t.Errorf("err = %v, sent %d", err, len(backend.PublishCalls))
	}
}

func TestAPublishOnlyTokenReplacesAVersion(t *testing.T) {
	backend := &fetchtest.Client{
		Published: map[string]fetch.Result{"host:6309/doc.md": fetchtest.Head("old", 3, nil)},
		FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusUnauthorized}}, nil
		},
		PublishFn: func(context.Context, fetch.WriteRequest) (fetch.Result, error) { return fetchtest.Created(4), nil },
	}
	got, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbPublish, doc: cliDoc(backend), body: "# Doc", expectedVersion: new(3), replaceMetadata: true, meta: map[string]string{"tags": "adr"}})
	if err != nil || got.code != 0 || len(backend.PublishCalls) != 1 {
		t.Fatalf("publish = %+v, %v, sent %d", got, err, len(backend.PublishCalls))
	}
	if sent := backend.PublishCalls[0]; sent.ExpectedVersion != 3 || fmt.Sprint(sent.Metadata) != "map[tags:adr]" {
		t.Errorf("sent v%d %v, want v3 checked with only the given metadata", sent.ExpectedVersion, sent.Metadata)
	}
}

func savedWork(t *testing.T, notice string) string {
	t.Helper()
	_, rest, ok := strings.Cut(notice, "saved to ")
	if !ok {
		t.Fatalf("notice %q names no file", notice)
	}
	data, err := os.ReadFile(strings.Fields(rest)[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func leftFiles(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestFailedEditorKeepsWhatItSaved(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("TMPDIR", t.TempDir())
	edit := func(script string) (editorWork, error) {
		file := filepath.Join(bin, "editor.sh")
		if err := os.WriteFile(file, []byte("#!/bin/sh\n"+script), 0o700); err != nil { //nolint:gosec // the test runs it
			t.Fatal(err)
		}
		return editInEditor([]string{file}, "/a.md", "original")
	}

	if _, err := edit("exit 1\n"); err == nil || strings.Contains(err.Error(), "saved to") || leftFiles(t) != 0 {
		t.Errorf("unchanged: %v, %d files left; want none", err, leftFiles(t))
	}
	_, err := edit("printf 'my edits' > \"$1\"\nexit 1\n")
	if err == nil || !strings.Contains(err.Error(), "exit status 1") || savedWork(t, err.Error()) != "my edits" {
		t.Errorf("changed: %v, want the reason and the edits", err)
	}
	work, err := edit("printf 'my edits' > \"$1\"\n")
	if err != nil || work.body != "my edits" || savedWork(t, savedNotice(work.file)) != "my edits" {
		t.Errorf("saved = %+v, %v; want the edits on disk until published", work, err)
	}
}

// edit never loses what the user typed: a conflict saves the merged candidate,
// any other failure saves the edits, and both say where.
func TestFinishEditSavesWorkOnEveryFailure(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	typed := func(body string, version int) editedDoc {
		file, err := saveWork("/doc.md", body)
		if err != nil {
			t.Fatal(err)
		}
		return editedDoc{file: file, body: body, fetchedVersion: version}
	}

	conflict := finishEdit(t.Context(), cliDoc(conflicted("a\nb\nC\n", "a\nb\nc\n")), typed("a\nB\nc\n", 5))
	if conflict.code != 1 || savedWork(t, conflict.notice) != "a\nB\nC\n" || !strings.Contains(conflict.notice, "-expected-version 6") || leftFiles(t) != 1 {
		t.Errorf("conflict = %+v, %d files left; want only the candidate", conflict, leftFiles(t))
	}

	refused := &fetchtest.Client{PublishFn: func(context.Context, fetch.WriteRequest) (fetch.Result, error) {
		return fetch.Result{}, errors.New("dial refused")
	}}
	failed := finishEdit(t.Context(), cliDoc(refused), typed("my edits", 5))
	if failed.code != 1 || savedWork(t, failed.notice) != "my edits" || !strings.Contains(failed.notice, "dial refused") {
		t.Errorf("failed publish = %+v", failed)
	}

	forbidden := &fetchtest.Client{PublishFn: func(context.Context, fetch.WriteRequest) (fetch.Result, error) {
		return fetch.Result{Response: protocol.Response{Status: protocol.StatusNotPermitted, Body: "no publish on /doc.md"}}, nil
	}}
	denied := finishEdit(t.Context(), cliDoc(forbidden), typed("my edits", 5))
	if denied.code != 1 || savedWork(t, denied.notice) != "my edits" || !strings.Contains(denied.notice, "not-permitted") || denied.stdout != "no publish on /doc.md" {
		t.Errorf("refused publish = %+v", denied)
	}

	left := leftFiles(t)
	ok := finishEdit(t.Context(), cliDoc(&fetchtest.Client{}), typed("my edits", 0))
	if ok.code != 0 || ok.status != protocol.StatusCreated || leftFiles(t) != left {
		t.Errorf("published = %+v, %d files left; want %d", ok, leftFiles(t), left)
	}
}

func TestPublishKeepsWhatItDoesNotName(t *testing.T) {
	backend := &fetchtest.Client{Published: map[string]fetch.Result{}, PublishFn: func(context.Context, fetch.WriteRequest) (fetch.Result, error) {
		return fetchtest.Created(6), nil
	}}
	stored := fetchtest.Head("old", 5, map[string]string{"tags": "adr", "type": "Decision", "note": "x"})
	backend.Published["host:6309/doc.md"], backend.Published["host:6309/doc.md/v5"] = stored, stored
	got, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbPublish, doc: cliDoc(backend), body: "# Doc", expectedVersion: new(5), meta: map[string]string{"note": "", "importance": "0.8"}})
	if err != nil || got.code != 0 || !slices.Contains(got.notes, "note: metadata kept from v5: tags, type") {
		t.Fatalf("publish = %+v, %v", got, err)
	}
	if sent := fmt.Sprint(backend.PublishCalls[0].Metadata); sent != "map[importance:0.8 tags:adr type:Decision]" {
		t.Errorf("sent %s", sent)
	}
	if _, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbPublish, doc: cliDoc(backend), body: "# Doc", force: true, meta: map[string]string{"tags": "new"}}); err != nil {
		t.Fatal(err)
	}
	if sent := fmt.Sprint(backend.PublishCalls[1].Metadata); sent != "map[tags:new]" {
		t.Errorf("forced sent %s, want only what was given", sent)
	}
}

// PUBLISH replaces the metadata map, so an edit that sends none strips the
// document's tags. What was fetched goes back, minus the server's own keys.
func TestEditCarriesTheDocumentsMetadata(t *testing.T) {
	fetched := protocol.Response{Status: protocol.StatusOK, Body: "old", Metadata: map[string]string{
		"version": "5", "modified": "2026-01-01T00:00:00Z", "etag": "e", "content-hash": "sha256-x",
		"tags": "adr,decision", "importance": "0.8", "type": "Decision",
	}}
	edited, err := editedFrom(fetched)
	if err != nil {
		t.Fatal(err)
	}
	if edited.fetchedVersion != 5 || fmt.Sprint(edited.meta) != "map[importance:0.8 tags:adr,decision type:Decision]" {
		t.Errorf("edited = %+v", edited)
	}

	// The fake enforces versions and holds none, so its answer is scripted.
	backend := &fetchtest.Client{PublishFn: func(context.Context, fetch.WriteRequest) (fetch.Result, error) {
		return fetch.Result{Response: protocol.Response{Status: protocol.StatusOK}}, nil
	}}
	if out := finishEdit(t.Context(), cliDoc(backend), edited); out.code != 0 {
		t.Fatalf("finishEdit = %+v", out)
	}
	if got := backend.PublishCalls[0]; got.ExpectedVersion != 5 || got.Metadata["tags"] != "adr,decision" {
		t.Errorf("publish = %+v, want the version checked and the tags kept", got)
	}

	created, err := editedFrom(protocol.Response{Status: protocol.StatusNotFound})
	if err != nil || created.fetchedVersion != 0 {
		t.Errorf("new document = %+v, %v, want create only", created, err)
	}
	// An edit is version checked; a document with no version cannot be edited safely.
	if _, err := editedFrom(protocol.Response{Status: protocol.StatusOK, Body: "old"}); err == nil {
		t.Error("a document without a version was accepted")
	}
}

// An edit is not the write that declared retention, nor the agent that wrote
// the version before it: neither goes back with the republish.
func TestEditDropsRetentionAndIdentity(t *testing.T) {
	fetched := protocol.Response{Status: protocol.StatusOK, Body: "old", Metadata: map[string]string{
		"version": "3", "tags": "graph", "retention": "2", protocol.MetaAgent: "claude-code", protocol.MetaUser: "someone",
	}}
	edited, err := editedFrom(fetched)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(edited.meta) != "map[tags:graph]" {
		t.Errorf("carried metadata = %v, want the tags alone", edited.meta)
	}
}

func TestARefusedPublishPrintsTheServersReason(t *testing.T) {
	const why = "\n# Bad Request\n\npolicy: missing-tags\n"
	backend := &fetchtest.Client{PublishFn: func(context.Context, fetch.WriteRequest) (fetch.Result, error) {
		return fetch.Result{Response: protocol.Response{Status: protocol.StatusBadRequest, Body: why}}, nil
	}}
	got, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbPublish, doc: cliDoc(backend), body: "x", expectedVersion: new(1)})
	if err != nil || got.code != 1 || got.status != protocol.StatusBadRequest || got.stdout != why {
		t.Errorf("outcome = %+v, %v, want the reason on stdout", got, err)
	}
}

// A landed archive is a success whoever reports it: the server or the head.
func TestArchiveExitsZero(t *testing.T) {
	answered, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbArchive, doc: cliDoc(&fetchtest.Client{})})
	if err != nil || answered.code != 0 {
		t.Fatalf("answered = %+v, %v", answered, err)
	}
	backend := &fetchtest.Client{
		ArchiveFn: func(context.Context, fetch.ArchiveRequest) (fetch.Result, error) {
			return fetch.Result{}, fetchtest.LostResponse()
		},
		FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			return fetchtest.Archived(), nil
		},
	}
	got, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbArchive, doc: cliDoc(backend)})
	if err != nil || got.code != 0 || got.metadata["reconciled"] != "true" || got.metadata["archived"] != "true" {
		t.Fatalf("reconciled = %+v, %v", got, err)
	}
	// The archived head carries no version, so the outcome invents none.
	if version, claimed := got.metadata["version"]; claimed {
		t.Errorf("version = %q, want none claimed", version)
	}
}

// The CLI lands a write as every surface does: a first version is linked
// from its hub, style findings are notes, and an archive drops the bullets
// that only linked the document.
func TestCLIWritesMaintainTheHub(t *testing.T) {
	backend := &fetchtest.Client{Published: map[string]fetch.Result{
		"host:6309/index.md": fetchtest.Head("# Store\n\n- [Other](/other.md)\n", 1, map[string]string{"tags": "index"}),
	}}
	created, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbPublish, doc: cliDoc(backend), body: "# Doc\n\nWhat it is — briefly.\n", expectedVersion: new(0), meta: map[string]string{"tags": "a"}})
	if err != nil || created.code != 0 {
		t.Fatalf("publish = %+v, %v", created, err)
	}
	if len(created.notes) != 2 || created.notes[0] != "hub /index.md: bullet added" || !strings.HasPrefix(created.notes[1], "note: style problems in this publish: ") {
		t.Errorf("notes = %q, want the hub edit then the style findings", created.notes)
	}
	hub := backend.PublishCall("/index.md")
	if hub == nil || !strings.Contains(hub.Body, "](/doc.md)") || hub.Token != "tok" {
		t.Fatalf("hub publish = %+v, want a bullet for /doc.md under the CLI's token", hub)
	}

	archived, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbArchive, doc: cliDoc(backend)})
	if err != nil || archived.code != 0 {
		t.Fatalf("archive = %+v, %v", archived, err)
	}
	if len(archived.notes) != 1 || archived.notes[0] != "hub /index.md: 1 bullet(s) dropped" {
		t.Errorf("archive notes = %q, want the hub's dropped bullet", archived.notes)
	}
	if last := backend.PublishCalls[len(backend.PublishCalls)-1]; last.Path != "/index.md" || strings.Contains(last.Body, "/doc.md") {
		t.Errorf("hub after the archive = %+v, want the bullet gone", last)
	}
}

// -force is the raw verb: it overwrites whatever is there and touches no hub.
func TestForcedPublishIsTheVerbAlone(t *testing.T) {
	backend := &fetchtest.Client{Published: map[string]fetch.Result{
		"host:6309/index.md": fetchtest.Head("# Store\n", 1, nil),
	}}
	forced, err := runWrite(t.Context(), &cliWrite{verb: protocol.VerbPublish, doc: cliDoc(backend), body: "# Doc\n", force: true})
	if err != nil || len(forced.notes) != 0 || len(backend.PublishCalls) != 1 {
		t.Errorf("forced = %+v, %v; publishes %d, want the one write and no notes", forced, err, len(backend.PublishCalls))
	}
}
