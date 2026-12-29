package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/storefmt"
	storagebackend "github.com/latebit-io/demarkus/server/internal/backend"
	"github.com/latebit-io/demarkus/server/internal/quicserve"
)

func (h *Handler) handleArchive(ctx context.Context, call *writeCall) {
	w, req, tokenLabel := call.w, call.req, call.tokenLabel

	archive, err := h.store.SetArchived(ctx, storagebackend.ArchiveRequest{Path: req.Path, Archived: true})
	call.answered()
	doc := archive.Document
	if err != nil {
		h.writeArchiveError(call, "ARCHIVE", err)
		return
	}

	h.outcome(call).Info("archive", "audit", true, "operation", "ARCHIVE", "path", sanitize(req.Path), "version", doc.Version, "token_label", sanitize(tokenLabel), "success", true)
	resp := protocol.Response{
		Status: protocol.StatusOK,
		Metadata: map[string]string{
			"version":  strconv.Itoa(doc.Version),
			"archived": "true",
		},
	}
	h.writeResponse(w, resp)
}

func (h *Handler) failWrite(w io.Writer, err error) {
	if !errors.Is(err, storagebackend.ErrOutcomeUnknown) {
		h.writeError(w, protocol.StatusServerError, "internal error")
		return
	}
	if stream, ok := w.(quicserve.Aborter); ok {
		stream.Abort()
		return
	}
	h.writeError(w, protocol.StatusServerError, "write outcome unknown; it may have landed: fetch the document before retrying")
}

// writeArchiveError answers a failed archive transition in either direction.
func (h *Handler) writeArchiveError(call *writeCall, operation string, err error) {
	w, reqPath, label := call.w, sanitize(call.req.Path), sanitize(call.tokenLabel)
	outcome := h.outcome(call)
	if errors.Is(err, storagebackend.ErrNotFound) {
		outcome.Info("archive failed", "audit", true, "operation", operation, "path", reqPath, "token_label", label, "success", false, "reason", "not found")
		h.writeError(w, protocol.StatusNotFound, call.req.Path+" not found")
		return
	}
	if r := classifyRefusal(err); r != nil {
		outcome.Info("archive rejected", "audit", true, "operation", operation, "path", reqPath, "token_label", label, "success", false, "reason", r.reason)
		h.writeError(w, r.status, r.message)
		return
	}
	outcome.Error("archive failed", "audit", true, "operation", operation, "path", reqPath, "token_label", label, "success", false, "error", err)
	h.failWrite(w, err)
}

// handleUnarchive is PUBLISH with an empty body: it restores an archived
// document and is a no-op on a live one.
func (h *Handler) handleUnarchive(ctx context.Context, call *writeCall) {
	w, req, tokenLabel := call.w, call.req, call.tokenLabel
	archive, err := h.store.SetArchived(ctx, storagebackend.ArchiveRequest{Path: req.Path})
	call.answered()
	if err != nil {
		h.writeArchiveError(call, "UNARCHIVE", err)
		return
	}
	msg := "unarchive unchanged"
	if archive.Changed {
		msg = "unarchive"
	}
	h.outcome(call).Info(msg, "audit", true, "operation", "UNARCHIVE", "path", sanitize(req.Path), "version", archive.Document.Version, "token_label", sanitize(tokenLabel), "success", true)
	h.writeResponse(w, protocol.Response{
		Status:   protocol.StatusOK,
		Metadata: map[string]string{"version": strconv.Itoa(archive.Document.Version)},
	})
}

// rejectRequest answers a PUBLISH or APPEND refused before the store saw it,
// audit-logged with the message it answers.
func (h *Handler) rejectRequest(call *writeCall, status, reason, message string) {
	verb := call.req.Verb
	h.logger.Info(strings.ToLower(verb)+" rejected", "audit", true, "operation", verb, "path", sanitize(call.req.Path), "token_label", sanitize(call.tokenLabel), "success", false, "reason", reason, "detail", sanitize(message))
	h.writeError(call.w, status, message)
}

func (h *Handler) admitMeta(ctx context.Context, call *writeCall) (map[string]string, bool) {
	meta, err := writeMeta(ctx, &call.req)
	if err != nil {
		h.rejectRequest(call, protocol.StatusBadRequest, "invalid metadata", err.Error())
		return nil, false
	}
	if storefmt.RetentionValue(meta) > 0 && !call.mayPrune {
		h.rejectRequest(call, protocol.StatusNotPermitted, "prune not permitted", "permission denied: retention deletes old versions and requires the "+protocol.OpPrune+" operation")
		return nil, false
	}
	return meta, true
}

