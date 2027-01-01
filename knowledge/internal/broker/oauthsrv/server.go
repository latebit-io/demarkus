package oauthsrv

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/latebit-io/demarkus/knowledge/internal/broker/core"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/httpauth"
	"github.com/latebit-io/demarkus/server/blob"
)

// stateCookieName is the name of the signed cookie holding the OIDC state
// nonce + expiry. The browser sends it back on /auth/callback so the
// broker can cross-check against the OAuth `state` query parameter
// (defense against login-CSRF / IdP-mixup).
const stateCookieName = "broker_oidc_state"

// Server is the broker's HTTP layer: the OAuth surface and the management
// API. Tests pass a fake Verifier and a fake clientset and exercise every
// route end-to-end without network or kube.
type Server struct {
	cfg *core.Config
	// worlds is the live world set /me/install lists from.
	worlds    *core.WorldRegistry
	signer    *Signer
	verifier  core.Verifier
	discovery *Discovery
	log       *slog.Logger
	clock     func() time.Time

	// deviceStore and authCodeStore keep in-flight grants in one shared
	// Secret, so a login may cross replicas; refreshStore and dynamicClients
	// keep one object per record in the state bucket.
	deviceStore    *deviceStore
	authCodeStore  *authCodeStore
	refreshStore   *RefreshStore
	dynamicClients *DynamicClientStore

	// idTokenSigner signs broker id_tokens on the refresh grant path and
	// serves its key at /.well-known/jwks.json; jwks is nil without it.
	idTokenSigner *core.IDTokenSigner
	jwks          *jwksHandler

	// draining flips /readyz to 503 before shutdown so the load balancer
	// stops routing new sessions to this pod.
	draining atomic.Bool

	// subjectReg limits /me/install per subject, loginReg /auth/login per
	// IP; nil when the limiter is disabled, and the middleware passes through.
	subjectReg *core.RateLimitRegistry
	loginReg   *core.RateLimitRegistry
	// trustForwardedFor is hoisted so ipRateLimit does not reach into Config.
	trustForwardedFor bool
}

// ServerDeps is what NewServer needs built in advance, so the constructor
// stays cheap enough for tests to call directly. Discovery and IDTokenSigner
// are optional; Routes skips their registrations when absent.
type ServerDeps struct {
	// SharedDeps carries the composed verifier, clock, log and subject
	// limiter the gateway uses too.
	core.SharedDeps
	Signer *Signer
	// Store holds the in-flight grants; State the refresh records and
	// client registrations.
	Store core.SecretStore
	State blob.Store
	// Discovery requires IDTokenSigner: the document advertises jwks_uri.
	Discovery     *Discovery
	IDTokenSigner *core.IDTokenSigner
	// LoginLimiter is this listener's own, keyed by client IP.
	LoginLimiter *core.RateLimitRegistry
}

// NewServer wires a Server from its dependencies.
func NewServer(cfg *core.Config, deps ServerDeps) *Server {
	log := deps.Log
	if log == nil {
		log = slog.Default()
	}
	clock := deps.Clock
	if clock == nil {
		clock = time.Now
	}
	// A discovery document advertising jwks_uri at an unregistered route
	// breaks strict OIDC clients at key discovery; a programming error,
	// not a runtime state, hence the panic.
	if deps.Discovery != nil && deps.IDTokenSigner == nil {
		panic("broker: NewServer with discovery != nil requires idTokenSigner; otherwise the well-known doc would advertise jwks_uri at a route that is not registered")
	}
	// cfg carries resolved defaults: LoadConfig and the test configs apply them.
	pollInterval := cfg.Server.DevicePollInterval
	grants := &grantStore{store: deps.Store, ref: core.OAuthStateRef(cfg), clock: clock, grace: pollInterval}
	// Without a shared registry the server lists the static worlds alone.
	worlds := deps.Worlds
	if worlds == nil {
		worlds = core.NewWorldRegistry(cfg.Worlds)
	}
	s := &Server{
		cfg:               cfg,
		worlds:            worlds,
		signer:            deps.Signer,
		verifier:          deps.Verifier,
		discovery:         deps.Discovery,
		idTokenSigner:     deps.IDTokenSigner,
		log:               log,
		clock:             clock,
		deviceStore:       &deviceStore{grants: grants, expiresIn: cfg.Server.DeviceCodeTTL, pollInterval: pollInterval},
		authCodeStore:     &authCodeStore{grants: grants, codeTTL: defaultAuthCodeTTL},
		refreshStore:      NewRefreshStore(cfg, deps.State, log),
		dynamicClients:    NewDynamicClientStore(deps.State),
		subjectReg:        deps.SubjectLimiter,
		loginReg:          deps.LoginLimiter,
		trustForwardedFor: cfg.RateLimit.TrustForwardedFor,
	}
	if deps.IDTokenSigner != nil {
		jwks, err := newJWKSHandler(deps.IDTokenSigner, log)
		if err != nil {
			// Marshal failure is purely a programming error — the
			// JWK struct cannot legitimately fail to serialize.
			// Panic rather than hide the surface as silently
			// missing; the broker is unsafe to serve refresh
			// grants without a verifiable JWKS.
			panic(fmt.Sprintf("broker: render JWKS at startup: %v", err))
		}
		s.jwks = jwks
	}
	return s
}

