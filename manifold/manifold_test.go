package manifold

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// A test's host: what the gateway sent it, and what it answers. No test
// here listens, so that each runs in a machine, which can't.
type host struct {
	got    *http.Request
	body   string
	answer func(*http.Request) *http.Response
}

func (h *host) RoundTrip(r *http.Request) (*http.Response, error) {
	h.got = r
	if r.Body != nil {
		b, _ := io.ReadAll(r.Body)
		h.body = string(b)
	}
	if h.answer != nil {
		return h.answer(r), nil
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/plain"}, "X-From": {"the host"}},
		Body:       io.NopCloser(strings.NewReader("an answer\n")),
		Request:    r,
	}, nil
}

func parse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func gateway(t *testing.T, routes ...Route) (*Gateway, *host) {
	t.Helper()
	g, err := New(routes...)
	if err != nil {
		t.Fatal(err)
	}
	h := &host{}
	g.Transport = h
	return g, h
}

// path returns the path of a route's URL, and what follows it.
func path(t *testing.T, g *Gateway, name, rest string) string {
	t.Helper()
	return parse(t, g.URL(name)).Path + rest
}

// A request to a route's URL goes to the route's host, by HTTPS, as the
// path and query it has after the route, with the body and the machine's
// headers, and the answer comes back as the host gave it.
func TestRoute(t *testing.T) {
	g, h := gateway(t,
		Route{Name: "goproxy", To: parse(t, "https://proxy.golang.org")},
		Route{Name: "api", To: parse(t, "https://api.example.com/v2/")},
	)
	for _, c := range []struct{ route, rest, want string }{
		{"goproxy", "/golang.org/x/text/@v/list", "https://proxy.golang.org/golang.org/x/text/@v/list"},
		{"goproxy", "/github.com/!burnt!sushi/toml/@v/v1.4.0.zip", "https://proxy.golang.org/github.com/!burnt!sushi/toml/@v/v1.4.0.zip"},
		{"goproxy", "", "https://proxy.golang.org"},
		{"goproxy", "/", "https://proxy.golang.org/"},
		{"api", "/messages?beta=true&x=a%20b", "https://api.example.com/v2/messages?beta=true&x=a%20b"},
		// An escape stays as the machine wrote it.
		{"api", "/a%2Fb/c", "https://api.example.com/v2/a%2Fb/c"},
		// A path can't name another host.
		{"api", "//evil.example/x", "https://api.example.com/v2//evil.example/x"},
		{"api", "/@evil.example/x", "https://api.example.com/v2/@evil.example/x"},
	} {
		req := httptest.NewRequest("POST", path(t, g, c.route, c.rest), strings.NewReader("a body"))
		req.Header.Set("Anthropic-Version", "2023-06-01")
		req.Header.Set("X-Forwarded-For", "10.0.0.1")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != http.StatusOK || w.Body.String() != "an answer\n" || w.Header().Get("X-From") != "the host" {
			t.Errorf("%s%s: the answer is %d %q, %v", c.route, c.rest, w.Code, w.Body, w.Header())
			continue
		}
		want := parse(t, c.want)
		if got := h.got.URL.String(); got != c.want {
			t.Errorf("%s%s goes to %s, not %s", c.route, c.rest, got, c.want)
		}
		if h.got.Host != want.Host || h.got.URL.Host != want.Host {
			t.Errorf("%s%s goes to the host %s, %s", c.route, c.rest, h.got.Host, h.got.URL.Host)
		}
		if h.body != "a body" || h.got.Method != "POST" || h.got.Header.Get("Anthropic-Version") != "2023-06-01" {
			t.Errorf("%s%s: the host got %s %q, %v", c.route, c.rest, h.got.Method, h.body, h.got.Header)
		}
		if f := h.got.Header.Values("X-Forwarded-For"); len(f) > 0 {
			t.Errorf("%s%s: the host is told who asked: %q", c.route, c.rest, f)
		}
	}
}

