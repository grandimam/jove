package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/github"
	"jove.run/jove/internal/store"
)

const (
	sessionCookie = "jove_session"
	stateCookie   = "jove_oauth_state"
	returnCookie  = "jove_return"
	setupCookie   = "jove_setup"

	sessionTTL    = 30 * 24 * time.Hour
	deviceTTL     = 10 * time.Minute
	setupTTL      = time.Hour
	settingApp    = "github_app"
	settingSetup  = "setup_code"        // hash of the setup code, checked on entry
	settingSealed = "setup_code_sealed" // the code itself, encrypted, so restarts keep it
	maxAppNameLen = 34 // GitHub's limit
)

type ctxKey int

const authKey ctxKey = 0

// authInfo is who is making a request, and how they proved it.
type authInfo struct {
	user     store.User
	viaToken string // the CLI token used, if any
	cookie   bool   // authenticated by session cookie
}

func authFrom(r *http.Request) authInfo {
	info, _ := r.Context().Value(authKey).(authInfo)
	return info
}

// actor is the signed-in person; zero if nobody is.
func (s *Server) actor(r *http.Request) store.User { return authFrom(r).user }

// authenticate works out who is calling (a CLI token, a session cookie, or
// the dev user in dev mode), stops cross-site requests that ride on a
// cookie, and turns away anonymous calls to the API.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var info authInfo
		bearer, hasBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		switch {
		case hasBearer && strings.HasPrefix(bearer, "jt_"):
			u, err := s.store.APITokenUser(r.Context(), bearer)
			if err != nil {
				s.replyError(w, http.StatusUnauthorized, api.CodeSignInRequired, err.Error())
				return
			}
			info = authInfo{user: u, viaToken: bearer}
		case hasBearer:
			// Runner tokens; the runner endpoints check those themselves.
		default:
			if c, err := r.Cookie(sessionCookie); err == nil {
				if u, err := s.store.SessionUser(r.Context(), c.Value); err == nil {
					info = authInfo{user: u, cookie: true}
				}
			}
		}
		if info.user.ID == 0 && s.cfg.DevUser.ID != 0 && !hasBearer {
			info.user = s.cfg.DevUser
		}
		if info.cookie && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get(api.ClientHeader) == "" {
			s.replyError(w, http.StatusForbidden, api.CodeForbidden, "missing "+api.ClientHeader+" header")
			return
		}
		if info.user.ID == 0 && needsUser(r) {
			s.replyError(w, http.StatusUnauthorized, api.CodeSignInRequired, "sign in to jove first")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authKey, info)))
	})
}

// needsUser reports whether a path is part of the API that requires a
// signed-in person. Reads are open: the store shows signed-out visitors only
// public groups, read-only. Runners authenticate with their own tokens, and
// setup and the start of `jove login` are open.
func needsUser(r *http.Request) bool {
	p := r.URL.Path
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return p == "/v1/me" || p == "/v1/runners" || p == "/v1/github/installations" || strings.HasPrefix(p, "/v1/auth/device/")
	}
	switch {
	case !strings.HasPrefix(p, "/v1/"),
		p == "/v1/health",
		p == "/v1/auth/status",
		p == "/v1/auth/device" && r.Method == http.MethodPost,
		p == "/v1/auth/device/token",
		strings.HasPrefix(p, "/v1/setup/"),
		strings.HasPrefix(p, "/v1/runner/"):
		return false
	}
	return true
}

// Init loads the GitHub App if one is connected. If not, it creates a
// one-time setup code and returns it, so the operator can be told how to
// finish setting up. Call it once before serving.
func (s *Server) Init(ctx context.Context) (setupCode string, err error) {
	code, err := s.initGitHub(ctx)
	if err != nil {
		return "", err
	}
	return code, s.writeSetupCode(code)
}

// writeSetupCode keeps Config.SetupCodeFile in step with the setup code:
// the code while there is one, and no file once GitHub is connected. The
// file is readable only by the person running the server, like its log.
func (s *Server) writeSetupCode(code string) error {
	path := s.cfg.SetupCodeFile
	if path == "" {
		return nil
	}
	if code == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("removing the setup code file: %w", err)
		}
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(code+"\n"), 0o600); err != nil {
		return fmt.Errorf("writing the setup code file: %w", err)
	}
	return os.Rename(tmp, path)
}

