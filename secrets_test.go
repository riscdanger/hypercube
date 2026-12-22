package hypercube

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// No test runs the host's gopass, which has its user's secrets: a machine
// here has none, or the stand-in below. The program on its arguments looks
// for $GOPASS, which is no file.
func TestMain(m *testing.M) {
	os.Setenv("GOPASS", filepath.Join(os.DevNull, "gopass"))
	os.Exit(m.Run())
}

// standIn writes a stand-in for gopass and returns it: the three commands
// hypercube runs, with their exit statuses, on a store that keeps an entry
// as a file of the directory it returns. A file of the store, ran, has the
// arguments of each run.
func standIn(t *testing.T) (gopass, store string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gopass, store = filepath.Join(dir, "gopass"), filepath.Join(dir, "store")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, gopass, `#!/bin/sh
store='`+store+`'
echo "$*" >> "$store/ran"
for last; do :; done
case $1 in
ls)
	[ -f "$store/$last" ] && { echo "$last"; exit 0; }
	[ -d "$store/$last" ] && { cd "$store" && find "$last" -type f; exit 0; }
	echo "Entry \"$last\" not found" >&2
	exit 10 ;;
show)
	[ -f "$store/$last" ] || { echo "failed to retrieve secret" >&2; exit 11; }
	cat "$store/$last" ;;
insert)
	[ -e "$store/refuse" ] && { echo "failed to set" >&2; exit 12; }
	mkdir -p "$(dirname "$store/$last")" && cat > "$store/$last" ;;
*)
	exit 2 ;;
esac
`, 0o755)
	if err := os.Chmod(gopass, 0o755); err != nil {
		t.Fatal(err)
	}
	return gopass, store
}

// ran returns the commands the stand-in was run for since the last call,
// each by its first word.
func ran(t *testing.T, store string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(store, "ran"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(store, "ran"))
	var words []string
	for line := range strings.Lines(string(data)) {
		words = append(words, strings.Fields(line)[0])
	}
	return strings.Join(words, " ")
}

// secretive returns a machine of a schematic, x9, with a route that swaps
// a secret in, on a host whose user is tester, and the variables the test
// sets in host.
func secretive(t *testing.T, routes string) (m *machine, host map[string]string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, cubeFile("x9")), "hyper9(\n    run = [\"sh\"],\n    credentials = [\"API_TOKEN\", \"OTHER\"],\n    routes = ["+routes+"],\n)", 0o644)
	writeFile(t, filepath.Join(dir, dataDir, sharedDir, "x9", stampFile), "2026-01-01T00:00:00Z\n", 0o644)
	withStdDir(t, dir)
	host = map[string]string{"USER": "tester"}
	return &machine{h9: "h9", top: dir, data: filepath.Join(dir, dataDir), dir: dir, name: "x9",
		env: func(name string) string { return host[name] }, stderr: &bytes.Buffer{}}, host
}

const secretRoute = `
        route("api", "https://api.example.com/v1", env = {"API_URL": "{url}", "API_TOKEN": "{token}"},
              swap = {"authorization": secret("api", prefix = "Bearer ", login = "The API's settings page makes one.")}),
        route("docs", "https://docs.example.com", env = {"DOCS": "{url}"}),
    `

// A route a build names gets the same token in the build's plan, and the
// secret itself stays with the gateway.
func TestBuildRouteSecret(t *testing.T) {
	m, _ := secretive(t, `
        route("api", "https://api.example.com", env = {"API_URL": "{url}", "API_TOKEN": "{token}"},
              build = True,
              swap = {"authorization": secret("api", prefix = "Bearer ")}),
    `)
	gopass, store := standIn(t)
	writeFile(t, filepath.Join(store, "manifold/api/tester"), "the-real-secret\nurl: https://api.example.com\n", 0o600)
	m.gopass = gopass
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(project, projectCubeFile), `hyper9(build = [sh("true")])`, 0o644)
	m.dir = project
	stop, err := m.serveBuild()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	p, err := m.projectPlan()
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.ToPlan()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "env API_TOKEN=manifold:api:tester") || !strings.Contains(got, "env API_URL=http://127.0.0.1:") {
		t.Errorf("the build's route has no token and URL:\n%s", got)
	}
	if strings.Contains(got, "the-real-secret") {
		t.Errorf("the build's plan holds the secret:\n%s", got)
	}
}