// A route's headers replace the machine's own of those names, and the
// rest of the machine's pass: the credential is the gateway's to add.
func TestHeaders(t *testing.T) {
	g, h := gateway(t,
		Route{Name: "anthropic", To: parse(t, "https://api.anthropic.com"), Headers: http.Header{"x-api-key": {"the-real-key"}}},
		Route{Name: "plain", To: parse(t, "https://example.com")},
	)
	req := httptest.NewRequest("POST", path(t, g, "anthropic", "/v1/messages"), nil)
	req.Header.Set("X-Api-Key", "manifold")
	req.Header.Add("X-Api-Key", "another")
	req.Header.Set("Authorization", "Bearer the-machine's")
	g.ServeHTTP(httptest.NewRecorder(), req)
	if got := h.got.Header.Values("X-Api-Key"); len(got) != 1 || got[0] != "the-real-key" {
		t.Errorf("the host got the keys %q", got)
	}
	if got := h.got.Header.Get("Authorization"); got != "Bearer the-machine's" {
		t.Errorf("a header the route doesn't set arrives as %q", got)
	}

	// A route that sets none passes the machine's own.
	req = httptest.NewRequest("GET", path(t, g, "plain", "/"), nil)
	req.Header.Set("X-Api-Key", "the-machine's")
	g.ServeHTTP(httptest.NewRecorder(), req)
	if got := h.got.Header.Get("X-Api-Key"); got != "the-machine's" {
		t.Errorf("a route with no headers sends the key %q", got)
	}
}

// Without the gateway's token, or for no route of its own, a request is
// not found and reaches no host; and the gateway is no proxy to tunnel
// through.
func TestRefused(t *testing.T) {
	g, h := gateway(t, Route{Name: "api", To: parse(t, "https://api.example.com")})
	other, _ := gateway(t, Route{Name: "api", To: parse(t, "https://api.example.com")})
	if g.token == other.token || len(g.token) < 32 {
		t.Fatalf("two gateways' tokens are %q and %q", g.token, other.token)
	}
	for _, target := range []string{
		"/",
		"/api/v1",
		"/TOKEN/api/v1",
		"/" + other.token + "/api/v1",
		"/" + g.token,
		"/" + g.token + "/",
		"/" + g.token + "/none/v1",
		"/" + g.token + "/API/v1",
		"/x/" + g.token + "/api/v1",
		"//" + g.token + "/api/v1",
	} {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
		if w.Code != http.StatusNotFound || h.got != nil {
			t.Errorf("GET %s is %d, and reached a host: %v", strings.ReplaceAll(target, g.token, "<token>"), w.Code, h.got != nil)
		}
		if strings.Contains(w.Body.String(), g.token) {
			t.Errorf("GET %s is told the token", target)
		}
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("CONNECT", "//api.example.com:443", nil))
	if w.Code != http.StatusMethodNotAllowed || h.got != nil {
		t.Errorf("CONNECT is %d", w.Code)
	}
}

// A redirect is the machine's to follow or not: the gateway passes it.
func TestRedirect(t *testing.T) {
	g, h := gateway(t, Route{Name: "api", To: parse(t, "https://api.example.com")})
	h.answer = func(r *http.Request) *http.Response {
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": {"https://elsewhere.example/x"}},
			Body:       http.NoBody,
			Request:    r,
		}
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", path(t, g, "api", "/x"), nil))
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://elsewhere.example/x" {
		t.Errorf("a redirect comes back as %d to %q", w.Code, w.Header().Get("Location"))
	}
}

