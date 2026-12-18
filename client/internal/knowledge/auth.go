package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/internal/tokens"
	"golang.org/x/oauth2"
)

func httpClient() *http.Client {
	return &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (s System) oauth() *oauth2.Config {
	return &oauth2.Config{ClientID: "demarkus-terminal", Endpoint: oauth2.Endpoint{
		DeviceAuthURL: s.origin + "/device/authorize", TokenURL: s.origin + "/device/token", AuthStyle: oauth2.AuthStyleInParams,
	}}
}

func authError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if reply, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
		return fmt.Errorf("broker authorization failed (%d, %q)", reply.Response.StatusCode, reply.ErrorCode)
	}
	return errors.New("broker authorization failed (check the broker URL and TLS connection)")
}

func (s System) issuer(ctx context.Context) (issuer System, resource string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.origin+"/.well-known/oauth-protected-resource/mcp", http.NoBody)
	if err != nil {
		return System{}, "", err
	}
	res, err := httpClient().Do(req)
	if err != nil {
		return System{}, "", err
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusOK {
		return System{}, "", fmt.Errorf("discover Knowledge issuer: %s", res.Status)
	}
	var metadata struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&metadata); err != nil {
		return System{}, "", fmt.Errorf("read Knowledge issuer: %w", err)
	}
	if !s.matchesEndpoint(metadata.Resource, "/mcp") || len(metadata.Servers) != 1 {
		return System{}, "", errors.New("unexpected Knowledge resource or issuer list")
	}
	issuer, err = parseOrigin(metadata.Servers[0])
	return issuer, metadata.Resource, err
}

func authorizeDevice(ctx context.Context, cfg *oauth2.Config, resource string) (device *oauth2.DeviceAuthResponse, err error) {
	form := url.Values{"client_id": {cfg.ClientID}, "resource": {resource}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.Endpoint.DeviceAuthURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	start := time.Now()
	res, err := httpClient().Do(req)
	if err != nil {
		return nil, authError(ctx, err)
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	payload := json.NewDecoder(io.LimitReader(res.Body, 65536))
	if res.StatusCode != http.StatusOK {
		var refusal struct {
			Code string `json:"error"`
		}
		if err := payload.Decode(&refusal); err != nil {
			return nil, fmt.Errorf("device authorization failed (%d): invalid response", res.StatusCode)
		}
		return nil, fmt.Errorf("device authorization failed (%d, %q)", res.StatusCode, refusal.Code)
	}
	device = new(oauth2.DeviceAuthResponse)
	if err := payload.Decode(device); err != nil {
		return nil, errors.New("invalid device authorization response")
	}
	if !device.Expiry.IsZero() {
		device.Expiry = device.Expiry.Add(-time.Since(start))
	}
	return device, ctx.Err()
}

// Login authorizes the terminal with the broker's device flow.
func (s System) Login(ctx context.Context, out io.Writer) error {
	return s.withOriginLock(ctx, "login", func(string) error { return s.login(ctx, out) })
}

func (s System) login(ctx context.Context, out io.Writer) error {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, httpClient())
	if err := s.withStore(ctx, func(store *tokens.Store) error { return store.CheckWritable(ctx) }); err != nil {
		return fmt.Errorf("prepare Knowledge session: %w", err)
	}
	issuer, resource, err := s.issuer(ctx)
	if err != nil {
		return err
	}
	cfg := issuer.oauth()
	device, err := authorizeDevice(ctx, cfg, resource)
	if err != nil {
		return err
	}
	if device.DeviceCode == "" || device.UserCode == "" || !issuer.matchesEndpoint(device.VerificationURI, "/device") || device.Interval < 0 || device.Interval > 3600 || device.Expiry.IsZero() {
		return errors.New("invalid Knowledge device authorization response")
	}
	if _, err := fmt.Fprintf(out, "Open %s and enter code %q. Waiting for sign-in…\n", device.VerificationURI, device.UserCode); err != nil {
		return err
	}
	token, err := cfg.DeviceAccessToken(ctx, device, oauth2.SetAuthURLParam("resource", resource))
	if err != nil {
		return deviceError(ctx, err, device.Expiry)
	}
	return s.saveLogin(ctx, issuer, token)
}

func deviceError(ctx context.Context, err error, expiry time.Time) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	reply, ok := errors.AsType[*oauth2.RetrieveError](err)
	if (ok && reply.ErrorCode == "expired_token") || (errors.Is(err, context.DeadlineExceeded) && !time.Now().Before(expiry)) {
		return errors.New("device code expired, restart sign-in with demarkus knowledge login")
	}
	return authError(ctx, err)
}
