package knowledge

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/internal/filelock"
	"github.com/latebit-io/demarkus/client/internal/tokens"
	"golang.org/x/oauth2"
)

// ErrLoginChanged prevents reusing pages across Knowledge logins.
var ErrLoginChanged = errors.New("the Knowledge login changed")

type session struct {
	Issuer     string
	LoginID    string
	Token      *oauth2.Token
	RotatingAt time.Time `json:",omitzero"`
}

func sessionPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".mark", "knowledge", "sessions.toml"), nil
}

func (s System) withOriginLock(ctx context.Context, scope string, fn func(string) error) error {
	path, err := sessionPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock := fmt.Sprintf("%s-%x", scope, sha256.Sum256([]byte(s.origin)))
	return filelock.WithContext(ctx, filepath.Join(dir, lock), func() error { return fn(path) })
}

func (s System) withStore(ctx context.Context, fn func(*tokens.Store) error) error {
	return s.withOriginLock(ctx, "session", func(path string) error {
		store, err := tokens.Load(path)
		if err != nil {
			return err
		}
		return fn(store)
	})
}

func (s System) save(ctx context.Context, store *tokens.Store, t session) error {
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return store.SetContext(ctx, s.origin, string(data))
}

func (s System) saveLogin(ctx context.Context, issuer System, token *oauth2.Token) error {
	login := session{Issuer: issuer.origin, LoginID: rand.Text(), Token: token}
	var committed bool
	err := s.withStore(ctx, func(store *tokens.Store) error {
		err := s.save(ctx, store, login)
		committed = s.saved(store).LoginID == login.LoginID
		return err
	})
	if err == nil || committed || token.RefreshToken == "" {
		return err
	}
	return errors.Join(fmt.Errorf("save Knowledge login: %w", err), issuer.revokeUnsaved(ctx, token.RefreshToken))
}

func (s System) revokeUnsaved(ctx context.Context, refresh string) (err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	form := url.Values{"token": {refresh}, "token_type_hint": {"refresh_token"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.origin+"/token/revoke", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("revoke unsaved Knowledge login: %w", err)
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusNoContent && res.StatusCode != http.StatusOK {
		return fmt.Errorf("revoke unsaved Knowledge login: HTTP %d", res.StatusCode)
	}
	return nil
}

// Logout forgets the local session.
func (s System) Logout(ctx context.Context) error {
	return s.withStore(ctx, func(store *tokens.Store) error { return store.RemoveContext(ctx, s.origin) })
}

func (s System) saved(store *tokens.Store) session {
	var saved session
	if json.Unmarshal([]byte(store.Get(s.origin)), &saved) != nil || saved.Token == nil || saved.Token.AccessToken == "" {
		return session{}
	}
	if saved.LoginID == "" {
		credential := cmp.Or(saved.Token.RefreshToken, saved.Token.AccessToken)
		saved.LoginID = fmt.Sprintf("legacy-%x", sha256.Sum256([]byte(credential)))
	}
	return saved
}

func (s System) environment() (session, error) {
	raw := os.Getenv("DEMARKUS_KNOWLEDGE_TOKEN")
	if raw == "" {
		return session{}, nil
	}
	bound, err := parseOrigin(os.Getenv("DEMARKUS_KNOWLEDGE_URL"))
	if err != nil {
		return session{}, fmt.Errorf("DEMARKUS_KNOWLEDGE_TOKEN requires a valid DEMARKUS_KNOWLEDGE_URL: %w", err)
	}
	if bound != s {
		return session{}, nil
	}
	return session{LoginID: fmt.Sprintf("env-%x", sha256.Sum256([]byte(raw))), Token: &oauth2.Token{AccessToken: raw}}, nil
}

// LoginID identifies the current login without refreshing it.
func (b *Reader) LoginID() (string, error) {
	env, err := b.system.environment()
	if err != nil || env.Token != nil {
		return env.LoginID, err
	}
	path, err := sessionPath()
	if err != nil {
		return "", err
	}
	store, err := tokens.Load(path)
	if err != nil {
		return "", err
	}
	return b.system.saved(store).LoginID, nil
}

func (s System) bearer(ctx context.Context, loginID string) (string, error) {
	env, err := s.environment()
	if err != nil {
		return "", err
	}
	if env.Token != nil {
		if loginID != "" && env.LoginID != loginID {
			return "", ErrLoginChanged
		}
		return env.Token.AccessToken, nil
	}
	var access string
	err = s.withStore(ctx, func(store *tokens.Store) error {
		saved := s.saved(store)
		if loginID != "" && saved.LoginID != loginID {
			return ErrLoginChanged
		}
		if saved.Token == nil {
			return fmt.Errorf("no usable session, run demarkus knowledge login %s", s.origin)
		}
		if saved.Token.Valid() {
			access = saved.Token.AccessToken
			return nil
		}
		next, err := s.rotate(ctx, store, saved)
		if err != nil {
			return err
		}
		access = next.AccessToken
		return ctx.Err()
	})
	return access, err
}