// Routes is the management API alone on a mux, for tests.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	s.Register(mux)
	return mux
}

// Register mounts the management API on a shared mux. Probes and
// /auth/callback run bare (the state cookie is the callback's gate),
// /auth/login behind the IP limiter, /me/install behind requireAuth and the subject limiter.
func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /readyz", s.readyz)
	// Discovery is public and unrate-limited (fetched once per join, cached via
	// Cache-Control). The RFC 8414 path aliases the same document; §3.3 requires
	// it on the issuer's origin, which is this listener.
	if s.discovery != nil {
		mux.Handle("GET /.well-known/openid-configuration", s.discovery.Handler())
		mux.Handle("GET /.well-known/oauth-authorization-server", s.discovery.Handler())
	}
	// JWKS: served only when the broker has a signing key. Public,
	// unauthenticated, no rate limit — same posture as the OIDC
	// discovery doc (every OAuth client library expects the JWKS
	// available without auth so it can validate id_tokens against
	// the issuer the discovery doc advertises).
	if s.jwks != nil {
		mux.Handle("GET /.well-known/jwks.json", s.jwks)
	}
	mux.Handle("GET /auth/login", s.ipRateLimit(http.HandlerFunc(s.authLogin)))
	mux.HandleFunc("GET /auth/callback", s.authCallback)
	// RFC 8628 device-flow surface. All POST surfaces sit behind the
	// IP rate limiter — they're unauthenticated by design and a
	// script can probe POST /device for the 302-vs-400 transition to
	// brute-force active user_codes; the alphabet space makes that
	// math infeasible (~30^8) but the limiter cuts the attack rate to
	// a small fixed per-IP cap as defense-in-depth. /device GET (the
	// HTML form) is unprotected: humans hand-typing codes rarely hit
	// any rate threshold, and serving a static page has no state to
	// leak.
	mux.Handle("POST /device/authorize", s.ipRateLimit(limitForm(http.HandlerFunc(s.deviceAuthorize))))
	mux.HandleFunc("GET /device", s.deviceFormGet)
	mux.Handle("POST /device", s.ipRateLimit(limitForm(http.HandlerFunc(s.deviceFormPost))))
	mux.Handle("POST /device/token", s.ipRateLimit(limitForm(http.HandlerFunc(s.deviceToken))))
	// RFC 7591 dynamic client registration. Open (unauthenticated) per
	// the spec's §2 open-registration mode; rubber-stamps any caller
	// because the broker's actual access control lives at the
	// id_token verification + per-world Allow list, not the client_id
	// layer. IP rate limiter caps per-IP /register churn the same way
	// it gates the device-flow POSTs. See register.go for the full
	// rationale.
	mux.Handle("POST /register", s.ipRateLimit(http.HandlerFunc(s.register)))
	// /oauth/authorize stub. The discovery doc advertises this URL as
	// `authorization_endpoint` to keep MCP clients from defaulting back
	// to the upstream IdP's authorize URL (where the broker's DCR-minted
	// client_id is unknown). GET + POST both routed at the same handler
	// per RFC 6749 §3.1. See oauth_authorize.go for the probe rationale.
	mux.Handle("GET /oauth/authorize", s.ipRateLimit(http.HandlerFunc(s.oauthAuthorize)))
	mux.Handle("POST /oauth/authorize", s.ipRateLimit(limitForm(http.HandlerFunc(s.oauthAuthorize))))
	mux.Handle("POST "+consentPath, s.ipRateLimit(limitForm(http.HandlerFunc(s.oauthConsent))))
	// RFC 7009 token revocation. Unauthenticated (possession of
	// the token IS the authz signal) under the IP limiter for
	// defense-in-depth. Operates on refresh tokens only.
	mux.Handle("POST /token/revoke", s.ipRateLimit(limitForm(http.HandlerFunc(s.tokenRevoke))))
	// /me/install verifies the bearer, rate-limits by subject, and lists
	// readable worlds without token material.
	mux.Handle("GET /me/install", s.requireAuth(httpauth.SubjectRateLimit(s.subjectReg, s.log, http.HandlerFunc(s.meInstall))))
}

// BeginDrain makes /readyz answer 503 from now on; the caller shuts the
// listeners down afterwards.
func (s *Server) BeginDrain() { s.draining.Store(true) }

// RefreshStore exposes the refresh token store so the Sweeper shares the
// one instance; the Server owns construction, callers borrow.
func (s *Server) RefreshStore() *RefreshStore { return s.refreshStore }

// DynamicClients is the registration store, swept and imported at start.
func (s *Server) DynamicClients() *DynamicClientStore { return s.dynamicClients }

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte("ok")); err != nil {
		s.log.Debug("write probe response", "error", err)
	}
}

