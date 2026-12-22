// Package manifold is MANIFOLD, a gateway between a machine and the hosts
// it works with. It runs on the host, beside the machine, which reaches it
// at a port of the host's loopback and by no other name:
//
//	gw, err := manifold.New(
//		manifold.Route{Name: "goproxy", To: proxy},
//		manifold.Route{Name: "anthropic", To: api, Headers: http.Header{"X-Api-Key": {key}}},
//	)
//	err = gw.Listen()
//	defer gw.Close()
//	gw.URL("anthropic") // http://127.0.0.1:PORT/TOKEN/anthropic
//
// A route is a name and one host: a request to the route's URL goes to
// that host, over HTTPS, and to no other, whatever the request says. The
// route's headers are set on it there, in place of the machine's own, so a
// credential is the gateway's to add and never the machine's to hold.
//
// A route swaps too: the machine holds a token, a word such as
// manifold:claude:risc that is no secret, and where a request has it in a
// header the route names, the gateway puts the secret in its place.
//
//	manifold.Route{Name: "claude", To: api, Swaps: []manifold.Swap{{
//		Header: "Authorization", Prefix: "Bearer ",
//		Token: manifold.Token("claude", "risc"), Secret: secret,
//	}}}
//
// The loopback is every program's on the host, so a route's URL holds a
// token, made for each gateway, and a request without it gets no route:
// a page in a browser can't guess what the machine was told.
//
// The gateway follows no redirect: the machine gets the answer as the
// host gave it, and a redirect to another host leads where the machine's
// own network lets it.
package manifold

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Placeholder is a gateway's URL before there is a gateway: what a route's
// URL is printed from, with a port and a token that are no one's.
const Placeholder = "http://127.0.0.1:0/TOKEN"

// A Route is one host the machine reaches through the gateway.
type Route struct {
	Name string // the route's path in the gateway: a word
	// To is where its requests go: an http or https URL of a host, and
	// the path, if any, that every request's path follows.
	To *url.URL
	// Headers are set on each request, in place of the machine's own of
	// those names: a credential, as a rule.
	Headers http.Header
	// Swaps are the headers in which a secret goes where the machine
	// sent its token.
	Swaps []Swap
}

// A Swap is one header of a route's requests in which the gateway puts a
// secret where the machine sent the token it has in the secret's place:
// Authorization: Bearer manifold:claude:risc leaves as Authorization:
// Bearer and the secret. A request without the token there leaves as it
// came, but one with a token of no secret of the route's, which goes to no
// host.
type Swap struct {
	Header string // the header's name
	Prefix string // what its value has before the token, in any case of letters: "Bearer "
	Token  string // what the machine has: see Token
	Secret string // what the route's host gets
}

// tokenPrefix starts every token.
const tokenPrefix = "manifold:"

// Token returns the token of the secret the words name: Token("claude",
// "risc") is manifold:claude:risc. It says which secret and is none
// itself: a machine has it in its environment.
func Token(words ...string) string { return tokenPrefix + strings.Join(words, ":") }

// A route's name is one element of a path.
var routeName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ValidName reports whether name can be a route's.
func ValidName(name string) bool { return routeName.MatchString(name) }

// fixed are the headers a route can't set: the proxy's own, which say
// where a request goes and how long it is.
var fixed = map[string]bool{
	"Host": true, "Content-Length": true, "Transfer-Encoding": true,
	"Connection": true, "Upgrade": true, "Te": true, "Trailer": true,
}

var headerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// ValidHeader reports why name can't be a header a route sets, or nil.
func ValidHeader(name string) error {
	switch {
	case !headerName.MatchString(name):
		return fmt.Errorf("%q is no header's name", name)
	case fixed[http.CanonicalHeaderKey(name)]:
		return fmt.Errorf("%s is the gateway's own header to set", http.CanonicalHeaderKey(name))
	}
	return nil
}

