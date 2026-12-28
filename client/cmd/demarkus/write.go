package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/latebit-io/demarkus/client/docwrite"
	"github.com/latebit-io/demarkus/client/memory/landing"
	"github.com/latebit-io/demarkus/client/merge"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
)

// cliWrite is one PUBLISH, APPEND or ARCHIVE from the command line.
type cliWrite struct {
	verb            string
	doc             *docwrite.Doc
	body            string
	expectedVersion *int // nil when -expected-version was not given
	force           bool
	replaceMetadata bool
	onConflict      string
	meta            map[string]string
}

// writeOutcome is what the command prints and how it exits. notice and notes
// go to stderr, stdout to stdout; code is the process exit code.
type writeOutcome struct {
	status   string
	metadata map[string]string
	stdout   string
	notice   string
	// notes are what landed with the write: a hub edited, findings.
	notes []string
	code  int
}

// runWrite applies the write contract every surface shares. The error is a
// refused argument or a failed request; a refusing status is an outcome.
func runWrite(ctx context.Context, w *cliWrite) (writeOutcome, error) {
	switch w.verb {
	case protocol.VerbPublish:
		return publishFromCLI(ctx, w)
	case protocol.VerbAppend:
		if w.body == "" {
			return writeOutcome{}, errors.New("APPEND requires a body: use -body or pipe content via stdin")
		}
		version := 0 // zero resolves the current version
		if w.expectedVersion != nil {
			version = *w.expectedVersion
		}
		result, err := w.doc.Append(ctx, docwrite.AppendRequest{Body: w.body, ExpectedVersion: version, Metadata: w.meta})
		return answeredOutcome(result, err)
	case protocol.VerbArchive:
		return archiveFromCLI(ctx, w.doc)
	}
	return writeOutcome{}, fmt.Errorf("%s is not a write", w.verb)
}

func publishFromCLI(ctx context.Context, w *cliWrite) (writeOutcome, error) {
	if w.force {
		result, err := w.doc.PublishUnchecked(ctx, w.body, w.meta)
		return answeredOutcome(result, err)
	}
	if w.expectedVersion == nil || *w.expectedVersion < 0 {
		return writeOutcome{}, errors.New("PUBLISH requires -expected-version: 0 to create, N to replace version N; " +
			"-force overwrites whatever is there")
	}
	mode, err := merge.ModeOf("-on-conflict", w.onConflict)
	if err != nil {
		return writeOutcome{}, err
	}
	out, err := landing.Publish(ctx, landing.Beside(w.doc), &landing.PublishRequest{
		Path: w.doc.Path, Mode: mode, MetadataComplete: w.replaceMetadata,
		Write: docwrite.Write{Body: w.body, ExpectedVersion: *w.expectedVersion, Metadata: w.meta},
	})
	if err == nil && out.Result.Candidate != nil {
		return candidateOutcome(out.Result.Candidate), nil
	}
	outcome, err := answeredOutcome(out.Result, err)
	outcome.notes = publishNotes(&out)
	return outcome, err
}

// publishNotes words what landed with a publish.
func publishNotes(out *landing.Published) []string {
	var notes []string
	switch {
	case out.Hub.Added:
		notes = append(notes, "hub "+out.Hub.Hub+": bullet added")
	case out.Hub.Problem != "":
		notes = append(notes, "note: "+out.Hub.Problem)
	}
	if out.StyleFindings != "" {
		notes = append(notes, "note: style problems in this publish: "+out.StyleFindings)
	}
	if out.KeptNote != "" {
		notes = append(notes, "note: "+out.KeptNote)
	}
	return notes
}

// archiveFromCLI archives the document and drops the hub bullets that only
// linked it (landing.Archive), as every surface does.
func archiveFromCLI(ctx context.Context, doc *docwrite.Doc) (writeOutcome, error) {
	out, err := landing.Archive(ctx, landing.Beside(doc), doc.Path, nil)
	outcome, err := answeredOutcome(out.Result, err)
	for _, d := range out.Hubs {
		switch {
		case d.Err != nil:
			outcome.notes = append(outcome.notes, "note: "+d.Err.Error())
		case d.Dropped > 0:
			outcome.notes = append(outcome.notes, fmt.Sprintf("hub %s: %d bullet(s) dropped", d.Hub, d.Dropped))
		}
	}
	return outcome, err
}

