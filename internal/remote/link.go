package remote

import (
	"encoding/json"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

// rex open forwards the port of an address on the machine that it runs on, so
// that a browser elsewhere can reach it. A mail must not be able to ask for
// that, and there are too many ways to write such an address to list them. A
// link is therefore opened only if every address in it is plainly public.

const (
	// MaxLinkBytes is the size of the longest link that is looked through. A
	// longer one is not opened.
	MaxLinkBytes = 32 << 10
	// How far addresses inside addresses, and escapes inside escapes, are
	// followed. A link that goes further is not opened.
	maxInside  = 6
	maxEscapes = 8
)

// Openable reports whether link may be handed to what opens it: a mail address,
// or a web address whose host is public by the way it is written, and likewise
// every address that the link carries in its path, query or fragment.
//
// It looks only at how hosts are written. A public name can still resolve to
// any address.
func Openable(link string) bool {
	if len(link) > MaxLinkBytes {
		return false
	}
	u, err := url.Parse(asBrowsersRead(link))
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "http", "https":
		if !publicHost(u.Hostname()) {
			return false
		}
	case "mailto":
	default:
		return false
	}
	path, ok := unescaped(u.EscapedPath())
	return ok && writtenArePublic(asBrowsersRead(path)) && carriedArePublic(u.RawQuery, u.EscapedFragment(), 0)
}

// asBrowsersRead undoes the liberties that browsers allow in an address.
func asBrowsersRead(s string) string {
	s = strings.NewReplacer("\t", "", "\n", "", "\r", "", `\`, "/").Replace(s)
	return strings.TrimFunc(s, func(r rune) bool { return r <= ' ' })
}

// carriedArePublic checks what a query and a fragment pass on: each value of
// the query, the fragment, and the fragment read as a query.
func carriedArePublic(query, fragment string, depth int) bool {
	values := append(queryParts(query), fragment)
	if strings.ContainsAny(fragment, "=&;") {
		values = append(values, queryParts(fragment)...)
	}
	return !slices.ContainsFunc(values, func(v string) bool { return !valueIsPublic(v, depth) })
}

// queryParts is the keys and values of a query, still escaped. url.Values would
// leave out the pairs that it cannot read, and others may read them.
func queryParts(query string) []string {
	var parts []string
	for _, pair := range strings.FieldsFunc(query, func(r rune) bool { return r == '&' || r == ';' }) {
		key, value, _ := strings.Cut(strings.ReplaceAll(pair, "+", " "), "=")
		parts = append(parts, key, value)
	}
	return parts
}

// valueIsPublic checks one escaped value that a link carries, which may be an
// address, or hold some.
func valueIsPublic(escaped string, depth int) bool {
	if escaped == "" {
		return true
	}
	value, ok := unescaped(escaped)
	if !ok || depth > maxInside {
		return false
	}
	if strings.HasPrefix(value, "{") || strings.HasPrefix(value, "[") || strings.HasPrefix(value, `"`) {
		var document any
		if json.Unmarshal([]byte(value), &document) == nil {
			return stringsArePublic(document, depth+1)
		}
	}
	address := asBrowsersRead(value)
	if !writtenArePublic(address) {
		return false
	}
	switch {
	case strings.HasPrefix(address, "//"):
		u, err := url.Parse(address)
		if err != nil || u.Host != "" && !publicHost(u.Hostname()) {
			return false
		}
	case !strings.Contains(address, "://"):
		if host, ok := namedHost(address); ok && !publicHost(host) {
			return false
		}
	}
	rest, fragment, _ := strings.Cut(address, "#")
	_, query, asked := strings.Cut(rest, "?")
	if !asked && fragment == "" {
		return true
	}
	return carriedArePublic(query, fragment, depth+1)
}

func stringsArePublic(document any, depth int) bool {
	switch v := document.(type) {
	case string:
		return valueIsPublic(v, depth)
	case []any:
		return !slices.ContainsFunc(v, func(item any) bool { return !stringsArePublic(item, depth) })
	case map[string]any:
		for key, item := range v {
			if !valueIsPublic(key, depth) || !stringsArePublic(item, depth) {
				return false
			}
		}
	}
	return true
}

// unescaped takes escapes off s until none is left, leaving those that are
// malformed. It gives up on a string that keeps yielding more.
func unescaped(s string) (string, bool) {
	for range maxEscapes {
		var b strings.Builder
		changed := false
		for i := 0; i < len(s); i++ {
			if s[i] == '%' && i+2 < len(s) {
				if c, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
					b.WriteByte(byte(c))
					i, changed = i+2, true
					continue
				}
			}
			b.WriteByte(s[i])
		}
		if !changed {
			return s, true
		}
		s = b.String()
	}
	return "", false
}