// What can't be a route: a name that is more than a word, a URL that is
// more than a host and a path, a header that is the gateway's own, and a
// value that would be a second header.
func TestNew(t *testing.T) {
	ok := parse(t, "https://example.com")
	for what, routes := range map[string][]Route{
		"a name with a slash":   {{Name: "a/b", To: ok}},
		"no name":               {{Name: "", To: ok}},
		"a name in capitals":    {{Name: "API", To: ok}},
		"one name twice":        {{Name: "a", To: ok}, {Name: "a", To: ok}},
		"no URL":                {{Name: "a"}},
		"a file's URL":          {{Name: "a", To: parse(t, "file:///etc/passwd")}},
		"no host":               {{Name: "a", To: parse(t, "https:///x")}},
		"a query":               {{Name: "a", To: parse(t, "https://example.com/?x=1")}},
		"a user":                {{Name: "a", To: parse(t, "https://u:p@example.com/")}},
		"the Host header":       {{Name: "a", To: ok, Headers: http.Header{"host": {"x"}}}},
		"a header with a blank": {{Name: "a", To: ok, Headers: http.Header{"a b": {"x"}}}},
		"a value of two lines":  {{Name: "a", To: ok, Headers: http.Header{"X-Key": {"secret\r\nX-Other: y"}}}},
	} {
		_, err := New(routes...)
		if err == nil {
			t.Errorf("%s is taken", what)
		} else if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "u:p") {
			t.Errorf("%s: the error holds a secret: %v", what, err)
		}
	}
	g, err := New(Route{Name: "a", To: ok})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := g.URL("a"), "http://127.0.0.1:0/"+g.token+"/a"; got != want || g.Port() != 0 {
		t.Errorf("before it listens, a route's URL is %s, not %s", got, want)
	}
	if got := RouteURL(Placeholder, "a"); got != "http://127.0.0.1:0/TOKEN/a" {
		t.Errorf("a route's URL with no gateway is %s", got)
	}
}

// A route's path is a fence: a request can't climb out of it to another
// path of the host, with a "." or a ".." however it is spelled.
func TestPathStays(t *testing.T) {
	g, h := gateway(t, Route{Name: "bucket", To: parse(t, "https://storage.example.com/one-bucket")})
	get := func(rest string) int {
		h.got = nil
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("GET", path(t, g, "bucket", rest), nil))
		return w.Code
	}
	for _, rest := range []string{
		"/../other-bucket/file",
		"/a/../../other-bucket/file",
		"/%2e%2e/other-bucket/file",
		"/a/%2E%2E/%2e%2e/other-bucket/file",
		"/.%2e/other-bucket/file",
		"/a%2f..%2f..%2fother-bucket/file",
		"/a%5c..%5c..%5cother-bucket%5cfile",
		"/a/..;x=1/other-bucket/file",
		"/a/./b",
		"/..",
	} {
		if code := get(rest); code != http.StatusBadRequest || h.got != nil {
			t.Errorf("GET %s is %d, and reached the host: %v", rest, code, h.got != nil)
		}
	}
	// Dots that climb nowhere are a name's own.
	for rest, want := range map[string]string{
		"/a/b..c/file..zip": "https://storage.example.com/one-bucket/a/b..c/file..zip",
		"/a/.hidden/...":    "https://storage.example.com/one-bucket/a/.hidden/...",
	} {
		if code := get(rest); code != http.StatusOK || h.got == nil || h.got.URL.String() != want {
			t.Errorf("GET %s is %d, and the host got %v, not %s", rest, code, h.got, want)
		}
	}
}