// A route with a secret is made when gopass keeps the secret, and the
// machine has its token: the plan holds no secret, and making it decrypts
// none. The secret is read for the gateway, and goes to the URL its entry
// names and no other.
func TestSecrets(t *testing.T) {
	m, host := secretive(t, secretRoute)
	gopass, store := standIn(t)
	host["API_TOKEN"], host["OTHER"] = "a-token-of-the-host", "another"
	text := func() string {
		t.Helper()
		m.listed, m.shown = nil, nil
		p, err := m.plan(true)
		if err != nil {
			t.Fatal(err)
		}
		return must(p.ToPlan())
	}
	const passed = "\nenv API_TOKEN=a-token-of-the-host\nenv OTHER=another\n"

	// A host with no gopass, and one whose gopass keeps no such secret:
	// no route, and the credential of the variable's name is passed.
	for _, bin := range []string{"", gopass} {
		m.gopass = bin
		got := text()
		if !strings.Contains(got, passed) || strings.Contains(got, "API_URL") || strings.Contains(got, "manifold:") || !strings.Contains(got, "env DOCS=") {
			t.Errorf("with gopass %q and no secret, the plan is:\n%s", bin, got)
		}
	}
	if got := ran(t, store); got != "ls" {
		t.Errorf("for a plan with no secret kept, gopass ran %q", got)
	}

	// A folder of the entry's name is no entry, nor is another user's.
	writeFile(t, filepath.Join(store, "manifold/api/tester/deeper"), "x\n", 0o600)
	writeFile(t, filepath.Join(store, "manifold/api/other"), "the-other's\nurl: https://api.example.com\n", 0o600)
	if got := text(); strings.Contains(got, "API_URL") {
		t.Errorf("with a folder and another user's entry, the plan is:\n%s", got)
	}
	os.RemoveAll(filepath.Join(store, "manifold/api/tester"))
	ran(t, store)

	// The secret, kept: the machine has the route and the token, which
	// is the route's variable and no credential's.
	writeFile(t, filepath.Join(store, "manifold/api/tester"), "the-real-secret\nurl: https://api.example.com\nnote: kept by a test\n", 0o600)
	const routed = "\n# schematics/x9.star, route api\nenv API_URL=http://127.0.0.1:0/TOKEN/api\nenv API_TOKEN=manifold:api:tester\n"
	got := text()
	if !strings.Contains(got, routed) || !strings.Contains(got, "\nenv OTHER=another\n") {
		t.Errorf("no %q in:\n%s", routed, got)
	}
	for _, word := range []string{"the-real-secret", "a-token-of-the-host"} {
		if strings.Contains(got, word) {
			t.Errorf("the plan holds %s:\n%s", word, got)
		}
	}
	if got := ran(t, store); strings.Contains(got, "show") || got == "" {
		t.Errorf("for a plan, gopass ran %q", got)
	}

	// The gateway's swap is the secret for the token, read once.
	routes, err := m.routes()
	if err != nil || len(routes) != 2 || routes[0].name != "api" {
		t.Fatalf("the routes are %v, %v", routes, err)
	}
	for range 2 {
		swaps, err := m.swaps(routes[0])
		if err != nil || len(swaps) != 1 {
			t.Fatalf("the swaps are %v", err)
		}
		if s := swaps[0]; s.Header != "authorization" || s.Prefix != "Bearer " || s.Token != "manifold:api:tester" || s.Secret != "the-real-secret" {
			t.Errorf("the swap is for %s in %s after %q, with the secret right: %v", s.Token, s.Header, s.Prefix, s.Secret == "the-real-secret")
		}
	}
	if got := ran(t, store); got != "show" {
		t.Errorf("for two gateways' swaps, gopass ran %q", got)
	}
	if swaps, err := m.swaps(routes[1]); err != nil || swaps != nil {
		t.Errorf("a route with no secret has the swaps %v, %v", len(swaps), err)
	}

	// Another owner's secrets are another entry's, and another token.
	host["MANIFOLD_USER"] = "other"
	if got := text(); !strings.Contains(got, "\nenv API_TOKEN=manifold:api:other\n") {
		t.Errorf("as another owner, the plan is:\n%s", got)
	}
	host["MANIFOLD_USER"] = "no/name"
	if got := text(); !strings.Contains(got, passed) {
		t.Errorf("as an owner of no name, the plan is:\n%s", got)
	}
	delete(host, "MANIFOLD_USER")

	// An entry for another host, for a path beside the route's, or for
	// none: its secret goes to no route, and no error holds it.
	for entry, want := range map[string]string{
		"the-real-secret\nurl: https://evil.example.com\n":     "is for https://evil.example.com",
		"the-real-secret\nurl: https://api.example.com/v2\n":   "is for https://api.example.com/v2",
		"the-real-secret\nurl: https://api.example.com/v\n":    "is for https://api.example.com/v",
		"the-real-secret\nurl: http://api.example.com\n":       "is for http://api.example.com",
		"the-real-secret\nurl: https://api.example.com:8443\n": "is for https://api.example.com:8443",
		"the-real-secret\n": `no "url:" line`,
		"the-real-secret\nnote: https://api.example.com\n": `no "url:" line`,
		"\nurl: https://api.example.com\n":                 "no secret on its first line",
		"":                                                 "no secret on its first line",
	} {
		writeFile(t, filepath.Join(store, "manifold/api/tester"), entry, 0o600)
		m.listed, m.shown = nil, nil
		_, err := m.swaps(routes[0])
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("an entry of %q: %v, with no %q", strings.ReplaceAll(entry, "the-real-secret", "SECRET"), err, want)
		} else if strings.Contains(err.Error(), "the-real-secret") {
			t.Errorf("an error holds the secret: %v", err)
		}
	}
	// An entry for the host, or for a path the route's is under, is the
	// route's.
	for _, at := range []string{"https://api.example.com", "https://API.example.com/", "https://api.example.com/v1", "https://api.example.com/v1/"} {
		writeFile(t, filepath.Join(store, "manifold/api/tester"), "the-real-secret\r\nurl:   "+at+"  \r\n", 0o600)
		m.listed, m.shown = nil, nil
		if swaps, err := m.swaps(routes[0]); err != nil || len(swaps) != 1 || swaps[0].Secret != "the-real-secret" {
			t.Errorf("an entry for %s: %v", at, err)
		}
	}

	// gopass fails: so does the plan, with what gopass said.
	writeFile(t, gopass, "#!/bin/sh\necho 'the store is broken' >&2\nexit 13\n", 0o755)
	m.listed, m.shown = nil, nil
	if _, err := m.plan(false); err == nil || !strings.Contains(err.Error(), "the store is broken") || !strings.Contains(err.Error(), "gopass ls manifold/api/tester") {
		t.Errorf("with a gopass that fails: %v", err)
	}
	// One with no store is one with no secret.
	writeFile(t, gopass, "#!/bin/sh\necho 'password-store is not initialized' >&2\nexit 6\n", 0o755)
	if got := text(); !strings.Contains(got, passed) || strings.Contains(got, "API_URL") {
		t.Errorf("with a gopass that has no store, the plan is:\n%s", got)
	}
}