var (
	// written matches an address that is written out in full, and captures who
	// and where it goes to.
	written = regexp.MustCompile(`(?i)(?:https?|wss?|ftp):/*([^/?#\s<>"']*)([^/?#\s]*)`)
	// numeral is one part of an IPv4 address in any of the ways that are read.
	numeral = regexp.MustCompile(`^(?:0[xX][0-9a-fA-F]*|[0-9]+)$`)
)

// writtenArePublic checks every address that s spells out with its scheme.
func writtenArePublic(s string) bool {
	for _, m := range written.FindAllStringSubmatch(s, -1) {
		authorities := []string{strings.TrimRight(m[1], ".,;!)}")}
		// A quote does not end a user name, as in http://"@localhost.
		if strings.Contains(m[2], "@") {
			authorities = append(authorities, m[1]+m[2])
		}
		for _, authority := range authorities {
			if authority == "" {
				continue
			}
			host := authority[strings.LastIndexByte(authority, '@')+1:]
			u, err := url.Parse("http://" + host)
			if err != nil || !publicHost(u.Hostname()) {
				return false
			}
		}
	}
	return true
}

// namedHost is the host that a value without a scheme reads as an address of,
// if it does. Words, numbers and file names carried in a query do not count.
func namedHost(value string) (string, bool) {
	if strings.ContainsAny(value, " ") || strings.HasPrefix(value, "/") {
		return "", false
	}
	authority := value
	if end := strings.IndexAny(value, "/?#"); end >= 0 {
		authority = value[:end]
	}
	authority = authority[strings.LastIndexByte(authority, '@')+1:]
	if bracketed, ok := strings.CutPrefix(authority, "["); ok {
		host, _, closed := strings.Cut(bracketed, "]")
		return host, closed
	}
	if _, err := netip.ParseAddr(authority); err == nil {
		return authority, true
	}
	host, port, hasPort := strings.Cut(authority, ":")
	if hasPort {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return "", false
		}
	}
	name := hostName(host)
	parts := strings.Split(name, ".")
	switch {
	case name == "localhost":
		return host, true
	case !slices.ContainsFunc(parts, func(p string) bool { return !numeral.MatchString(p) }):
		// 127.1 is this machine, but 1.5 and 12:30 are not addresses.
		long := len(parts) == 4 || len(parts) > 1 && parts[0] == "127"
		packed, err := strconv.ParseUint(name, 0, 32)
		return host, long || hasPort && (len(parts) > 1 || err == nil && (packed >= 1<<24 || packed == 0))
	}
	return host, len(parts) > 1 && isTopLevel(parts[len(parts)-1]) && !slices.ContainsFunc(parts, notLabel)
}

// hostName is a host as a resolver is given it: in lower case, in ASCII, and
// without a final dot. It is "" for one that cannot be read.
func hostName(host string) string {
	if strings.ContainsFunc(host, func(r rune) bool { return r >= utf8.RuneSelf }) {
		// Full-width digits and ideographic full stops read as ASCII ones.
		mapped, err := idna.New(idna.MapForLookup(), idna.Transitional(false), idna.StrictDomainName(false)).ToASCII(host)
		if err != nil {
			return ""
		}
		host = mapped
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

// Names under these are on this machine or its network, or resolve to any
// address that the name spells, this machine's among them.
var localDomains = []string{
	"localhost", "localdomain", "local", "internal", "home.arpa",
	"localtest.me", "lvh.me", "vcap.me", "lacolhost.com", "localhost.direct",
	"traefik.me", "nip.io", "sslip.io", "xip.io",
}

var (
	hostLabel = regexp.MustCompile(`^[a-z0-9_-]+$`)
	// A top-level domain is letters, or an encoded name. Anything else can be
	// read as part of an IP address.
	topLevel = regexp.MustCompile(`^(?:[a-z]+|xn--[a-z0-9-]+)$`)
)

func isTopLevel(label string) bool { return topLevel.MatchString(label) }

func notLabel(label string) bool { return !hostLabel.MatchString(label) }

// recent is this machine's interface addresses as they were a moment ago. A
// message can hold many thousands of links to check.
var recent struct {
	sync.Mutex
	at    time.Time
	addrs []net.Addr
}

func recentAddresses() ([]net.Addr, error) {
	recent.Lock()
	defer recent.Unlock()
	if time.Since(recent.at) > time.Second {
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			return nil, err
		}
		recent.addrs, recent.at = addrs, time.Now()
	}
	return recent.addrs, nil
}

// publicHost reports whether a URL's host is a public IP address, or a name
// that is not known to lead back here.
func publicHost(host string) bool {
	if !strings.Contains(host, ":") {
		host = hostName(host)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		local, err := recentAddresses()
		return err == nil && publicFrom(ip, local)
	}
	labels := strings.Split(host, ".")
	if len(host) > 253 || len(labels) < 2 || !isTopLevel(labels[len(labels)-1]) || slices.ContainsFunc(labels, notLabel) {
		return false
	}
	return !slices.ContainsFunc(localDomains, func(d string) bool {
		return host == d || strings.HasSuffix(host, "."+d)
	})
}
