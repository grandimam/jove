package sandbox

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHostRules(t *testing.T) {
	tests := []struct {
		pattern string
		target  string
		want    bool
	}{
		{"api.anthropic.com", "api.anthropic.com:443", true},
		{"api.anthropic.com", "API.Anthropic.com.:443", true},
		{"api.anthropic.com", "api.anthropic.com:80", true},
		{"api.anthropic.com", "api.anthropic.com:22", false},
		{"api.anthropic.com", "evil-api.anthropic.com:443", false},
		{"api.anthropic.com", "api.anthropic.com.evil.com:443", false},
		{"*.npmjs.org", "registry.npmjs.org:443", true},
		{"*.npmjs.org", "a.b.npmjs.org:443", true},
		{"*.npmjs.org", "npmjs.org:443", false},
		{"*.npmjs.org", "evilnpmjs.org:443", false},
		{"registry.example.com:8443", "registry.example.com:8443", true},
		{"registry.example.com:8443", "registry.example.com:443", false},
		{"example.com:*", "example.com:2222", true},
		{"127.0.0.1:8080", "127.0.0.1:8080", true},
		{"127.0.0.1:8080", "127.0.0.1:8081", false},
		{"[::1]:8080", "[::1]:8080", true},
		{"::1", "[::1]:443", true},
	}
	for _, tt := range tests {
		rules, err := parseHostRules([]string{tt.pattern})
		if err != nil {
			t.Errorf("parse %q: %v", tt.pattern, err)
			continue
		}
		host, port, err := splitTarget(tt.target)
		if err != nil {
			t.Errorf("split %q: %v", tt.target, err)
			continue
		}
		if got := matchAny(rules, host, port); got != tt.want {
			t.Errorf("%q allows %q = %v, want %v", tt.pattern, tt.target, got, tt.want)
		}
	}
}

func TestHostRulesRejectBadPatterns(t *testing.T) {
	for _, pat := range []string{"", "*", "*.", "https://api.anthropic.com", "api.*.com", "a.com:0", "a.com:http", "*.10.0.0.1"} {
		if _, err := parseHostRule(pat); err == nil {
			t.Errorf("pattern %q was accepted", pat)
		}
	}
}

// startTestProxy runs a proxy on loopback whose resolver answers from names.
func startTestProxy(t *testing.T, allow []string, names map[string][]string) (*Proxy, *[]string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	denied := &[]string{}
	resolve := func(_ context.Context, host string) ([]netip.Addr, error) {
		var out []netip.Addr
		for _, a := range names[host] {
			out = append(out, netip.MustParseAddr(a))
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("no such host %s", host)
		}
		return out, nil
	}
	p, err := startProxy(ln, allow, func(target string) {
		mu.Lock()
		*denied = append(*denied, target)
		mu.Unlock()
	}, resolve)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, denied
}

// connect sends CONNECT target through the proxy and returns the status
// code and, on success, the body of GET / through the tunnel.
func connect(t *testing.T, proxy net.Addr, target string) (int, string) {
	t.Helper()
	c, err := net.DialTimeout("tcp", proxy.String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, ""
	}
	fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", target)
	resp, err = http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	return http.StatusOK, string(body)
}

func newBackend(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func TestProxyTunnelsOnlyToAllowedHosts(t *testing.T) {
	ok := newBackend(t, "allowed")
	other := newBackend(t, "other")
	p, denied := startTestProxy(t, []string{ok}, nil)

	if code, body := connect(t, p.Addr(), ok); code != http.StatusOK || body != "allowed" {
		t.Errorf("CONNECT to an allowed host: status %d, body %q", code, body)
	}
	if code, _ := connect(t, p.Addr(), other); code != http.StatusForbidden {
		t.Errorf("CONNECT to another port: status %d, want 403", code)
	}
	// Refused without looking the name up: the resolver knows nothing.
	if code, _ := connect(t, p.Addr(), "attacker.example:443"); code != http.StatusForbidden {
		t.Errorf("CONNECT to a host that isn't allowed: status %d, want 403", code)
	}
	if want := []string{other, "attacker.example:443"}; strings.Join(*denied, ",") != strings.Join(want, ",") {
		t.Errorf("OnDenied got %q, want %q", *denied, want)
	}
}

func TestProxyForwardsPlainHTTPOnlyToAllowedHosts(t *testing.T) {
	ok := newBackend(t, "allowed")
	other := newBackend(t, "other")
	p, _ := startTestProxy(t, []string{ok}, nil)
	proxyURL, _ := url.Parse("http://" + p.Addr().String())
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}, Timeout: 10 * time.Second}

	resp, err := client.Get("http://" + ok + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "allowed" {
		t.Errorf("GET through the proxy: status %d, body %q", resp.StatusCode, body)
	}

	resp, err = client.Get("http://" + other + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("GET to a host that isn't allowed: status %d, want 403", resp.StatusCode)
	}
}

func TestProxyRefusesAllowedNamesThatResolveToThisMachine(t *testing.T) {
	backend := newBackend(t, "local service")
	_, port, _ := net.SplitHostPort(backend)
	p, denied := startTestProxy(t, []string{"rebind.example:*", "metadata.example:*"}, map[string][]string{
		"rebind.example":   {"127.0.0.1"},
		"metadata.example": {"169.254.169.254"},
	})
	for _, host := range []string{"rebind.example", "metadata.example"} {
		if code, body := connect(t, p.Addr(), net.JoinHostPort(host, port)); code != http.StatusForbidden {
			t.Errorf("CONNECT %s: status %d (body %q), want 403", host, code, body)
		}
	}
	if len(*denied) != 2 {
		t.Errorf("OnDenied got %q, want both hosts", *denied)
	}
}

func TestProxyCloseCutsOpenTunnels(t *testing.T) {
	// A backend that never answers keeps the tunnel open.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	p, _ := startTestProxy(t, []string{ln.Addr().String()}, nil)
	c, err := net.Dial("tcp", p.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: x\r\n\r\n", ln.Addr())
	r := bufio.NewReader(c)
	if resp, err := http.ReadResponse(r, nil); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT: %v %v", resp, err)
	}
	p.Close()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := r.ReadByte(); err == nil {
		t.Error("the tunnel stayed open after Close")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Error("the tunnel stayed open after Close")
	}
}