// hypercube login keeps what is pasted as the schematic's secret, for the
// route's URL, and shows it nowhere.
func TestLogin(t *testing.T) {
	m, host := secretive(t, secretRoute)
	gopass, store := standIn(t)
	said := m.stderr.(*bytes.Buffer)
	login := func(name, pasted string) error {
		said.Reset()
		m.stdin = strings.NewReader(pasted)
		m.listed, m.shown = nil, nil
		return m.login(name)
	}
	entry := filepath.Join(store, "manifold/api/tester")

	if err := login("", "a-token\n"); err == nil || !strings.Contains(err.Error(), "no gopass") {
		t.Errorf("with no gopass: %v", err)
	}
	m.gopass = gopass
	for pasted, want := range map[string]string{
		"":                 "nothing was pasted",
		"  \n":             "nothing was pasted",
		"a-\x1b[201~token": "more than a line of text",
	} {
		if err := login("", pasted); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q, pasted: %v, with no %q", pasted, err, want)
		}
	}
	if err := login("other", "a-token\n"); err == nil || !strings.Contains(err.Error(), "no secret called other") {
		t.Errorf("a secret the schematic doesn't name: %v", err)
	}
	if got := ran(t, store); got != "" {
		t.Errorf("with nothing to keep, gopass ran %q", got)
	}
	if _, err := os.Stat(entry); err == nil {
		t.Error("with nothing to keep, there is an entry")
	}

	for _, pasted := range []string{"  the-pasted-secret \r\n", "another-secret"} {
		if err := login("", pasted); err != nil {
			t.Fatal(err)
		}
		want := strings.TrimSpace(pasted) + "\nurl: https://api.example.com/v1\n"
		if got, err := os.ReadFile(entry); err != nil || string(got) != want {
			t.Errorf("the entry is %q, %v, not %q", got, err, want)
		}
		got := said.String()
		for _, word := range []string{"manifold/api/tester", "https://api.example.com/v1", "The API's settings page makes one.", "manifold:api:tester", "\napi: "} {
			if !strings.Contains(got, word) {
				t.Errorf("no %q in what login says:\n%s", word, got)
			}
		}
		if strings.Contains(got, strings.TrimSpace(pasted)) {
			t.Errorf("login shows the secret:\n%s", got)
		}
		if got := ran(t, store); got != "insert" {
			t.Errorf("to keep a secret, gopass ran %q", got)
		}
	}
	// What is kept is what a machine's gateway reads.
	routes, err := m.routes()
	if err != nil || len(routes) == 0 {
		t.Fatalf("after a login, the routes are %v, %v", routes, err)
	}
	if swaps, err := m.swaps(routes[0]); err != nil || len(swaps) != 1 || swaps[0].Secret != "another-secret" {
		t.Errorf("after a login, the swap: %v", err)
	}

	// Another owner's is another entry.
	host["MANIFOLD_USER"] = "work"
	if err := login("api", "the-work-secret\n"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(store, "manifold/api/work")); !strings.HasPrefix(string(got), "the-work-secret\n") {
		t.Errorf("another owner's entry is %q", got)
	}
	host["MANIFOLD_USER"] = "a b"
	if err := login("", "a-token\n"); err == nil || !strings.Contains(err.Error(), "$MANIFOLD_USER") {
		t.Errorf("an owner of no name: %v", err)
	}
	delete(host, "MANIFOLD_USER")

	// gopass can't keep it: the error is login's, without the secret.
	writeFile(t, filepath.Join(store, "refuse"), "", 0o600)
	if err := login("", "the-pasted-secret\n"); err == nil || !strings.Contains(err.Error(), "gopass insert manifold/api/tester") || strings.Contains(err.Error()+said.String(), "the-pasted-secret") {
		t.Errorf("with a gopass that can't keep it: %v\n%s", err, said)
	}
	os.Remove(filepath.Join(store, "refuse"))

	// A schematic with two secrets is asked which, and one with none has
	// nothing to log in to.
	two, _ := secretive(t, `
        route("a", "https://a.example.com", swap = {"x-key": secret("a")}),
        route("b", "https://b.example.com", swap = {"x-key": secret("b")}),
    `)
	two.gopass, two.stdin = gopass, strings.NewReader("b-secret\n")
	if err := two.login(""); err == nil || !strings.Contains(err.Error(), "hypercube login x9 a") {
		t.Errorf("a schematic with two secrets: %v", err)
	}
	if err := two.login("b"); err != nil {
		t.Errorf("the second of two secrets: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(store, "manifold/b/tester")); string(got) != "b-secret\nurl: https://b.example.com\n" {
		t.Errorf("the second secret's entry is %q", got)
	}
	none, _ := secretive(t, `route("docs", "https://docs.example.com")`)
	none.gopass, none.stdin = gopass, strings.NewReader("a-token\n")
	if err := none.login(""); err == nil || !strings.Contains(err.Error(), "names no secret") {
		t.Errorf("a schematic with no secret: %v", err)
	}
}