func (s *Server) initGitHub(ctx context.Context) (setupCode string, err error) {
	if s.cfg.Secrets == nil {
		return "", nil // no secrets, no GitHub: dev mode or tests
	}
	sealed, ok, err := s.store.Setting(ctx, settingApp)
	if err != nil {
		return "", err
	}
	if ok {
		plain, err := s.cfg.Secrets.Open(sealed)
		if err != nil {
			return "", fmt.Errorf("decrypting the GitHub App (is the secret key file the one it was saved with?): %w", err)
		}
		var app github.App
		if err := json.Unmarshal(plain, &app); err != nil {
			return "", err
		}
		s.setApp(&app)
		return "", nil
	}
	// Keep the same code across restarts until it's used, so it doesn't
	// change under whoever is setting up.
	if sealed, ok, err := s.store.Setting(ctx, settingSealed); err != nil {
		return "", err
	} else if ok {
		if plain, err := s.cfg.Secrets.Open(sealed); err == nil {
			return string(plain), nil
		}
	}
	code := randomCode()
	sealedCode, err := s.cfg.Secrets.Seal([]byte(code))
	if err != nil {
		return "", err
	}
	if err := s.store.PutSetting(ctx, settingSetup, hashCode(code)); err != nil {
		return "", err
	}
	if err := s.store.PutSetting(ctx, settingSealed, sealedCode); err != nil {
		return "", err
	}
	return code, nil
}

func (s *Server) githubApp() *github.App {
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	return s.app
}

func (s *Server) setApp(app *github.App) {
	s.appMu.Lock()
	defer s.appMu.Unlock()
	s.app = app
}

func (s *Server) authStatus(w http.ResponseWriter, r *http.Request) {
	st := api.AuthStatus{SignedIn: s.actor(r).ID != 0, Dev: s.cfg.DevUser.ID != 0}
	if app := s.githubApp(); app != nil {
		st.Configured = true
		st.AppSlug = app.Slug
		st.AppURL = app.HTMLURL
		st.InstallURL = app.HTMLURL + "/installations/new"
	}
	s.reply(w, http.StatusOK, st)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	profile, err := s.store.Profile(r.Context(), s.actor(r))
	s.respond(w, r, http.StatusOK, profile, err)
}

// githubLogin starts sign-in: remember where to come back to, then send the
// person to GitHub.
func (s *Server) githubLogin(w http.ResponseWriter, r *http.Request) {
	app := s.githubApp()
	if app == nil {
		// Nobody can sign in until GitHub is connected; take whoever tried to
		// the one-time setup.
		http.Redirect(w, r, "/setup", http.StatusFound)
		return
	}
	state := randomString()
	s.setCookie(w, stateCookie, state, 10*time.Minute)
	s.setCookie(w, returnCookie, safeReturn(r.URL.Query().Get("return_to")), 10*time.Minute)
	http.Redirect(w, r, s.gh.AuthorizeURL(*app, s.callbackURL(), state), http.StatusFound)
}

func (s *Server) callbackURL() string { return s.cfg.PublicURL + "/auth/github/callback" }

// githubCallback finishes sign-in: check the state, trade the code for a
// token, find or create the person, and start their session.
func (s *Server) githubCallback(w http.ResponseWriter, r *http.Request) {
	app := s.githubApp()
	if app == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	q := r.URL.Query()
	if q.Get("error") != "" {
		s.authPage(w, http.StatusOK, "Sign-in was cancelled", "GitHub didn't sign you in. You can try again whenever you're ready.")
		return
	}
	c, err := r.Cookie(stateCookie)
	if err != nil || q.Get("state") == "" || subtle.ConstantTimeCompare([]byte(c.Value), []byte(q.Get("state"))) != 1 {
		s.authPage(w, http.StatusBadRequest, "That sign-in link expired", "Start again from jove.")
		return
	}
	s.setCookie(w, stateCookie, "", -1)

	tok, err := s.gh.ExchangeCode(r.Context(), *app, q.Get("code"), s.callbackURL())
	if err != nil {
		s.log.Warn("github code exchange failed", "err", err)
		s.authPage(w, http.StatusBadGateway, "GitHub didn't accept the sign-in", "Try again in a moment.")
		return
	}
	ghUser, err := s.gh.User(r.Context(), tok.AccessToken)
	if err != nil {
		s.log.Warn("reading the github user failed", "err", err)
		s.authPage(w, http.StatusBadGateway, "Couldn't read your GitHub profile", "Try again in a moment.")
		return
	}
	sealed, err := s.sealTokens(tok)
	if err != nil {
		s.fail500(w, r, err)
		return
	}
	user, created, err := s.store.GitHubSignIn(r.Context(), store.GitHubIdentity{
		ID: ghUser.ID, Login: ghUser.Login, Name: ghUser.Name, AvatarURL: ghUser.AvatarURL, Email: ghUser.Email,
	}, sealed)
	if err != nil {
		s.fail500(w, r, err)
		return
	}
	session, err := s.store.CreateSession(r.Context(), user.ID, sessionTTL)
	if err != nil {
		s.fail500(w, r, err)
		return
	}
	s.setCookie(w, sessionCookie, session, sessionTTL)
	back := "/"
	if c, err := r.Cookie(returnCookie); err == nil {
		back = safeReturn(c.Value)
	}
	s.setCookie(w, returnCookie, "", -1)
	s.log.Info("signed in", "user", user.Handle, "github", ghUser.Login, "new", created)
	http.Redirect(w, r, back, http.StatusFound)
}