func (h *Handler) handlePublish(ctx context.Context, call *writeCall) {
	w, req, tokenLabel := call.w, call.req, call.tokenLabel

	// Contract before the empty-body shortcut: a non-.md path is rejected
	// even with an empty body.
	if err := storefmt.ValidateDocumentText(req.Path, req.Body); err != nil {
		h.rejectRequest(call, protocol.StatusBadRequest, "invalid document", err.Error())
		return
	}

	if req.Body == "" {
		h.handleUnarchive(ctx, call)
		return
	}

	pubMeta, ok := h.admitMeta(ctx, call)
	if !ok {
		return
	}

	expectedVersion := -1 // default: no check when expected-version is absent
	if ev := req.Metadata["expected-version"]; ev != "" {
		v, err := strconv.Atoi(ev)
		if err != nil || v < 0 {
			h.rejectRequest(call, protocol.StatusBadRequest, "invalid expected-version", "invalid expected-version")
			return
		}
		expectedVersion = v
	}

	doc, warnings, err := h.commit(ctx, call, storagebackend.WriteRequest{Path: req.Path, ExpectedVersion: expectedVersion, Content: []byte(req.Body), Metadata: pubMeta})
	if err != nil {
		h.writePublishError(call, expectedVersion, doc, err)
		return
	}

	h.outcome(call).Info("publish", "audit", true, "operation", "PUBLISH", "path", sanitize(req.Path), "version", doc.Version, "token_label", sanitize(tokenLabel), "success", true, "size_bytes", len(req.Body), "warnings", len(warnings))
	h.writeResponse(w, writtenResponse(doc, warnings))
}

// commit sends a PUBLISH or APPEND to the store, times its answer and
// audit-logs its pruning.
func (h *Handler) commit(ctx context.Context, call *writeCall, write storagebackend.WriteRequest) (*storefmt.Document, []string, error) {
	doc, warnings, err := h.send(ctx, call, write)
	call.answered()
	h.logPrune(call.req.Verb, call.req.Path, call.tokenLabel, doc)
	h.logUnknownPrune(call.req.Verb, call, err)
	return doc, warnings, err
}

// send hands the write to the store. A store behind a write gate
// (backend.NotingStore) is told what the sender may read and answers with
// what the gate let through; a bare one has no notes.
func (h *Handler) send(ctx context.Context, call *writeCall, write storagebackend.WriteRequest) (*storefmt.Document, []string, error) {
	appending := call.req.Verb == protocol.VerbAppend
	noting, gated := h.store.(storagebackend.NotingStore)
	switch {
	case gated && appending:
		return noting.AppendNoted(ctx, write, storagebackend.Sender{Readable: h.readableBy(call.req)})
	case gated:
		return noting.PublishNoted(ctx, write, storagebackend.Sender{Readable: h.readableBy(call.req)})
	case appending:
		doc, err := h.store.Append(ctx, write)
		return doc, nil, err
	}
	doc, err := h.store.Publish(ctx, write)
	return doc, nil, err
}

// writtenResponse is the created response for a landed write: the version
// it made, so a writer need not fetch to cite it; what the gate let through
// rides along under the reserved warning key.
func writtenResponse(doc *storefmt.Document, warnings []string) protocol.Response {
	resp := protocol.Response{Status: protocol.StatusCreated, Metadata: make(map[string]string, 5)}
	stampVersion(resp.Metadata, doc)
	if len(warnings) > 0 {
		resp.Metadata["warning"] = strings.Join(warnings, "; ")
	}
	return resp
}

// refusal is a store error the client can act on, with its response.
type refusal struct {
	status  string
	message string
	reason  string
}

// classifyRefusal maps backend-neutral refusals; nil means a server fault.
func classifyRefusal(err error) *refusal {
	var rejection storagebackend.Rejection
	switch {
	case errors.Is(err, storefmt.ErrPathCollision):
		return &refusal{status: protocol.StatusBadRequest, message: err.Error(), reason: "path collision"}
	case errors.Is(err, storagebackend.ErrReadOnly):
		return &refusal{status: protocol.StatusNotPermitted, message: "server is read-only", reason: "read-only store"}
	case errors.Is(err, storagebackend.ErrQuota):
		return &refusal{status: protocol.StatusNotPermitted, message: err.Error(), reason: "quota"}
	case errors.As(err, &rejection):
		return &refusal{status: protocol.StatusBadRequest, message: rejection.RejectionMessage(), reason: "rejected"}
	case errors.Is(err, storagebackend.ErrRejected):
		return &refusal{status: protocol.StatusBadRequest, message: err.Error(), reason: "rejected"}
	}
	return nil
}

