package gateway

import (
	"context"
	"encoding/base64"
	"net/http"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/latebit-io/demarkus/client/mcpbind"
	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

const maxAgentBytes = 128

type agentKey struct{}

type sessionAgent struct {
	id, name, issued string
}

func validAgent(name string) bool {
	return name != "" && len(name) <= maxAgentBytes && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl)
}

func parseSession(raw string) sessionAgent {
	id, label, ok := strings.Cut(raw, ".")
	if !ok || id == "" || len(label) > base64.RawURLEncoding.EncodedLen(maxAgentBytes) {
		return sessionAgent{id: raw}
	}
	name, err := base64.RawURLEncoding.Strict().DecodeString(label)
	if err != nil || !validAgent(string(name)) {
		return sessionAgent{id: raw}
	}
	return sessionAgent{id: strings.Clone(id), name: string(name)}
}

func rememberAgent(ctx context.Context, _ any, req *mcp.InitializeRequest, _ *mcp.InitializeResult) {
	if session, ok := ctx.Value(agentKey{}).(*sessionAgent); ok && validAgent(req.Params.ClientInfo.Name) {
		session.issued = req.Params.ClientInfo.Name
	}
}

type sessionWriter struct {
	http.ResponseWriter
	session *sessionAgent
}

func (w *sessionWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *sessionWriter) WriteHeader(status int) {
	if id := w.Header().Get(mcpserver.HeaderKeySessionID); id != "" && w.session.issued != "" {
		w.Header().Set(mcpserver.HeaderKeySessionID, id+"."+base64.RawURLEncoding.EncodeToString([]byte(w.session.issued)))
	}
	w.ResponseWriter.WriteHeader(status)
}

func sessionAgents(next http.Handler) http.Handler {
	plain := os.Getenv("DEMARKUS_MCP_PLAIN_SESSION_IDS") == "1"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := parseSession(r.Header.Get(mcpserver.HeaderKeySessionID))
		method := r.Header.Get(mcp.HeaderMethod)
		if session.name != "" {
			r.Header.Set(mcpserver.HeaderKeySessionID, session.id)
		}
		if !plain && r.Method == http.MethodPost && (method == "" || method == string(mcp.MethodInitialize)) {
			out := &sessionWriter{ResponseWriter: w, session: &session}
			w = out
			if f, ok := out.ResponseWriter.(http.Flusher); ok {
				w = struct {
					*sessionWriter
					http.Flusher
				}{out, f}
			}
		} else if session.name == "" {
			next.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), agentKey{}, &session)))
	})
}

func toolAgent(ctx context.Context) string {
	name := mcpbind.ClientName(ctx)
	if name == mcpbind.UnknownClient {
		session, ok := ctx.Value(agentKey{}).(*sessionAgent)
		if ok && session.name != "" && session.id == sessionIDFromContext(ctx) {
			return session.name
		}
	}
	return name
}
