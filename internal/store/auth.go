package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/naming"
)

// ErrPending means a `jove login` hasn't been approved yet.
var ErrPending = errors.New("authorization pending")

const (
	sessionPrefix  = "js_"
	apiTokenPrefix = "jt_"
	devicePrefix   = "jd_"
)

// Setting returns a server-wide setting, reporting false if it isn't set.
func (s *Store) Setting(ctx context.Context, key string) ([]byte, bool, error) {
	var v []byte
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return v, err == nil, err
}

func (s *Store) PutSetting(ctx context.Context, key string, value []byte) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, s.now().UnixMilli())
	return err
}

func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	return err
}

// GitHubIdentity is who GitHub says signed in.
type GitHubIdentity struct {
	ID        int64
	Login     string
	Name      string
	AvatarURL string
	Email     string
}

// SealedTokens are a person's GitHub tokens, already encrypted.
type SealedTokens struct {
	Access           []byte
	AccessExpiresAt  time.Time
	Refresh          []byte
	RefreshExpiresAt time.Time
}

// GitHubSignIn finds the person by GitHub account, or creates them with a
// handle taken from their GitHub login, and keeps their profile and tokens
// current. It reports whether the account is new.
func (s *Store) GitHubSignIn(ctx context.Context, id GitHubIdentity, tok SealedTokens) (User, bool, error) {
	var u User
	created := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `
			SELECT o.id, o.handle FROM users us JOIN owners o ON o.id = us.owner_id
			WHERE us.github_id = ?`, id.ID).Scan(&u.ID, &u.Handle)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if u.Handle, err = freeHandle(ctx, tx, id.Login, id.ID); err != nil {
				return err
			}
			if u.ID, err = s.insertOwner(ctx, tx, u.Handle, "user", strings.TrimSpace(id.Name)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO users (owner_id, github_id, github_login, avatar_url, email) VALUES (?, ?, ?, ?, ?)`,
				u.ID, id.ID, id.Login, id.AvatarURL, id.Email); err != nil {
				return err
			}
			created = true
		case err != nil:
			return err
		default:
			if _, err := tx.ExecContext(ctx,
				`UPDATE users SET github_login = ?, avatar_url = ?, email = COALESCE(NULLIF(?, ''), email) WHERE owner_id = ?`,
				id.Login, id.AvatarURL, id.Email, u.ID); err != nil {
				return err
			}
			if name := strings.TrimSpace(id.Name); name != "" {
				if _, err := tx.ExecContext(ctx, `UPDATE owners SET display_name = ? WHERE id = ?`, name, u.ID); err != nil {
					return err
				}
			}
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO github_tokens (user_id, access_token, access_expires_at, refresh_token, refresh_expires_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (user_id) DO UPDATE SET
				access_token = excluded.access_token, access_expires_at = excluded.access_expires_at,
				refresh_token = excluded.refresh_token, refresh_expires_at = excluded.refresh_expires_at,
				updated_at = excluded.updated_at`,
			u.ID, tok.Access, nullTime(tok.AccessExpiresAt), tok.Refresh, nullTime(tok.RefreshExpiresAt), s.now().UnixMilli())
		return err
	})
	return u, created, err
}

// freeHandle picks an unused handle for a GitHub login: the login itself if
// it's free and valid, else login-2, login-3, ...
func freeHandle(ctx context.Context, tx *sql.Tx, login string, githubID int64) (string, error) {
	base := strings.ToLower(login)
	candidates := []string{base}
	for i := 2; i < 100; i++ {
		candidates = append(candidates, fmt.Sprintf("%s-%d", base, i))
	}
	candidates = append(candidates, fmt.Sprintf("user-%d", githubID))
	for _, h := range candidates {
		if naming.ValidateHandle(h) != nil {
			continue
		}
		var taken int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM owners WHERE handle = ?`, h).Scan(&taken); err != nil {
			return "", err
		}
		if taken == 0 {
			return h, nil
		}
	}
	return "", errorf(ErrConflict, "couldn't find a free handle for %q", login)
}

// Profile is the signed-in person as the web app shows them.
func (s *Store) Profile(ctx context.Context, u User) (api.Me, error) {
	m := api.Me{Handle: u.Handle}
	err := s.db.QueryRowContext(ctx, `
		SELECT o.display_name, us.github_login, us.avatar_url
		FROM owners o JOIN users us ON us.owner_id = o.id WHERE o.id = ?`, u.ID).Scan(&m.DisplayName, &m.GitHubLogin, &m.AvatarURL)
	return m, err
}

// CreateSession starts a browser session and returns the cookie value.
func (s *Store) CreateSession(ctx context.Context, userID int64, ttl time.Duration) (string, error) {
	token, err := randomToken(sessionPrefix)
	if err != nil {
		return "", err
	}
	now := s.now()
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, created_at, expires_at, last_seen_at) VALUES (?, ?, ?, ?, ?)`,
		hashToken(token), userID, now.UnixMilli(), now.Add(ttl).UnixMilli(), now.UnixMilli())
	return token, err
}