// readyz is "process is up and not draining"; dependency probes can join later.
func (s *Server) readyz(w http.ResponseWriter, _ *http.Request) {
	if s.draining.Load() {
		http.Error(w, "draining", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte("ready")); err != nil {
		s.log.Debug("write probe response", "error", err)
	}
}

// resourceParam reads an RFC 8707 `resource`: blank when absent, canonical
// when it names a configured gateway, else an error for invalid_target.
func (s *Server) resourceParam(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	resource, err := core.CanonicalResource(raw)
	if err != nil {
		return "", err
	}
	if !slices.Contains(s.cfg.Server.Resources(), resource) {
		return "", fmt.Errorf("resource %q is not served by this broker", resource)
	}
	return resource, nil
}

// bindResource settles the resource a grant mints for: the request's when it
// names one (it must match a bound grant), else the grant's own binding.
func bindResource(claims *core.Claims, requested string) (core.Claims, error) {
	if requested == "" {
		return *claims, nil
	}
	if claims.Resource != "" && claims.Resource != requested {
		return core.Claims{}, fmt.Errorf("resource %q differs from the grant's", requested)
	}
	return claims.BoundTo(requested), nil
}

func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	var state State
	// The device cookie's grant key moves into the signed state, so the
	// callback dispatches on a tamper-evident value; the cookie is cleared.
	if cookie, cerr := r.Cookie(deviceCookieName); cerr == nil && cookie.Value != "" {
		ok, lookupErr := s.deviceStore.Exists(r.Context(), cookie.Value)
		if lookupErr != nil {
			s.log.ErrorContext(r.Context(), "broker: device grant lookup", "err", lookupErr)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if ok {
			state.DeviceKey = cookie.Value
		}
		s.clearDeviceCookie(w)
	}
	nonce, err := s.setStateCookie(w, stateCookieName, "/auth/callback", state)
	if err != nil {
		s.log.ErrorContext(r.Context(), "broker: sign state", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, s.verifier.AuthCodeURL(nonce), http.StatusFound)
}

func (s *Server) authCallback(w http.ResponseWriter, r *http.Request) {
	queryState := r.URL.Query().Get("state")
	if queryState == "" {
		http.Error(w, "missing state", http.StatusBadRequest)
		return
	}
	cookie, err := r.Cookie(stateCookieName)
	if err != nil {
		http.Error(w, "missing state cookie", http.StatusBadRequest)
		return
	}
	state, err := s.signer.Verify(cookie.Value)
	if err != nil {
		s.log.WarnContext(r.Context(), "broker: state cookie invalid", "err", err)
		http.Error(w, "invalid state", http.StatusUnauthorized)
		return
	}
	if subtle.ConstantTimeCompare([]byte(state.Nonce), []byte(queryState)) != 1 {
		// Fingerprints only: the cookie holding the expected nonce is still live here.
		s.log.WarnContext(r.Context(), "broker: state mismatch", "want", core.HashSubject(state.Nonce), "got", core.HashSubject(queryState))
		http.Error(w, "state mismatch", http.StatusUnauthorized)
		return
	}
	// State cookie has done its job — clear it before any branch so
	// even error paths can't replay the nonce.
	s.clearCookie(w, stateCookieName, "/auth/callback")

	// Device dispatch rides the signed State minted at the latest
	// /auth/login, so a stale device cookie cannot route a later login.
	if state.DeviceKey != "" {
		s.deviceCallback(w, r, state.DeviceKey)
		return
	}
	// The signed State carries the authorize request /oauth/authorize set,
	// so only a request this broker validated resumes here.
	if state.AuthCode != nil {
		s.authCodeCallback(w, r, state.AuthCode)
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "missing code", http.StatusBadRequest)
		return
	}

	exchange, err := s.verifier.Exchange(r.Context(), code)
	if err != nil {
		s.log.WarnContext(r.Context(), "broker: oauth exchange failed", "err", err)
		http.Error(w, "oauth exchange failed", http.StatusUnauthorized)
		return
	}
	claims := exchange.Claims
	if err := core.GateIdentity(s.cfg.OIDC.AllowDomains, &claims); err != nil {
		s.log.InfoContext(r.Context(), "broker: identity rejected", "err", err, "subject", core.HashSubject(claims.Subject), "hd", claims.HD)
		http.Error(w, strings.TrimPrefix(err.Error(), "broker: "), http.StatusForbidden)
		return
	}
	// Publish tokens remain broker-internal; installability rules live
	// in listInstallableWorlds (one fail-closed policy site).
	out := s.listInstallableWorlds(r.Context(), &claims)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	s.log.InfoContext(r.Context(), "broker: login succeeded", "subject", core.HashSubject(claims.Subject), "worlds", len(out))
	s.writeJSON(w, http.StatusOK, installResponse{
		Email:  claims.Email,
		Worlds: out,
	})
}

// maxFormBytes bounds an OAuth form body; the largest real field is a JWT sized token.
const maxFormBytes = 64 << 10

// limitForm caps the body before ParseForm, which otherwise reads up to 10 MB
// from an unauthenticated caller.
func limitForm(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		s.log.Debug("write JSON response", "response_status", status, "error", err)
	}
}