// ValidTarget reports why to can't be where a route's requests go, or nil.
func ValidTarget(to *url.URL) error {
	switch {
	case to == nil:
		return errors.New("no URL")
	case to.Scheme != "https" && to.Scheme != "http":
		return fmt.Errorf("%q is no http or https URL", to.Redacted())
	case to.Hostname() == "":
		return fmt.Errorf("%q names no host", to.Redacted())
	case to.User != nil || to.RawQuery != "" || to.Fragment != "":
		return fmt.Errorf("%q holds more than a host and a path", to.Redacted())
	}
	return nil
}

// A Gateway serves its routes. Its zero value is not one: see New.
type Gateway struct {
	// Transport makes the requests to the routes' hosts. Nil is a
	// transport of the gateway's own, with the host's proxies and roots.
	// It is set before the first request.
	Transport http.RoundTripper

	token  string
	routes map[string]*route
	server *http.Server
	addr   *net.TCPAddr
}

type route struct {
	base    string // To, with no slash at its end
	host    string
	headers http.Header
	swaps   map[string][]Swap // by the header's name, as http.Header has it
}

// swap puts the route's secrets in h, a request's headers, where they
// hold the secrets' tokens. It returns the name of a header that holds a
// token of no secret of the route's, or "" when none does.
func (rt *route) swap(h http.Header) (stray string) {
	for name, places := range rt.swaps {
	values:
		for i, v := range h[name] {
			unknown := false
			for _, s := range places {
				if len(v) < len(s.Prefix) || !strings.EqualFold(v[:len(s.Prefix)], s.Prefix) {
					continue
				}
				switch rest := v[len(s.Prefix):]; {
				case rest == s.Token:
					h[name][i] = s.Prefix + s.Secret
					continue values
				case strings.HasPrefix(rest, tokenPrefix):
					unknown = true
				}
			}
			if unknown {
				stray = name
			}
		}
	}
	return stray
}

// New returns a gateway of the routes, with a token of its own. It
// listens to nothing until Listen: until then it is an http.Handler.
func New(routes ...Route) (*Gateway, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	g := &Gateway{token: hex.EncodeToString(raw), routes: map[string]*route{}}
	for _, r := range routes {
		if !ValidName(r.Name) {
			return nil, fmt.Errorf("manifold: %q is no route's name: a word, such as \"goproxy\"", r.Name)
		}
		if g.routes[r.Name] != nil {
			return nil, fmt.Errorf("manifold: two routes are named %s", r.Name)
		}
		if err := ValidTarget(r.To); err != nil {
			return nil, fmt.Errorf("manifold: route %s: %w", r.Name, err)
		}
		headers := http.Header{}
		for name, values := range r.Headers {
			if err := ValidHeader(name); err != nil {
				return nil, fmt.Errorf("manifold: route %s: %w", r.Name, err)
			}
			for _, v := range values {
				// A value may be a secret, so the error doesn't hold it.
				if strings.ContainsAny(v, "\r\n\x00") {
					return nil, fmt.Errorf("manifold: route %s: its %s holds a newline", r.Name, name)
				}
				headers.Add(name, v)
			}
		}
		swaps := map[string][]Swap{}
		for _, s := range r.Swaps {
			if err := ValidHeader(s.Header); err != nil {
				return nil, fmt.Errorf("manifold: route %s: %w", r.Name, err)
			}
			// Neither error holds the secret.
			switch {
			case !strings.HasPrefix(s.Token, tokenPrefix) || strings.ContainsAny(s.Token+s.Prefix, "\r\n\x00"):
				return nil, fmt.Errorf("manifold: route %s: %q is no token for its %s: see Token", r.Name, s.Token, s.Header)
			case s.Secret == "" || strings.ContainsAny(s.Secret, "\r\n\x00"):
				return nil, fmt.Errorf("manifold: route %s: the secret for its %s is empty, or holds a newline", r.Name, s.Header)
			}
			name := http.CanonicalHeaderKey(s.Header)
			swaps[name] = append(swaps[name], s)
		}
		to := *r.To
		to.Path, to.RawPath = strings.TrimRight(to.Path, "/"), strings.TrimRight(to.RawPath, "/")
		g.routes[r.Name] = &route{base: to.String(), host: to.Host, headers: headers, swaps: swaps}
	}
	return g, nil
}

