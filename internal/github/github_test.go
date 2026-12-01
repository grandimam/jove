package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAppJWT(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	now := time.Unix(1_800_000_000, 0)

	tok, err := AppJWT(App{ID: 42, ClientID: "Iv1.abc", PEM: pemKey}, now)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWT: %q", tok)
	}
	var claims map[string]any
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	json.Unmarshal(raw, &claims)
	if claims["iss"] != "Iv1.abc" || claims["iat"].(float64) != float64(now.Unix()-60) || claims["exp"].(float64) != float64(now.Unix()+540) {
		t.Fatalf("claims = %v", claims)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("signature doesn't verify: %v", err)
	}
	if _, err := AppJWT(App{PEM: "not a key"}, now); err == nil {
		t.Fatal("bad key accepted")
	}
}

func TestErrorDetails(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		w.Write([]byte(`{"message":"Validation Failed","errors":[{"resource":"PullRequest","code":"custom","message":"A pull request already exists for o:b."},"plain"]}`))
	}))
	defer ts.Close()
	c := &Client{APIBase: ts.URL, HTTP: ts.Client()}
	_, err := c.CreatePull(context.Background(), "t", 7, NewPullRequest{})
	var e *Error
	if !errors.As(err, &e) || e.Status != 422 || e.Explain() != "A pull request already exists for o:b.; plain" || !HasStatus(err, 404, 422) || HasStatus(err, 404) {
		t.Fatalf("err = %#v", err)
	}
}

func TestTreeEntryJSON(t *testing.T) {
	text, empty := "hi \"there\"\n", ""
	b, _ := json.Marshal([]TreeEntry{
		{Path: "a", Mode: "100644", SHA: "abc"},
		{Path: "b", Mode: "100644"},
		{Path: "c", Mode: "100755", Content: &text},
		{Path: "d", Mode: "100644", Content: &empty},
		{Path: "e", Mode: "120000", Content: &text},
	})
	want := `[{"path":"a","mode":"100644","type":"blob","sha":"abc"},` +
		`{"path":"b","mode":"100644","type":"blob","sha":null},` + // deleted
		`{"path":"c","mode":"100755","type":"blob","content":"hi \"there\"\n"},` +
		`{"path":"d","mode":"100644","type":"blob","content":""},` +
		`{"path":"e","mode":"120000","type":"blob","content":"hi \"there\"\n"}]`
	if string(b) != want {
		t.Fatalf("entries = %s\nwant      %s", b, want)
	}
}

func TestRateLimitWaits(t *testing.T) {
	var mu sync.Mutex
	var answers []func(http.ResponseWriter) // what the next requests get, in order
	var bodies []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		next := answers[0]
		answers = answers[1:]
		mu.Unlock()
		next(w)
	}))
	defer ts.Close()
	refuse := func(status int, msg string, headers ...string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			for i := 0; i+1 < len(headers); i += 2 {
				w.Header().Set(headers[i], headers[i+1])
			}
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]string{"message": msg})
		}
	}
	created := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"sha":"abc"}`))
	}
	secondary := "You have exceeded a secondary rate limit. Please wait a few minutes before you try again."

	var waits []time.Duration
	c := &Client{APIBase: ts.URL, HTTP: ts.Client(), sleep: func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}}
	patient := func(total time.Duration) context.Context {
		return WaitOutRateLimits(context.Background(), RateLimitWaits{Max: 10 * time.Minute, Total: total})
	}
	run := func(name string, ctx context.Context, wantWaits []time.Duration, wantErr bool, replies ...func(http.ResponseWriter)) *Error {
		t.Helper()
		mu.Lock()
		answers, bodies = replies, nil
		mu.Unlock()
		waits = nil
		_, err := c.CreateBlob(ctx, "t", 7, []byte("hi"))
		var e *Error
		if errors.As(err, &e) != wantErr || !wantErr && err != nil {
			t.Errorf("%s: err = %v", name, err)
		}
		if len(waits) != len(wantWaits) {
			t.Errorf("%s: waited %v, want %v", name, waits, wantWaits)
		} else {
			for i := range waits {
				// Waits until a reset time depend on the clock; allow a second.
				if d := waits[i] - wantWaits[i]; d < -time.Second || d > time.Second {
					t.Errorf("%s: waited %v, want %v", name, waits, wantWaits)
				}
			}
		}
		mu.Lock()
		defer mu.Unlock()
		if len(answers) != 0 {
			t.Errorf("%s: %d answers left over", name, len(answers))
		}
		for _, b := range bodies {
			if b != bodies[0] || b == "" {
				t.Errorf("%s: a retry sent %q, then %q", name, bodies[0], b)
			}
		}
		return e
	}
	reset := strconv.FormatInt(time.Now().Add(90*time.Second).Unix(), 10)

	run("retry-after", patient(time.Hour), []time.Duration{7 * time.Second}, false,
		refuse(403, secondary, "Retry-After", "7"), created)
	run("429 then 429", patient(time.Hour), []time.Duration{time.Minute, 2 * time.Minute}, false,
		refuse(429, "slow down"), refuse(429, "slow down"), created)
	run("secondary, no headers", patient(time.Hour), []time.Duration{time.Minute}, false,
		refuse(403, secondary), created)
	run("primary", patient(time.Hour), []time.Duration{91 * time.Second}, false,
		refuse(403, "API rate limit exceeded for installation ID 200.", "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", reset), created)

	// A 403 that isn't a limit (every response carries the rate limit
	// headers) fails as it always did.
	if e := run("forbidden", patient(time.Hour), nil, true,
		refuse(403, "Resource not accessible by integration", "X-RateLimit-Remaining", "4999", "X-RateLimit-Reset", reset)); e == nil || e.RateLimited {
		t.Errorf("forbidden: %#v", e)
	}
	// Longer than jove waits at a time, or than it has left: no waiting, and
	// no asking again early.
	if e := run("too long", patient(time.Hour), nil, true, refuse(403, secondary, "Retry-After", "3600")); e == nil || !e.RateLimited || e.RetryAfter != time.Hour {
		t.Errorf("too long: %#v", e)
	}
	run("budget", patient(3*time.Minute), []time.Duration{2 * time.Minute}, true,
		refuse(429, "slow down", "Retry-After", "120"), refuse(429, "slow down", "Retry-After", "120"))
	// Without WaitOutRateLimits, nothing waits.
	if e := run("impatient", context.Background(), nil, true, refuse(429, "slow down", "Retry-After", "1")); e == nil || !e.RateLimited {
		t.Errorf("impatient: %#v", e)
	}

	// A real wait ends early when the context does.
	c.sleep = nil
	ctx, cancel := context.WithTimeout(patient(time.Hour), 50*time.Millisecond)
	defer cancel()
	mu.Lock()
	answers = []func(http.ResponseWriter){refuse(403, secondary, "Retry-After", "60")}
	mu.Unlock()
	start := time.Now()
	if _, err := c.CreateBlob(ctx, "t", 7, []byte("hi")); !HasStatus(err, 403) || time.Since(start) > 5*time.Second {
		t.Errorf("canceled wait: %v after %v", err, time.Since(start))
	}
}