// candidateOutcome hands the merged body to stdout so it can be redirected,
// and the facts needed to republish it to stderr.
func candidateOutcome(o *docwrite.Candidate) writeOutcome {
	notice := fmt.Sprintf("[merge-candidate] your-version=%d current-version=%d publish-at-version=%d has-markers=%t\n"+
		"demarkus: conflict; the merged candidate is on stdout: review it, then publish it with -expected-version %d\n",
		o.BaseVersion, o.TheirVersion, o.PublishAtVersion, o.HasMarkers, o.PublishAtVersion)
	return writeOutcome{status: docwrite.StatusCandidate, stdout: o.Body, notice: notice, code: 1}
}

func answeredOutcome(result docwrite.Result, err error) (writeOutcome, error) { //nolint:gocritic // takes the call's two results as they come
	if err != nil {
		return writeOutcome{}, unknownOutcomeAdvice(err)
	}
	if result.Reconciled {
		result.Response.Metadata["reconciled"] = "true"
	}
	return responseOutcome(result.Response.Status, result.Response.Metadata, result.Response.Body), nil
}

// responseOutcome is a write the server answered: its exit code is its status.
func responseOutcome(status string, meta map[string]string, body string) writeOutcome {
	return writeOutcome{status: status, metadata: meta, stdout: body, code: exitCodeForStatus(status)}
}

// unknownOutcomeAdvice keeps a lost response from reading like a plain
// failure: resending a write that landed conflicts with itself.
func unknownOutcomeAdvice(err error) error {
	if _, unsent := errors.AsType[*landing.Unread](err); unsent {
		return fmt.Errorf("%w; -replace-metadata skips that read and stores exactly the -meta given", err)
	}
	if errors.Is(err, protocol.ErrOutcomeUnknown) {
		return fmt.Errorf("%w; the write may have landed: fetch the document before retrying", err)
	}
	return err
}

// print writes the outcome the way every request prints: the status line on
// stderr when verbose or when it is a notice, the body on stdout.
func (o *writeOutcome) print(verbose bool) {
	// What the server's gate let through is a notice of its own.
	if w := o.metadata["warning"]; w != "" {
		fmt.Fprintf(os.Stderr, "demarkus: warning: %s\n", w)
	}
	if o.notice != "" {
		fmt.Fprint(os.Stderr, o.notice)
	} else if verbose {
		fmt.Fprintln(os.Stderr, statusLine(o.status, o.metadata))
	}
	// Notes quote hubs and findings: stored text, revealed for the terminal.
	for _, note := range o.notes {
		fmt.Fprintln(os.Stderr, hiddentext.Reveal("demarkus: "+note))
	}
	fmt.Print(o.stdout)
	if o.code != 0 && o.notice == "" {
		fmt.Fprintf(os.Stderr, "demarkus: %s\n", o.status)
	}
}

// statusLine is "[status] k=v ..." with the keys in a stable order.
func statusLine(status string, meta map[string]string) string {
	keys := make([]string, 0, len(meta))
	for k := range meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	fmt.Fprintf(&b, "[%s]", status)
	for _, k := range keys {
		fmt.Fprintf(&b, " %s=%s", k, meta[k])
	}
	return b.String()
}

// editedDoc is what came back from the editor.
type editedDoc struct {
	editorWork
	fetchedVersion int // 0 when the document did not exist
	meta           map[string]string
}

