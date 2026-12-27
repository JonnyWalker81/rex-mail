// Package remote loads what a mail refers to on the web. The sender chooses
// those addresses, so every connection is made to a public one or not at all,
// and what can be loaded is bounded.
package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Limits on what one load can make the program do.
const (
	maxImages     = 50
	maxImageBytes = 5 << 20
	maxTotalBytes = 25 << 20
	maxRequests   = 100 // of one Proxy
	maxRedirects  = 5
	concurrent    = 6
	dialTimeout   = 5 * time.Second
	fetchTimeout  = 20 * time.Second
)

var errRefused = errors.New("not a public address")

// Loader connects only to the addresses that Allowed accepts, or with none,
// those that Public does.
type Loader struct {
	Allowed func(netip.Addr) bool
}

// The parts of the address space that are global unicast by their form and are
// not the public internet.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT, and Tailscale
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), // protocol assignments, with Teredo
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), // 6to4, which carries an IPv4 address
}

var globalIPv6 = netip.MustParsePrefix("2000::/3")

// Public reports whether addr is on the public internet: not this machine, not
// a network that it is on, and not a private or otherwise special one.
func Public(addr netip.Addr) bool {
	local, err := net.InterfaceAddrs()
	return err == nil && publicFrom(addr, local)
}

// publicFrom is Public on a machine that has the interface addresses local.
func publicFrom(addr netip.Addr, local []net.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.Is6() && !globalIPv6.Contains(addr) {
		return false
	}
	if slices.ContainsFunc(reserved, func(p netip.Prefix) bool { return p.Contains(addr) }) {
		return false
	}
	// A network of this machine can have public addresses.
	return !slices.ContainsFunc(local, func(a net.Addr) bool {
		network, ok := a.(*net.IPNet)
		return ok && network.Contains(addr.AsSlice())
	})
}

// dialer checks each address that a name resolved to as it is connected to, so
// that the name cannot give another answer in between.
func (l Loader) dialer() *net.Dialer {
	allowed := l.Allowed
	if allowed == nil {
		allowed = Public
	}
	return &net.Dialer{Timeout: dialTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		to, err := netip.ParseAddrPort(address)
		if err != nil || !allowed(to.Addr()) {
			return fmt.Errorf("%w: %s", errRefused, address)
		}
		return nil
	}}
}

// transport takes no proxy from the environment, which would connect for us.
func (l Loader) transport() *http.Transport {
	return &http.Transport{DialContext: l.dialer().DialContext, TLSHandshakeTimeout: dialTimeout, DisableKeepAlives: true}
}

// Fetch gets the http and https addresses among urls. Those that it could not
// get are left out of the result.
func (l Loader) Fetch(ctx context.Context, urls []string) map[string][]byte {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	client := &http.Client{Transport: l.transport(), CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return errors.New("too many redirects")
		}
		return nil
	}}
	var (
		mu      sync.Mutex
		got     = map[string][]byte{}
		total   int
		running sync.WaitGroup
		slots   = make(chan struct{}, concurrent)
	)
	for _, url := range urls[:min(len(urls), maxImages)] {
		slots <- struct{}{}
		running.Go(func() {
			defer func() { <-slots }()
			data, err := get(ctx, client, url)
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if total+len(data) > maxTotalBytes {
				cancel() // no more is to be loaded
				return
			}
			total += len(data)
			got[url] = data
		})
	}
	running.Wait()
	return got
}

// get reads one address. The transport refuses every scheme but http and https.
func get(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "rex-mail")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err == nil && len(data) > maxImageBytes {
		err = errors.New("too large")
	}
	return data, err
}

// Proxy serves an HTTP proxy on the loopback interface, at the address it
// returns, for a browser to load a page's content through. It stops when stop
// is called.
func (l Loader) Proxy() (address string, stop func(), err error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout+10*time.Second)
	p := &proxy{ctx: ctx, dialer: l.dialer(), transport: l.transport()}
	p.left.Store(maxTotalBytes)
	server := &http.Server{Handler: p, ReadHeaderTimeout: dialTimeout}
	go server.Serve(listener)
	return listener.Addr().String(), func() {
		cancel()
		server.Close()
	}, nil
}

type proxy struct {
	ctx       context.Context // ends the tunnels, which the server does not
	dialer    *net.Dialer
	transport *http.Transport
	requests  atomic.Int32
	left      atomic.Int64 // bytes that may still be loaded
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case p.requests.Add(1) > maxRequests:
		http.Error(w, "too many requests", http.StatusForbidden)
	case r.Method == http.MethodConnect:
		p.tunnel(w, r.Host)
	case r.Method == http.MethodGet && r.URL.Scheme == "http":
		p.forward(w, r)
	default:
		http.Error(w, "refused", http.StatusForbidden)
	}
}

// forward answers a plain HTTP request. A redirect goes back to the browser,
// which asks the proxy again.
func (p *proxy) forward(w http.ResponseWriter, r *http.Request) {
	out := r.Clone(p.ctx)
	out.RequestURI = ""
	resp, err := p.transport.RoundTrip(out)
	if err != nil {
		http.Error(w, "refused", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for name, values := range resp.Header {
		w.Header()[name] = values
	}
	w.WriteHeader(resp.StatusCode)
	p.copy(w, resp.Body)
}

// tunnel joins the browser to a server, for https.
func (p *proxy) tunnel(w http.ResponseWriter, host string) {
	server, err := p.dialer.DialContext(p.ctx, "tcp", host)
	if err != nil {
		http.Error(w, "refused", http.StatusBadGateway)
		return
	}
	defer server.Close()
	browser, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer browser.Close()
	defer context.AfterFunc(p.ctx, func() {
		server.Close()
		browser.Close()
	})()
	if _, err := io.WriteString(browser, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	go func() {
		io.Copy(server, buffered)
		server.Close()
	}()
	p.copy(browser, server)
}

// copy passes on what a server sends until the proxy has loaded all it may.
func (p *proxy) copy(to io.Writer, from io.Reader) {
	chunk := make([]byte, 32<<10)
	for {
		n, err := from.Read(chunk)
		if n > 0 && p.left.Add(-int64(n)) >= 0 {
			if _, werr := to.Write(chunk[:n]); werr != nil {
				return
			}
		}
		if err != nil || p.left.Load() < 0 {
			return
		}
	}
}