func (s *Server) sealTokens(t github.Token) (store.SealedTokens, error) {
	access, err := s.cfg.Secrets.Seal([]byte(t.AccessToken))
	if err != nil {
		return store.SealedTokens{}, err
	}
	var refresh []byte
	if t.RefreshToken != "" {
		if refresh, err = s.cfg.Secrets.Seal([]byte(t.RefreshToken)); err != nil {
			return store.SealedTokens{}, err
		}
	}
	return store.SealedTokens{Access: access, AccessExpiresAt: t.ExpiresAt, Refresh: refresh, RefreshExpiresAt: t.RefreshExpiresAt}, nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.store.DeleteSession(r.Context(), c.Value); err != nil {
			s.fail500(w, r, err)
			return
		}
	}
	s.setCookie(w, sessionCookie, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

// setupVerify checks the one-time setup code and opens a setup session.
func (s *Server) setupVerify(w http.ResponseWriter, r *http.Request) {
	if s.githubApp() != nil || s.cfg.Secrets == nil {
		s.replyError(w, http.StatusConflict, api.CodeConflict, "jove is already set up")
		return
	}
	var req api.SetupVerifyRequest
	if !s.decode(w, r, &req) {
		return
	}
	want, ok, err := s.store.Setting(r.Context(), settingSetup)
	if err != nil {
		s.fail500(w, r, err)
		return
	}
	if !ok || subtle.ConstantTimeCompare(hashCode(req.Code), want) != 1 {
		s.replyError(w, http.StatusForbidden, api.CodeForbidden, "that setup code isn't right; it's in the server's log")
		return
	}
	token := randomString()
	s.setupMu.Lock()
	s.setupSessions[token] = time.Now().Add(setupTTL)
	s.setupMu.Unlock()
	s.setCookie(w, setupCookie, token, setupTTL)
	w.WriteHeader(http.StatusNoContent)
}

var orgRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)

