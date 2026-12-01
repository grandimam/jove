package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Proxy is an HTTP proxy that lets connections through only to allowed
// hosts. It handles CONNECT, which HTTPS, git and most package managers use,
// and plain HTTP requests with an absolute URL.
//
// A host name that resolves only to loopback, link-local (which includes
// cloud metadata endpoints), multicast or unspecified addresses is refused
// even when it's allowed, so an allowed name can't be pointed back at this
// machine. To reach a local address, allow its IP address explicitly.
type Proxy struct {
	ln       net.Listener
	rules    []hostRule
	onDenied func(string)
	srv      *http.Server
	resolve  func(ctx context.Context, host string) ([]netip.Addr, error)
	http     *http.Transport // for plain http:// requests

	mu      sync.Mutex
	tunnels map[net.Conn]struct{} // hijacked connections, closed by Close
	closed  bool
}

// StartProxy serves a proxy on ln that allows the hosts in allow (see
// Spec.AllowHosts for the patterns). onDenied, if not nil, is called with
// each "host:port" it refuses. Close stops it.
func StartProxy(ln net.Listener, allow []string, onDenied func(target string)) (*Proxy, error) {
	return startProxy(ln, allow, onDenied, lookupIP)
}

func startProxy(ln net.Listener, allow []string, onDenied func(string), resolve func(context.Context, string) ([]netip.Addr, error)) (*Proxy, error) {
	rules, err := parseHostRules(allow)
	if err != nil {
		return nil, err
	}
	p := &Proxy{
		ln:       ln,
		rules:    rules,
		onDenied: onDenied,
		resolve:  resolve,
		tunnels:  map[net.Conn]struct{}{},
	}
	p.http = &http.Transport{
		Proxy:                 nil, // never chain to the caller's own proxy settings
		DialContext:           func(ctx context.Context, _, addr string) (net.Conn, error) { return p.dial(ctx, addr) },
		ResponseHeaderTimeout: 5 * time.Minute,
	}
	p.srv = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 30 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	go p.srv.Serve(ln)
	return p, nil
}

func lookupIP(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// Addr is the address the proxy listens on.
func (p *Proxy) Addr() net.Addr { return p.ln.Addr() }

// Close stops the proxy and cuts every open connection through it.
func (p *Proxy) Close() error {
	p.mu.Lock()
	p.closed = true
	for c := range p.tunnels {
		c.Close()
	}
	p.mu.Unlock()
	p.http.CloseIdleConnections()
	return p.srv.Close()
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.tunnel(w, r)
		return
	}
	if r.URL.Host == "" || r.URL.Scheme != "http" {
		http.Error(w, "jove sandbox proxy: only CONNECT and absolute http:// requests are supported", http.StatusBadRequest)
		return
	}
	p.forward(w, r)
}

// tunnel handles CONNECT host:port by splicing the client to the target.
func (p *Proxy) tunnel(w http.ResponseWriter, r *http.Request) {
	upstream, err := p.dial(r.Context(), r.Host)
	if err != nil {
		p.refuse(w, r.Host, err)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		upstream.Close()
		http.Error(w, "jove sandbox proxy: can't take over the connection", http.StatusInternalServerError)
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		upstream.Close()
		return
	}
	if !p.track(client, upstream) {
		client.Close()
		upstream.Close()
		return
	}
	defer p.untrack(client, upstream)

	if _, err := client.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n")); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() {
		// The client may have sent its first bytes (a TLS hello) along with
		// the CONNECT line; they're waiting in buf.
		io.Copy(upstream, io.MultiReader(buf.Reader, client))
		closeWrite(upstream)
		done <- struct{}{}
	}()
	go func() {
		io.Copy(client, upstream)
		closeWrite(client)
		done <- struct{}{}
	}()
	<-done
	<-done
}