// Listen starts the gateway on a port of the host's loopback, which the
// system picks. Close ends it.
func (g *Gateway) Listen() error {
	if g.server != nil {
		return errors.New("manifold: the gateway listens already")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("manifold: %w", err)
	}
	g.addr = l.Addr().(*net.TCPAddr)
	g.server = &http.Server{
		Handler:           g,
		ReadHeaderTimeout: 30 * time.Second,
		// The machine has the terminal: a connection it drops is no news.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	go g.server.Serve(l)
	return nil
}

// Close ends the gateway and every request it is serving.
func (g *Gateway) Close() error {
	if g.server == nil {
		return nil
	}
	return g.server.Close()
}

// Port returns the loopback's port the gateway listens on, for the line
// of a plan that lets a machine reach it, or 0 before Listen.
func (g *Gateway) Port() int {
	if g.addr == nil {
		return 0
	}
	return g.addr.Port
}

// URL returns the URL of the route called name, as the machine is told
// it: the gateway's address, its token, and the route. Before Listen its
// port is 0.
func (g *Gateway) URL(name string) string {
	return fmt.Sprintf("http://127.0.0.1:%d/%s/%s", g.Port(), g.token, name)
}

// RouteURL returns the URL of the route called name in the gateway at
// base, which is Placeholder for a gateway that isn't yet.
func RouteURL(base, name string) string { return base + "/" + name }

// climbs reports whether a path, unescaped, has a segment that is "." or
// "..", which a host may take for the directory or the one above: as it is
// spelled, as %2e, between a %2f or a backslash that a host reads as a
// slash, or before a ';' and a parameter.
func climbs(path string) bool {
	for _, seg := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		seg, _, _ = strings.Cut(seg, ";")
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

// ServeHTTP sends a request for /TOKEN/NAME/PATH to the host of the route
// called NAME, as PATH, with the route's headers, and its secrets where the
// request has their tokens. A request with another token in its path, or
// for no route, is not found, and says no more.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		http.Error(w, "manifold: no tunnels, only routes", http.StatusMethodNotAllowed)
		return
	}
	token, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	name, path, found := strings.Cut(rest, "/")
	if found {
		path = "/" + path
	}
	rt := g.routes[name]
	if subtle.ConstantTimeCompare([]byte(token), []byte(g.token)) != 1 || rt == nil {
		http.NotFound(w, r)
		return
	}
	// A route's path is a fence, and the host the one to say where a
	// path with a ".." in it leads: such a request goes to none.
	target, err := url.Parse(rt.base + path)
	if err != nil || target.Host != rt.host || climbs(r.URL.Path) {
		http.Error(w, "manifold: "+name+": no such path", http.StatusBadRequest)
		return
	}
	target.RawQuery = r.URL.RawQuery
	// A token the route has no secret for names a secret all the same:
	// the request that holds one ends here, and its host never sees it.
	if stray := rt.swap(r.Header.Clone()); stray != "" {
		http.Error(w, "manifold: "+name+": the request's "+stray+" holds a token of no secret this machine has", http.StatusUnauthorized)
		return
	}
	proxy := &httputil.ReverseProxy{
		// Rewrite, not Director: the request leaves with no X-Forwarded
		// header, and none the machine sent.
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = target
			pr.Out.Host = target.Host
			rt.swap(pr.Out.Header)
			for h, values := range rt.headers {
				pr.Out.Header[h] = append([]string(nil), values...)
			}
		},
		Transport: g.transport(),
		// An answer is the machine's as it comes: a model's is a stream.
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			http.Error(w, "manifold: "+name+": "+err.Error(), http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

var ownTransport = func() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 0
	return t
}()

func (g *Gateway) transport() http.RoundTripper {
	if g.Transport != nil {
		return g.Transport
	}
	return ownTransport
}