// writePublishError maps a Publish failure onto the PUBLISH response, covering
// every sentinel in the DocumentStore error contract.
func (h *Handler) writePublishError(call *writeCall, expectedVersion int, doc *storefmt.Document, err error) {
	w, req, tokenLabel := call.w, call.req, call.tokenLabel
	refused := classifyRefusal(err)
	outcome := h.outcome(call)
	switch {
	case errors.Is(err, storefmt.ErrConflict):
		outcome.Info("publish conflict", "audit", true, "operation", "PUBLISH", "path", sanitize(req.Path), "expected_version", expectedVersion, "server_version", doc.Version, "token_label", sanitize(tokenLabel), "success", false)
		var body string
		if expectedVersion == 0 {
			body = fmt.Sprintf("# Version Conflict\n\nA document already exists at this path (version %d).\n\nFetch the current version and publish with the correct expected-version to update it.\n", doc.Version)
		} else {
			body = fmt.Sprintf("# Version Conflict\n\nThe document has been modified since you last fetched it.\n\nYour version: %d\nServer version: %d\n\nPlease fetch the latest version and reapply your edits.\n", expectedVersion, doc.Version)
		}
		h.writeResponse(w, protocol.Response{
			Status: protocol.StatusConflict,
			Metadata: map[string]string{
				"your-version":   strconv.Itoa(expectedVersion),
				"server-version": strconv.Itoa(doc.Version),
			},
			Body: body,
		})
	case errors.Is(err, storefmt.ErrNotModified):
		outcome.Info("publish unchanged", "audit", true, "operation", "PUBLISH", "path", sanitize(req.Path), "version", doc.Version, "token_label", sanitize(tokenLabel), "success", true)
		h.writeResponse(w, protocol.Response{
			Status: protocol.StatusOK,
			Metadata: map[string]string{
				"version":  strconv.Itoa(doc.Version),
				"modified": doc.Modified.Format(time.RFC3339),
			},
		})
	case errors.Is(err, storefmt.ErrArchived):
		outcome.Info("publish rejected", "audit", true, "operation", "PUBLISH", "path", sanitize(req.Path), "token_label", sanitize(tokenLabel), "success", false, "reason", "archived")
		h.writeError(w, protocol.StatusArchived, "document is archived; unarchive first")
	case errors.Is(err, storagebackend.ErrNotFound):
		outcome.Info("publish failed", "audit", true, "operation", "PUBLISH", "path", sanitize(req.Path), "token_label", sanitize(tokenLabel), "success", false, "reason", "not found")
		h.writeError(w, protocol.StatusNotFound, req.Path+" not found")
	case errors.Is(err, storefmt.ErrSizeLimit):
		outcome.Info("publish rejected", "audit", true, "operation", "PUBLISH", "path", sanitize(req.Path), "token_label", sanitize(tokenLabel), "success", false, "reason", "size limit exceeded")
		h.writeError(w, protocol.StatusServerError, "content exceeds size limit")
	case errors.Is(err, storefmt.ErrInvalidMeta):
		outcome.Info("publish rejected", "audit", true, "operation", "PUBLISH", "path", sanitize(req.Path), "token_label", sanitize(tokenLabel), "success", false, "reason", "invalid metadata", "detail", sanitize(err.Error()))
		h.writeError(w, protocol.StatusBadRequest, err.Error())
	case refused != nil:
		outcome.Info("publish rejected", "audit", true, "operation", "PUBLISH", "path", sanitize(req.Path), "token_label", sanitize(tokenLabel), "success", false, "reason", refused.reason)
		h.writeError(w, refused.status, refused.message)
	default:
		outcome.Error("publish failed", "audit", true, "operation", "PUBLISH", "path", sanitize(req.Path), "token_label", sanitize(tokenLabel), "success", false, "error", err)
		h.failWrite(w, err)
	}
}

func (h *Handler) handleAppend(ctx context.Context, call *writeCall) {
	w, req, tokenLabel := call.w, call.req, call.tokenLabel

	// Contract before the empty-body check: a non-.md path is rejected as
	// bad-request rather than reported as a missing body.
	if err := storefmt.ValidateDocumentText(req.Path, req.Body); err != nil {
		h.rejectRequest(call, protocol.StatusBadRequest, "invalid document", err.Error())
		return
	}
	if req.Body == "" {
		h.rejectRequest(call, protocol.StatusServerError, "empty body", "append requires a body")
		return
	}

	pubMeta, ok := h.admitMeta(ctx, call)
	if !ok {
		return
	}

	ev := req.Metadata["expected-version"]
	if ev == "" {
		h.rejectRequest(call, protocol.StatusBadRequest, "invalid expected-version", "APPEND requires expected-version metadata")
		return
	}
	expectedVersion, err := strconv.Atoi(ev)
	if err != nil || expectedVersion < 1 {
		h.rejectRequest(call, protocol.StatusBadRequest, "invalid expected-version", "invalid expected-version for APPEND (must be >= 1)")
		return
	}

	doc, warnings, err := h.commit(ctx, call, storagebackend.WriteRequest{Path: req.Path, ExpectedVersion: expectedVersion, Content: []byte(req.Body), Metadata: pubMeta})
	if err != nil {
		h.writeAppendError(call, expectedVersion, doc, err)
		return
	}

	h.outcome(call).Info("append", "audit", true, "operation", "APPEND", "path", sanitize(req.Path), "version", doc.Version, "token_label", sanitize(tokenLabel), "success", true, "size_bytes", len(req.Body), "warnings", len(warnings))
	h.writeResponse(w, writtenResponse(doc, warnings))
}