// setupManifest returns the form the browser posts to GitHub to create the
// App.
func (s *Server) setupManifest(w http.ResponseWriter, r *http.Request) {
	if !s.inSetup(r) {
		s.replyError(w, http.StatusForbidden, api.CodeForbidden, "enter the setup code first")
		return
	}
	var req api.SetupManifestRequest
	if !s.decode(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > maxAppNameLen {
		s.replyError(w, http.StatusBadRequest, api.CodeInvalid, fmt.Sprintf("the app name must be 1-%d characters", maxAppNameLen))
		return
	}
	org := strings.TrimSpace(req.Org)
	if org != "" && !orgRE.MatchString(org) {
		s.replyError(w, http.StatusBadRequest, api.CodeInvalid, fmt.Sprintf("%q isn't a GitHub organization name", org))
		return
	}
	state := randomString()
	s.setupMu.Lock()
	s.setupStates[state] = time.Now().Add(setupTTL)
	s.setupMu.Unlock()
	manifest, err := json.Marshal(github.JoveManifest(name, s.cfg.PublicURL))
	if err != nil {
		s.fail500(w, r, err)
		return
	}
	s.reply(w, http.StatusOK, api.SetupManifest{Action: s.gh.ManifestFormURL(org, state), Manifest: string(manifest)})
}

func (s *Server) inSetup(r *http.Request) bool {
	c, err := r.Cookie(setupCookie)
	if err != nil {
		return false
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	exp, ok := s.setupSessions[c.Value]
	return ok && time.Now().Before(exp)
}

// setupCreated is where GitHub sends the browser once the App exists:
// collect its credentials and finish setup.
func (s *Server) setupCreated(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	s.setupMu.Lock()
	exp, ok := s.setupStates[state]
	delete(s.setupStates, state)
	s.setupMu.Unlock()
	if !ok || time.Now().After(exp) || !s.inSetup(r) {
		s.authPage(w, http.StatusBadRequest, "That setup link expired", "Open jove and start setup again.")
		return
	}
	app, err := s.gh.ConvertManifest(r.Context(), r.URL.Query().Get("code"))
	if err != nil {
		s.log.Error("github manifest conversion failed", "err", err)
		s.authPage(w, http.StatusBadGateway, "GitHub didn't hand over the app", "Open jove and start setup again.")
		return
	}
	plain, err := json.Marshal(app)
	if err != nil {
		s.fail500(w, r, err)
		return
	}
	sealed, err := s.cfg.Secrets.Seal(plain)
	if err != nil {
		s.fail500(w, r, err)
		return
	}
	if err := s.store.PutSetting(r.Context(), settingApp, sealed); err != nil {
		s.fail500(w, r, err)
		return
	}
	for _, key := range []string{settingSetup, settingSealed} {
		if err := s.store.DeleteSetting(r.Context(), key); err != nil {
			s.fail500(w, r, err)
			return
		}
	}
	s.setApp(&app)
	if err := s.writeSetupCode(""); err != nil {
		s.log.Warn("setup is done, but the setup code file is still there", "err", err)
	}
	s.setupMu.Lock()
	clear(s.setupSessions)
	clear(s.setupStates)
	s.setupMu.Unlock()
	s.setCookie(w, setupCookie, "", -1)
	s.log.Info("connected to GitHub", "app", app.Slug, "owner", app.Owner)
	http.Redirect(w, r, "/?setup=done", http.StatusFound)
}

func (s *Server) deviceStart(w http.ResponseWriter, r *http.Request) {
	var req api.DeviceStartRequest
	if !s.decode(w, r, &req) {
		return
	}
	dl, err := s.store.StartDeviceLogin(r.Context(), req.Client, deviceTTL)
	if err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	verify := s.cfg.PublicURL + "/activate"
	s.reply(w, http.StatusOK, api.DeviceStart{
		DeviceCode:              dl.DeviceCode,
		UserCode:                dl.UserCode,
		VerificationURI:         verify,
		VerificationURIComplete: verify + "?code=" + dl.UserCode,
		ExpiresIn:               int(deviceTTL.Seconds()),
		Interval:                2,
	})
}

func (s *Server) deviceToken(w http.ResponseWriter, r *http.Request) {
	var req api.DeviceTokenRequest
	if !s.decode(w, r, &req) {
		return
	}
	token, user, err := s.store.RedeemDeviceLogin(r.Context(), req.DeviceCode)
	s.respond(w, r, http.StatusOK, api.DeviceToken{Token: token, Handle: user.Handle}, err)
}

func (s *Server) deviceInfo(w http.ResponseWriter, r *http.Request) {
	client, err := s.store.DeviceLoginClient(r.Context(), r.PathValue("code"))
	s.respond(w, r, http.StatusOK, api.DeviceInfo{Client: client}, err)
}

func (s *Server) deviceDecide(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := s.store.DecideDeviceLogin(r.Context(), s.actor(r), r.PathValue("code"), approve)
		if err != nil {
			s.respond(w, r, 0, nil, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// revokeToken signs out the CLI token making the request.
func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	if info.viaToken == "" {
		s.replyError(w, http.StatusBadRequest, api.CodeBadRequest, "this call signs out a CLI token; use one")
		return
	}
	if err := s.store.RevokeAPIToken(r.Context(), info.viaToken); err != nil {
		s.fail500(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setCookie(w http.ResponseWriter, name, value string, maxAge time.Duration) {
	c := &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   strings.HasPrefix(s.cfg.PublicURL, "https://"),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(maxAge.Seconds()),
	}
	if maxAge < 0 {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// authPage is a plain page for the redirects in the sign-in and setup flows,
// which land outside the web app.
func (s *Server) authPage(w http.ResponseWriter, status int, title, body string) {
	href, label := "/", "Back to jove"
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s · jove</title>
<body style="font:15px/1.5 system-ui,sans-serif;max-width:32rem;margin:6rem auto;padding:0 1.25rem;color:#1b1b1f">
<h1 style="font-size:20px;margin:0 0 .5rem">%s</h1><p style="color:#6b6f76;margin:0 0 1.5rem">%s</p>
<a href="%s" style="color:#5e6ad2">%s</a></body>`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(body), html.EscapeString(href), html.EscapeString(label))
}

func (s *Server) fail500(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	s.replyError(w, http.StatusInternalServerError, api.CodeInternal, "internal error")
}

// safeReturn keeps post-sign-in redirects on this site.
func safeReturn(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") {
		return "/"
	}
	return p
}

func randomString() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// randomCode is a setup code people can type: XXXX-XXXX-XXXX.
func randomCode() string {
	const alphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b[0:4]) + "-" + string(b[4:8]) + "-" + string(b[8:12])
}

func hashCode(code string) []byte {
	norm := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), " ", ""))
	h := sha256.Sum256([]byte(norm))
	return h[:]
}