// A route puts a secret where a request's header holds its token, and
// nowhere else: a request without the token leaves as it came, and one
// with a token of no secret of the route's goes to no host.
func TestSwap(t *testing.T) {
	const mine, bots = "the-real-token", "the-bot's-token"
	g, h := gateway(t,
		Route{Name: "claude", To: parse(t, "https://api.anthropic.com"), Swaps: []Swap{
			{Header: "authorization", Prefix: "Bearer ", Token: Token("claude", "risc"), Secret: mine},
			{Header: "Authorization", Prefix: "Bearer ", Token: Token("claude", "bot"), Secret: bots},
			{Header: "x-api-key", Token: Token("claude", "risc"), Secret: mine},
		}},
		Route{Name: "plain", To: parse(t, "https://example.com")},
	)
	if got := Token("claude", "risc"); got != "manifold:claude:risc" {
		t.Fatalf("the token is %q", got)
	}
	send := func(route string, headers map[string]string, body string) (code int, answer string) {
		t.Helper()
		h.got, h.body = nil, ""
		req := httptest.NewRequest("POST", path(t, g, route, "/v1/messages"), strings.NewReader(body))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	for _, c := range []struct{ header, sent, want string }{
		{"Authorization", "Bearer manifold:claude:risc", "Bearer " + mine},
		{"Authorization", "Bearer manifold:claude:bot", "Bearer " + bots},
		// A scheme's letters are of any case, and leave as the route has them.
		{"Authorization", "bearer manifold:claude:risc", "Bearer " + mine},
		{"X-Api-Key", "manifold:claude:risc", mine},
		// What isn't a token is the machine's own, and leaves as it came.
		{"Authorization", "Bearer sk-ant-the-machine's-own", "Bearer sk-ant-the-machine's-own"},
		{"Authorization", "Basic bWFuaWZvbGQ6Y2xhdWRlOnJpc2M=", "Basic bWFuaWZvbGQ6Y2xhdWRlOnJpc2M="},
		{"Authorization", "", ""},
		// A token outside the headers the route names is a word.
		{"X-Other", "Bearer manifold:claude:risc", "Bearer manifold:claude:risc"},
	} {
		code, _ := send("claude", map[string]string{c.header: c.sent}, "a body with manifold:claude:risc in it")
		if code != http.StatusOK || h.got == nil {
			t.Errorf("%s: %s is %d, and reached the host: %v", c.header, c.sent, code, h.got != nil)
			continue
		}
		if got := h.got.Header.Get(c.header); got != c.want {
			t.Errorf("%s: %s leaves as %q, not %q", c.header, c.sent, got, c.want)
		}
		if h.body != "a body with manifold:claude:risc in it" {
			t.Errorf("%s: %s: the body leaves as %q", c.header, c.sent, h.body)
		}
	}

	// A token of no secret here: another's, or one this token starts.
	for _, sent := range []string{"Bearer manifold:claude:boss", "Bearer manifold:claude:risc2", "Bearer manifold:"} {
		code, answer := send("claude", map[string]string{"Authorization": sent}, "")
		if code != http.StatusUnauthorized || h.got != nil {
			t.Errorf("%s is %d, and reached the host: %v", sent, code, h.got != nil)
		}
		if strings.Contains(answer, mine) || strings.Contains(answer, bots) {
			t.Errorf("%s is answered with a secret: %s", sent, answer)
		}
	}

	// A route with no swaps has no tokens: every header is the machine's.
	if code, _ := send("plain", map[string]string{"Authorization": "Bearer manifold:claude:risc"}, ""); code != http.StatusOK ||
		h.got.Header.Get("Authorization") != "Bearer manifold:claude:risc" {
		t.Errorf("a route with no swaps is %d, with %q", code, h.got.Header.Get("Authorization"))
	}

	for want, s := range map[string]Swap{
		"gateway's own header": {Header: "Host", Token: Token("a"), Secret: "s"},
		"no header's name":     {Header: "a b", Token: Token("a"), Secret: "s"},
		"is no token":          {Header: "x-key", Token: "a-word", Secret: "s"},
		"no token for":         {Header: "x-key", Token: Token("a") + "\n", Secret: "s"},
		"empty":                {Header: "x-key", Token: Token("a")},
		"holds a newline":      {Header: "x-key", Token: Token("a"), Secret: "the-real\ntoken"},
	} {
		_, err := New(Route{Name: "a", To: parse(t, "https://example.com"), Swaps: []Swap{s}})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a swap of %q in %s: %v, with no %q", s.Token, s.Header, err, want)
		} else if strings.Contains(err.Error(), "the-real") {
			t.Errorf("an error holds the secret: %v", err)
		}
	}
}