// finishEdit publishes the edited body. Whatever goes wrong, the work is on
// disk and the notice says where: a merged candidate on a conflict, the edits
// themselves on any other failure.
func finishEdit(ctx context.Context, doc *docwrite.Doc, edited editedDoc) writeOutcome { //nolint:gocritic // one edit, passed once
	out, err := landing.Publish(ctx, landing.Beside(doc), &landing.PublishRequest{
		Path: doc.Path, Mode: merge.OnConflictMerge, MetadataComplete: true,
		Write: docwrite.Write{Body: edited.body, ExpectedVersion: edited.fetchedVersion, Metadata: edited.meta},
	})
	if err != nil {
		return writeOutcome{code: 1, notice: fmt.Sprintf("publish failed: %v\n%s\n", unknownOutcomeAdvice(err), savedNotice(edited.file))}
	}
	result := out.Result
	if c := result.Candidate; c != nil {
		markers := "it merged cleanly"
		if c.HasMarkers {
			markers = "it holds conflict markers to resolve"
		}
		file, err := saveWork(doc.Path, c.Body)
		if err != nil {
			return writeOutcome{code: 1, notice: fmt.Sprintf("Conflict: the document is at version %d, you edited version %d.\nfailed to write the merged candidate: %v\n%s\n",
				c.TheirVersion, c.BaseVersion, err, savedNotice(edited.file))}
		}
		removeEditFile(edited.file)
		return writeOutcome{code: 1, notice: fmt.Sprintf(
			"Conflict: the document is at version %d, you edited version %d.\nA merged candidate was written; %s.\n"+
				"Review it, then publish it with -expected-version %d.\n%s\n",
			c.TheirVersion, c.BaseVersion, markers, c.PublishAtVersion, savedNotice(file))}
	}
	outcome := responseOutcome(result.Response.Status, result.Response.Metadata, result.Response.Body)
	if outcome.code == 0 {
		removeEditFile(edited.file)
	} else {
		outcome.notice = fmt.Sprintf("publish refused: %s\n%s\n", statusLine(outcome.status, outcome.metadata), savedNotice(edited.file))
	}
	outcome.notes = publishNotes(&out)
	return outcome
}

func savedNotice(file string) string {
	return "Your work was saved to " + file
}

// saveWork uses CreateTemp, so a predictable name cannot be a planted symlink.
func saveWork(docPath, body string) (string, error) {
	safeName := strings.ReplaceAll(strings.TrimLeft(docPath, "/"), "/", "-")
	f, err := os.CreateTemp("", "demarkus-edit-"+safeName+"-*.md")
	if err != nil {
		return "", err
	}
	// A failed close can lose buffered bytes, so it counts as a failed save.
	_, writeErr := f.WriteString(body)
	if saveErr := errors.Join(writeErr, f.Close()); saveErr != nil {
		return "", errors.Join(saveErr, os.Remove(f.Name()))
	}
	return f.Name(), nil
}

// editedFrom pairs the edited body with what the fetch knew: the version to
// check against and the metadata a republish carries (docwrite.Carried), so
// an edit keeps the tags and never resends retention or another's identity.
func editedFrom(fetched protocol.Response) (editedDoc, error) { //nolint:gocritic // a response, read once
	switch fetched.Status {
	case protocol.StatusNotFound:
		return editedDoc{}, nil // version 0: create only
	case protocol.StatusOK:
	default:
		return editedDoc{}, fmt.Errorf("fetch failed: %s", fetched.Status)
	}
	version, err := strconv.Atoi(fetched.Metadata["version"])
	if err != nil || version < 1 {
		return editedDoc{}, fmt.Errorf("document has no usable version (%q), so an edit cannot be checked against it", fetched.Metadata["version"])
	}
	return editedDoc{fetchedVersion: version, meta: docwrite.Carried(fetched.Metadata)}, nil
}

// directDoc binds the write contract to a document reached directly: one
// token for reads and writes, and a write is sent once.
func directDoc(client docwrite.Backend, host, path, token string) *docwrite.Doc {
	return &docwrite.Doc{Backend: client, Host: host, Path: path, ReadToken: token, Write: docwrite.SendOnce(token)}
}

func isWriteVerb(verb string) bool {
	return verb == protocol.VerbPublish || verb == protocol.VerbAppend || verb == protocol.VerbArchive
}

// givenInt is the flag's value, nil when it was left at its default.
func givenInt(name string, value *int) *int {
	var given *int
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			given = value
		}
	})
	return given
}

// saveEdit publishes what came back from the editor and returns the exit
// code. It runs under its own interrupt context: a Ctrl-C typed into the
// editor must not cancel the save.
func saveEdit(doc *docwrite.Doc, edited editedDoc) int { //nolint:gocritic // one edit, passed once
	ctx, stop := interruptContext()
	defer stop()
	outcome := finishEdit(ctx, doc, edited)
	outcome.print(true)
	return outcome.code
}