// claude9 with a login kept on the host: the machine has the route to
// Claude's API and the token, and the host's own token stays there. With
// an API key too, the key's route is the one Claude Code is told.
func TestClaude9Login(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gopass, store := standIn(t)
	host := map[string]string{"USER": "tester", "CLAUDE_CODE_OAUTH_TOKEN": "sk-ant-oat01-of-the-host"}
	m := &machine{h9: "h9", top: ".", data: data, dir: data, name: "claude9", gopass: gopass,
		env: func(name string) string { return host[name] }, stderr: &bytes.Buffer{}}
	text := func() string {
		t.Helper()
		m.listed, m.shown = nil, nil
		p, err := m.plan(true)
		if err != nil {
			t.Fatal(err)
		}
		return must(p.ToPlan())
	}
	if got := text(); !strings.Contains(got, "\nenv CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-of-the-host\n") || strings.Contains(got, "ANTHROPIC_") {
		t.Errorf("with no login kept, the plan is:\n%s", got)
	}

	if err := m.login(""); err == nil || !strings.Contains(err.Error(), "claude, forge") {
		t.Errorf("with two secrets, login without one: %v", err)
	}
	m.stdin = strings.NewReader("sk-ant-oat01-the-kept-one\n")
	if err := m.login("claude"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(store, "manifold/claude/tester")); string(got) != "sk-ant-oat01-the-kept-one\nurl: https://api.anthropic.com\n" {
		t.Errorf("the entry is %q", got)
	}
	if said := m.stderr.(*bytes.Buffer).String(); !strings.Contains(said, "claude setup-token") || strings.Contains(said, "the-kept-one") {
		t.Errorf("login says:\n%s", said)
	}
	got := text()
	const want = "\n# hypercube, MANIFOLD\nnetallow tcp!127.0.0.1!0\n\n# schematics/claude9.star, route claude\n" +
		"env ANTHROPIC_BASE_URL=http://127.0.0.1:0/TOKEN/claude\nenv CLAUDE_CODE_OAUTH_TOKEN=manifold:claude:tester\n"
	if !strings.Contains(got, want) || strings.Contains(got, "sk-ant-") || strings.Contains(got, "ANTHROPIC_API_KEY") {
		t.Errorf("with a login kept, no %q, or a secret, in:\n%s", want, got)
	}
	routes, err := m.routes()
	if err != nil || len(routes) != 1 {
		t.Fatalf("the routes are %v, %v", routes, err)
	}
	if swaps, err := m.swaps(routes[0]); err != nil || len(swaps) != 1 || swaps[0].Header != "authorization" || swaps[0].Prefix != "Bearer " ||
		swaps[0].Token != "manifold:claude:tester" || swaps[0].Secret != "sk-ant-oat01-the-kept-one" {
		t.Errorf("the gateway's swap: %v", err)
	}

	host["ANTHROPIC_API_KEY"] = "sk-ant-api03-a-key"
	got = text()
	for _, line := range []string{
		"\nenv ANTHROPIC_BASE_URL=http://127.0.0.1:0/TOKEN/anthropic\n",
		"\nenv ANTHROPIC_API_KEY=manifold\n",
		"\nenv CLAUDE_CODE_OAUTH_TOKEN=manifold:claude:tester\n",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("with a key and a login, no %q in:\n%s", line, got)
		}
	}
	if strings.Contains(got, "TOKEN/claude") || strings.Contains(got, "sk-ant-") {
		t.Errorf("with a key and a login, the plan is:\n%s", got)
	}
}