// SessionUser returns the person a session cookie belongs to.
func (s *Store) SessionUser(ctx context.Context, token string) (User, error) {
	if !strings.HasPrefix(token, sessionPrefix) {
		return User{}, errorf(ErrUnauthorized, "not signed in")
	}
	var u User
	var expires, seen int64
	err := s.db.QueryRowContext(ctx, `
		SELECT o.id, o.handle, se.expires_at, se.last_seen_at
		FROM sessions se JOIN owners o ON o.id = se.user_id
		WHERE se.token_hash = ?`, hashToken(token)).Scan(&u.ID, &u.Handle, &expires, &seen)
	now := s.now().UnixMilli()
	if errors.Is(err, sql.ErrNoRows) || (err == nil && expires < now) {
		return User{}, errorf(ErrUnauthorized, "your session has ended; sign in again")
	}
	if err != nil {
		return User{}, err
	}
	if now-seen > time.Minute.Milliseconds() {
		s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE token_hash = ?`, now, hashToken(token))
	}
	return u, nil
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

// APITokenUser returns the person a CLI token belongs to.
func (s *Store) APITokenUser(ctx context.Context, token string) (User, error) {
	if !strings.HasPrefix(token, apiTokenPrefix) {
		return User{}, errorf(ErrUnauthorized, "not signed in")
	}
	var u User
	var revoked sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT o.id, o.handle, t.revoked_at
		FROM api_tokens t JOIN owners o ON o.id = t.user_id
		WHERE t.token_hash = ?`, hashToken(token)).Scan(&u.ID, &u.Handle, &revoked)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && revoked.Valid) {
		return User{}, errorf(ErrUnauthorized, "this token was signed out; run `jove login` again")
	}
	if err != nil {
		return User{}, err
	}
	s.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE token_hash = ?`, s.now().UnixMilli(), hashToken(token))
	return u, nil
}

func (s *Store) RevokeAPIToken(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE api_tokens SET revoked_at = ? WHERE token_hash = ? AND revoked_at IS NULL`, s.now().UnixMilli(), hashToken(token))
	return err
}

// DeviceLogin is a `jove login` waiting for approval.
type DeviceLogin struct {
	DeviceCode string
	UserCode   string
	ExpiresAt  time.Time
}

// StartDeviceLogin begins a `jove login` for client, e.g. "jove CLI on aisha-macbook".
func (s *Store) StartDeviceLogin(ctx context.Context, client string, ttl time.Duration) (DeviceLogin, error) {
	client = clip(strings.TrimSpace(client), 80)
	if client == "" {
		client = "jove CLI"
	}
	device, err := randomToken(devicePrefix)
	if err != nil {
		return DeviceLogin{}, err
	}
	now := s.now()
	for range 5 { // user codes are short; retry the rare collision
		code, err := userCode()
		if err != nil {
			return DeviceLogin{}, err
		}
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO device_logins (device_hash, user_code, client, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
			hashToken(device), code, client, now.UnixMilli(), now.Add(ttl).UnixMilli())
		if isUnique(err) {
			continue
		}
		if err != nil {
			return DeviceLogin{}, err
		}
		return DeviceLogin{DeviceCode: device, UserCode: code, ExpiresAt: msTime(now.Add(ttl).UnixMilli())}, nil
	}
	return DeviceLogin{}, errors.New("couldn't allocate a login code")
}

// DeviceLoginClient names the client behind a user code, so /activate can
// show what is asking for access.
func (s *Store) DeviceLoginClient(ctx context.Context, code string) (string, error) {
	var client string
	var expires int64
	var decided sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT client, expires_at, COALESCE(approved_at, denied_at) FROM device_logins WHERE user_code = ?`,
		normalizeCode(code)).Scan(&client, &expires, &decided)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (expires < s.now().UnixMilli() || decided.Valid)) {
		return "", errorf(ErrNotFound, "that code isn't valid or has expired; run `jove login` again")
	}
	return client, err
}

// DecideDeviceLogin approves or denies a `jove login` as the signed-in actor.
func (s *Store) DecideDeviceLogin(ctx context.Context, actor User, code string, approve bool) error {
	if _, err := s.DeviceLoginClient(ctx, code); err != nil {
		return err
	}
	col := "denied_at"
	if approve {
		col = "approved_at"
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE device_logins SET `+col+` = ?, user_id = ? WHERE user_code = ?`, s.now().UnixMilli(), actor.ID, normalizeCode(code))
	return err
}

// RedeemDeviceLogin is the CLI's poll. Once approved it issues a CLI token,
// exactly once.
func (s *Store) RedeemDeviceLogin(ctx context.Context, deviceCode string) (string, User, error) {
	var token string
	var u User
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var client string
		var expires int64
		var userID, approved, denied, redeemed sql.NullInt64
		err := tx.QueryRowContext(ctx, `
			SELECT client, expires_at, user_id, approved_at, denied_at, redeemed_at
			FROM device_logins WHERE device_hash = ?`, hashToken(deviceCode)).
			Scan(&client, &expires, &userID, &approved, &denied, &redeemed)
		switch {
		case errors.Is(err, sql.ErrNoRows), err == nil && redeemed.Valid:
			return errorf(ErrNotFound, "unknown or already used login")
		case err != nil:
			return err
		case denied.Valid:
			return errorf(ErrForbidden, "the login was denied")
		case !approved.Valid && expires < s.now().UnixMilli():
			return errorf(ErrNotFound, "the login expired; run `jove login` again")
		case !approved.Valid:
			return errorf(ErrPending, "waiting for approval")
		}
		if token, err = randomToken(apiTokenPrefix); err != nil {
			return err
		}
		now := s.now().UnixMilli()
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO api_tokens (user_id, name, token_hash, created_at) VALUES (?, ?, ?, ?)`,
			userID.Int64, client, hashToken(token), now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE device_logins SET redeemed_at = ? WHERE device_hash = ?`, now, hashToken(deviceCode)); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT id, handle FROM owners WHERE id = ?`, userID.Int64).Scan(&u.ID, &u.Handle)
	})
	return token, u, err
}

// User codes avoid letters that read alike (0/O, 1/I/L).
const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func userCode() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(b[:4]) + "-" + string(b[4:]), nil
}

func normalizeCode(code string) string {
	c := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), " ", ""))
	if len(c) == 8 && !strings.Contains(c, "-") {
		c = c[:4] + "-" + c[4:]
	}
	return c
}

func randomToken(prefix string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b), nil
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}