// forward handles a plain http:// request.
func (p *Proxy) forward(w http.ResponseWriter, r *http.Request) {
	target := r.URL.Host
	if r.URL.Port() == "" {
		target = net.JoinHostPort(r.URL.Hostname(), "80")
	}
	if _, _, err := p.check(r.Context(), target); err != nil {
		p.refuse(w, target, err)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.Close = false
	for _, h := range hopHeaders {
		out.Header.Del(h)
	}
	resp, err := p.http.RoundTrip(out)
	if err != nil {
		http.Error(w, "jove sandbox proxy: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for _, h := range hopHeaders {
		resp.Header.Del(h)
	}
	for k, vs := range resp.Header {
		w.Header()[k] = vs
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

// hopHeaders apply to one connection and must not be passed on.
var hopHeaders = []string{
	"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
	"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

func (p *Proxy) refuse(w http.ResponseWriter, target string, err error) {
	var denied *deniedError
	if !errors.As(err, &denied) {
		http.Error(w, "jove sandbox proxy: "+err.Error(), http.StatusBadGateway)
		return
	}
	if p.onDenied != nil {
		p.onDenied(target)
	}
	http.Error(w, "jove sandbox proxy: "+err.Error(), http.StatusForbidden)
}

// dial connects to an allowed target, using only the addresses check
// approved, so a second DNS answer can't swap in another address.
func (p *Proxy) dial(ctx context.Context, target string) (net.Conn, error) {
	addrs, port, err := p.check(ctx, target)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: 15 * time.Second}
	var firstErr error
	for _, a := range addrs {
		c, err := d.DialContext(ctx, "tcp", netip.AddrPortFrom(a, port).String())
		if err == nil {
			return c, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return nil, firstErr
}

// deniedError means the target isn't allowed, as opposed to unreachable.
type deniedError struct{ msg string }

func (e *deniedError) Error() string { return e.msg }

// check decides whether target ("host:port") is allowed and returns the
// addresses that may be dialed.
func (p *Proxy) check(ctx context.Context, target string) ([]netip.Addr, uint16, error) {
	host, port, err := splitTarget(target)
	if err != nil {
		return nil, 0, &deniedError{err.Error()}
	}
	if !matchAny(p.rules, host, port) {
		return nil, 0, &deniedError{fmt.Sprintf("%s is not on the sandbox's list of allowed hosts", net.JoinHostPort(host, strconv.Itoa(int(port))))}
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		// An IP address that was allowed explicitly is trusted as is.
		return []netip.Addr{ip.Unmap()}, port, nil
	}
	ips, err := p.resolve(ctx, host)
	if err != nil {
		return nil, 0, fmt.Errorf("can't resolve %s: %w", host, err)
	}
	var ok []netip.Addr
	for _, ip := range ips {
		ip = ip.Unmap()
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
			ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
			continue
		}
		ok = append(ok, ip)
	}
	if len(ok) == 0 {
		return nil, 0, &deniedError{fmt.Sprintf("%s resolves only to local addresses, which the sandbox doesn't reach by name", host)}
	}
	return ok, port, nil
}

func (p *Proxy) track(conns ...net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	for _, c := range conns {
		p.tunnels[c] = struct{}{}
	}
	return true
}

func (p *Proxy) untrack(conns ...net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range conns {
		delete(p.tunnels, c)
		c.Close()
	}
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		cw.CloseWrite()
		return
	}
	c.Close()
}

// hostRule is one parsed Spec.AllowHosts entry.
type hostRule struct {
	host     string // lowercase; without "*." for wildcards
	wildcard bool   // matches subdomains of host, not host itself
	port     uint16 // 0 means 80 and 443
	anyPort  bool
}

func parseHostRules(patterns []string) ([]hostRule, error) {
	rules := make([]hostRule, 0, len(patterns))
	for _, pat := range patterns {
		r, err := parseHostRule(pat)
		if err != nil {
			return nil, err
		}
		rules = append(rules, r)
	}
	return rules, nil
}

func parseHostRule(pat string) (hostRule, error) {
	bad := func(why string) (hostRule, error) {
		return hostRule{}, fmt.Errorf("allowed host %q: %s", pat, why)
	}
	s := strings.TrimSpace(strings.ToLower(pat))
	if s == "" {
		return bad("is empty")
	}
	if strings.Contains(s, "/") {
		return bad("give a host name, not a URL")
	}
	var r hostRule
	host, port := s, ""
	if h, p, err := net.SplitHostPort(s); err == nil {
		host, port = h, p
	} else if strings.Count(s, ":") > 1 {
		host = strings.Trim(s, "[]") // a bare IPv6 address
	}
	switch port {
	case "":
	case "*":
		r.anyPort = true
	default:
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return bad("the port must be a number or *")
		}
		r.port = uint16(n)
	}
	if strings.HasPrefix(host, "*.") {
		r.wildcard = true
		host = host[2:]
	}
	host = strings.TrimSuffix(host, ".")
	if host == "" || strings.Contains(host, "*") {
		return bad("only a leading \"*.\" wildcard is supported")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if r.wildcard {
			return bad("an IP address can't have a wildcard")
		}
		host = ip.Unmap().String()
	}
	r.host = host
	return r, nil
}

func (r hostRule) matches(host string, port uint16) bool {
	switch {
	case r.anyPort:
	case r.port != 0:
		if port != r.port {
			return false
		}
	default:
		if port != 80 && port != 443 {
			return false
		}
	}
	if r.wildcard {
		return strings.HasSuffix(host, "."+r.host)
	}
	return host == r.host
}

func matchAny(rules []hostRule, host string, port uint16) bool {
	for _, r := range rules {
		if r.matches(host, port) {
			return true
		}
	}
	return false
}

// splitTarget parses "host:port" into a normalized host and a port.
func splitTarget(target string) (string, uint16, error) {
	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return "", 0, fmt.Errorf("%q is not a host and port", target)
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil || port == 0 {
		return "", 0, fmt.Errorf("%q has an invalid port", target)
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.Unmap().String()
	}
	if host == "" {
		return "", 0, fmt.Errorf("%q has no host", target)
	}
	return host, uint16(port), nil
}