func (h *Handler) writeAppendError(call *writeCall, expectedVersion int, doc *storefmt.Document, err error) {
	w, req, tokenLabel := call.w, call.req, call.tokenLabel
	refused := classifyRefusal(err)
	outcome := h.outcome(call)
	switch {
	case errors.Is(err, storefmt.ErrConflict):
		outcome.Info("append conflict", "audit", true, "operation", "APPEND", "path", sanitize(req.Path), "expected_version", expectedVersion, "server_version", doc.Version, "token_label", sanitize(tokenLabel), "success", false)
		body := fmt.Sprintf("# Version Conflict\n\nThe document has been modified since you last fetched it.\n\nYour version: %d\nServer version: %d\n\nFetch the latest version and verify whether your append was applied before retrying.\n", expectedVersion, doc.Version)
		h.writeResponse(w, protocol.Response{
			Status: protocol.StatusConflict,
			Metadata: map[string]string{
				"your-version":   strconv.Itoa(expectedVersion),
				"server-version": strconv.Itoa(doc.Version),
			},
			Body: body,
		})
	case errors.Is(err, storefmt.ErrArchived):
		outcome.Info("append rejected", "audit", true, "operation", "APPEND", "path", sanitize(req.Path), "token_label", sanitize(tokenLabel), "success", false, "reason", "archived")
		h.writeError(w, protocol.StatusArchived, "document is archived; unarchive first")
	case errors.Is(err, storagebackend.ErrNotFound):
		outcome.Info("append failed", "audit", true, "operation", "APPEND", "path", sanitize(req.Path), "token_label", sanitize(tokenLabel), "success", false, "reason", "not found")
		h.writeError(w, protocol.StatusNotFound, req.Path+" not found")
	case errors.Is(err, storefmt.ErrSizeLimit):
		outcome.Info("append rejected", "audit", true, "operation", "APPEND", "path", sanitize(req.Path), "token_label", sanitize(tokenLabel), "success", false, "reason", "size limit exceeded")
		h.writeError(w, protocol.StatusServerError, "content exceeds size limit")
	case errors.Is(err, storefmt.ErrInvalidMeta):
		outcome.Info("append rejected", "audit", true, "operation", "APPEND", "path", sanitize(req.Path), "token_label", sanitize(tokenLabel), "success", false, "reason", "merged metadata invalid", "detail", sanitize(err.Error()))
		h.writeError(w, protocol.StatusBadRequest, err.Error())
	case refused != nil:
		outcome.Info("append rejected", "audit", true, "operation", "APPEND", "path", sanitize(req.Path), "token_label", sanitize(tokenLabel), "success", false, "reason", refused.reason)
		h.writeError(w, refused.status, refused.message)
	default:
		outcome.Error("append failed", "audit", true, "operation", "APPEND", "path", sanitize(req.Path), "token_label", sanitize(tokenLabel), "success", false, "error", err)
		h.failWrite(w, err)
	}
}

// logPrune audit-logs retention pruning. Deletions must be attributable, so
// it runs on every write outcome carrying a prune result, conflict paths
// included: there the write and its prune happened despite the response.
func (h *Handler) logPrune(operation, reqPath, tokenLabel string, doc *storefmt.Document) {
	if doc == nil || doc.Prune == nil {
		return
	}
	p := doc.Prune
	if p.Err != nil {
		h.logger.Error("prune incomplete", "audit", true, "operation", operation, "path", sanitize(reqPath), "pruned_from", p.From, "pruned_to", p.To, "token_label", sanitize(tokenLabel), "success", false, "error", p.Err)
		return
	}
	h.logger.Info("prune", "audit", true, "operation", operation, "path", sanitize(reqPath), "pruned_from", p.From, "pruned_to", p.To, "token_label", sanitize(tokenLabel), "success", true)
}

// logUnknownPrune attributes a prune a write may yet make: its commit outcome
// is unknown, and a late commit's deletions must still name the writer.
func (h *Handler) logUnknownPrune(operation string, call *writeCall, err error) {
	keep := storefmt.RetentionValue(call.req.Metadata)
	if keep <= 0 || !errors.Is(err, storagebackend.ErrOutcomeUnknown) {
		return
	}
	h.logger.Warn("prune outcome unknown", "audit", true, "operation", operation, "path", sanitize(call.req.Path), "retention", keep, "token_label", sanitize(call.tokenLabel), "error", err)
}
