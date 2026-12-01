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
	"net/http"
	"net/http/httptest"
	"strings"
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
	_, err := c.CreatePull(context.Background(), "t", "o/r", NewPullRequest{})
	var e *Error
	if !errors.As(err, &e) || e.Status != 422 || e.Explain() != "A pull request already exists for o:b.; plain" || !HasStatus(err, 404, 422) || HasStatus(err, 404) {
		t.Fatalf("err = %#v", err)
	}
}

func TestTreeEntryDeletesWithNullSHA(t *testing.T) {
	sha := "abc"
	b, _ := json.Marshal([]TreeEntry{{Path: "a", Mode: "100644", Type: "blob", SHA: &sha}, {Path: "b", Mode: "100644", Type: "blob"}})
	if string(b) != `[{"path":"a","mode":"100644","type":"blob","sha":"abc"},{"path":"b","mode":"100644","type":"blob","sha":null}]` {
		t.Fatalf("entries = %s", b)
	}
}
