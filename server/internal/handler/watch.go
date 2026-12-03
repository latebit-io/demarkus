package handler

import (
	"context"
	"errors"
	"io"
	"strconv"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/storefmt"
	"github.com/latebit-io/demarkus/server/internal/auth"
	"github.com/latebit-io/demarkus/server/internal/fanout"
)

// serveWatch attaches the stream to the world's fan-out and pumps blocks
// until the stream, the hub or the authorization ends it (SPEC §6.8).
func (h *Handler) serveWatch(ctx context.Context, w io.Writer, req protocol.Request) {
	if h.watches == nil {
		h.writeError(w, protocol.StatusBadRequest, "unsupported verb: "+protocol.VerbWatch)
		return
	}
	if h.refuseHashPath(w, req.Path) {
		return
	}
	var since protocol.Cursor
	if raw := req.Metadata["since"]; raw != "" {
		var err error
		if since, err = protocol.ParseCursor(raw); err != nil {
			h.writeError(w, protocol.StatusBadRequest, "invalid since cursor")
			return
		}
	}
	backlog, err := watchBacklog(req.Metadata["backlog"], since)
	if err != nil {
		h.writeError(w, protocol.StatusBadRequest, err.Error())
		return
	}
	coalesce := req.Metadata["coalesce"]
	if coalesce != "" && coalesce != "path" {
		h.writeError(w, protocol.StatusBadRequest, "unsupported coalesce: "+coalesce)
		return
	}
	// A bearer's watch ends when the bearer lapses; the client resumes from
	// the terminal cursor with a fresh one.
	if grant, ok := protocol.GrantFrom(ctx); ok && !grant.Expires.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadlineCause(ctx, grant.Expires, auth.ErrTokenExpired)
		defer cancel()
	}
	scope := storefmt.ScopePath(req.Path)
	err = h.watches.Serve(ctx, fanout.Request{Scope: scope, Token: req.Metadata["auth"], Since: since, Coalesce: coalesce != "", Backlog: backlog}, w)
	var limited *fanout.LimitError
	switch {
	case errors.As(err, &limited):
		h.logger.Warn("watch limit reached", "limit", limited.Limit)
		h.writeError(w, protocol.StatusRateLimited, err.Error())
	case auth.IsDenial(err):
		h.Deny(w, req, err)
	case err != nil:
		h.logger.Error("watch failed", "path", sanitize(scope), "error", err)
		h.writeError(w, protocol.StatusServerError, "watch failed")
	}
}

// watchBacklog reads the backlog key: a count of events, meaningful only for
// a watch that names no since.
func watchBacklog(raw string, since protocol.Cursor) (uint64, error) {
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(raw, 10, 64)
	switch {
	case err != nil:
		return 0, errors.New("invalid backlog")
	case !since.IsZero():
		return 0, errors.New("backlog and since are exclusive")
	}
	return n, nil
}

// refuseHashPath answers a write or watch on a reserved content address,
// where no document may exist (ADR 0035).
func (h *Handler) refuseHashPath(w io.Writer, path string) bool {
	if !protocol.IsReservedHashPath(path) {
		return false
	}
	h.writeError(w, protocol.StatusBadRequest, "paths matching /sha256-<hash> are reserved")
	return true
}
