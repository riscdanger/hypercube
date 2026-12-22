package hypercube

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"autonaut.tools/hypercube/manifold"
)

// A secret is one a route swaps in: secret("claude") in a schematic. The
// host keeps it in gopass (https://www.gopass.pw), which hypercube runs
// and never links: as the entry manifold/NAME/ACCOUNT, the secret on its
// first line and, on a line after it, the URL it is for.
//
//	sk-ant-oat01-...
//	url: https://api.anthropic.com
//
// The machine has the token manifold:NAME:ACCOUNT in its place, which says
// which secret and is none. hypercube login writes an entry; a machine's
// start reads it, once, before the machine has the terminal, for the
// gateway alone. No plan holds a secret, and none is printed.
//
// A secret goes to the URL its entry names and to no other: a route to
// another host gets none, whatever schematic says so.

// secretStore is where gopass has the secrets: a folder of its store, or a
// store of their own mounted there, with its own recipients and remote.
const secretStore = "manifold"

// gopass's exit statuses for an entry, or a store, that isn't there: its
// docs/exit-codes.md, which says the numbers stay.
const (
	gopassNotInitialized = 6
	gopassNotFound       = 10
)

// gopassBinary returns the gopass to run: $GOPASS, else gopass on $PATH,
// or "" where there is none. Such a host keeps no secret, and its machines
// are as they are without one.
func gopassBinary() string {
	path, err := exec.LookPath(cmp.Or(os.Getenv("GOPASS"), "gopass"))
	if err != nil {
		return ""
	}
	return path
}

// An account is a word a gopass entry and a token can end in.
var accountName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// account returns whose secrets the machine uses: $MANIFOLD_USER, else the
// host's user, $USER.
func (m *machine) account() (string, error) {
	name := cmp.Or(m.env("MANIFOLD_USER"), m.env("USER"))
	if !accountName.MatchString(name) {
		return "", fmt.Errorf("%q is no name for the secrets' owner: set $MANIFOLD_USER to a word, as $USER is", name)
	}
	return name, nil
}

// entry returns the gopass entry of the secret called name.
func (m *machine) entry(name string) (string, error) {
	account, err := m.account()
	if err != nil {
		return "", err
	}
	return secretStore + "/" + name + "/" + account, nil
}

// token returns what the machine has in place of the secret called name.
func (m *machine) token(name string) (string, error) {
	account, err := m.account()
	if err != nil {
		return "", err
	}
	return manifold.Token(name, account), nil
}

// hasSecret reports whether the host keeps the secret called name. gopass
// lists the entry and decrypts nothing, so it asks for no passphrase: it
// is what a plan that is printed is made from.
func (m *machine) hasSecret(name string) (bool, error) {
	if m.gopass == "" {
		return false, nil
	}
	entry, err := m.entry(name)
	if err != nil {
		// No owner, no secrets.
		return false, nil
	}
	if has, ok := m.listed[entry]; ok {
		return has, nil
	}
	cmd := exec.Command(m.gopass, "ls", "--flat", entry)
	var out, said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &said
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || (exit.ExitCode() != gopassNotFound && exit.ExitCode() != gopassNotInitialized) {
			return false, fmt.Errorf("gopass ls %s: %w\n%s", entry, err, bytes.TrimSpace(said.Bytes()))
		}
	}
	// A folder of the name lists what it holds, and is no entry.
	has := slices.Contains(strings.Split(out.String(), "\n"), entry)
	if m.listed == nil {
		m.listed = map[string]bool{}
	}
	m.listed[entry] = has
	return has, nil
}

// A kept secret is an entry as gopass shows it.
type kept struct {
	value string // its first line
	at    string // its url, where the secret goes
}

// readSecret returns the secret called name, which hasSecret has said is
// there. gopass decrypts it, and asks the user for a passphrase where it
// needs one, by its own means: it has the terminal, and what it says is
// the user's to read.
func (m *machine) readSecret(name string) (kept, error) {
	entry, err := m.entry(name)
	if err != nil {
		return kept{}, err
	}
	if k, ok := m.shown[entry]; ok {
		return k, nil
	}
	// The whole entry as it is kept, whatever the user's settings show.
	cmd := exec.Command(m.gopass, "show", "--noparsing", "--password=false", entry)
	// A terminal is gopass's to ask at. What is piped in is the machine's.
	if f, ok := m.stdin.(*os.File); ok {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			cmd.Stdin = f
		}
	}
	if m.stderr != nil {
		cmd.Stderr = m.stderr
	}
	out, err := cmd.Output()
	if err != nil {
		return kept{}, fmt.Errorf("gopass show %s: %w", entry, err)
	}
	first, rest, _ := strings.Cut(string(out), "\n")
	k := kept{value: strings.TrimRight(first, "\r")}
	for line := range strings.Lines(rest) {
		if key, value, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(key) == "url" {
			k.at = strings.TrimSpace(value)
			break
		}
	}
	switch {
	case k.value == "":
		return kept{}, fmt.Errorf("gopass's %s has no secret on its first line", entry)
	case k.at == "":
		return kept{}, fmt.Errorf("gopass's %s has no \"url:\" line, which says where its secret goes: hypercube login %s writes one", entry, m.name)
	}
	if m.shown == nil {
		m.shown = map[string]kept{}
	}
	m.shown[entry] = k
	return k, nil
}

// within reports whether to, where a route's requests go, is at, the URL
// an entry says its secret is for, or a path under it.
func within(to *url.URL, at string) bool {
	u, err := url.Parse(at)
	if err != nil || u.Scheme != to.Scheme || !strings.EqualFold(u.Host, to.Host) {
		return false
	}
	base, path := strings.TrimRight(u.Path, "/"), strings.TrimRight(to.Path, "/")
	return path == base || strings.HasPrefix(path, base+"/")
}

// swaps returns a route's swaps for the gateway: its secret, read, in each
// header the route names, for the token the machine has.
func (m *machine) swaps(r route) ([]manifold.Swap, error) {
	s := r.secret()
	if s == nil {
		return nil, nil
	}
	k, err := m.readSecret(s.name)
	if err != nil {
		return nil, err
	}
	if !within(r.to, k.at) {
		entry, _ := m.entry(s.name)
		return nil, fmt.Errorf("%s: the route %s goes to %s, and gopass's %s is for %s: its secret goes nowhere else", r.from, r.name, r.to, entry, k.at)
	}
	token, err := m.token(s.name)
	if err != nil {
		return nil, err
	}
	var all []manifold.Swap
	for _, sw := range r.swaps {
		all = append(all, manifold.Swap{Header: sw.header, Prefix: sw.secret.prefix, Token: token, Secret: k.value})
	}
	return all, nil
}

// login asks the user for the schematic's secret called name, or for its
// one secret when name is "", and keeps it in gopass, for the URL of the
// route that names it.
func (m *machine) login(name string) error {
	c, err := m.cube()
	if err != nil {
		return err
	}
	var found []route
	var names []string
	if c != nil {
		for _, r := range c.routes {
			if s := r.secret(); s != nil && (name == "" || s.name == name) {
				found = append(found, r)
				if !slices.Contains(names, s.name) {
					names = append(names, s.name)
				}
			}
		}
	}
	switch {
	case len(names) == 0 && name != "":
		return fmt.Errorf("%s names no secret called %s", m.name, name)
	case len(names) == 0:
		return fmt.Errorf("%s names no secret: a route's swap does, in a schematic", m.name)
	case len(names) > 1:
		return fmt.Errorf("%s names the secrets %s: say which, as in hypercube login %s %s", m.name, strings.Join(names, ", "), m.name, names[0])
	case m.gopass == "":
		return errors.New("no gopass, which keeps the secrets: install it (https://www.gopass.pw), or set $GOPASS to it")
	}
	r := found[0]
	s := r.secret()
	entry, err := m.entry(s.name)
	if err != nil {
		return err
	}
	token, err := m.token(s.name)
	if err != nil {
		return err
	}
	at := strings.TrimRight(r.to.String(), "/")
	fmt.Fprintf(m.stderr, "The secret %s is for %s, and gopass keeps it as %s.\n", s.name, at, entry)
	if s.login != "" {
		fmt.Fprintln(m.stderr, s.login)
	}
	fmt.Fprintf(m.stderr, "%s: ", s.name)
	line, err := m.pasted()
	// The line's end, which wasn't shown either.
	fmt.Fprintln(m.stderr)
	if err != nil {
		return err
	}
	value := strings.TrimSpace(line)
	switch {
	case value == "":
		return errors.New("nothing was pasted, and nothing is kept")
	case strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r == 0x7f }):
		return errors.New("what was pasted is more than a line of text, and nothing is kept")
	}
	cmd := exec.Command(m.gopass, "insert", "--force", entry)
	cmd.Stdin = strings.NewReader(value + "\nurl: " + at + "\n")
	cmd.Stdout, cmd.Stderr = m.stderr, m.stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("gopass insert %s: %w", entry, err)
	}
	fmt.Fprintf(m.stderr, "Kept. A %s machine has %s in its place, and MANIFOLD the secret.\n", m.name, token)
	return nil
}

// pasted reads a line from the machine's stdin, which a terminal doesn't
// show as it is typed or pasted. stty hides it, and is no terminal's
// where stdin is a file or a pipe: there is nothing to hide then.
func (m *machine) pasted() (string, error) {
	if f, ok := m.stdin.(*os.File); ok {
		stty := func(args ...string) ([]byte, error) {
			cmd := exec.Command("stty", args...)
			cmd.Stdin = f
			return cmd.Output()
		}
		if was, err := stty("-g"); err == nil {
			if _, err := stty("-echo"); err == nil {
				defer stty(strings.TrimSpace(string(was)))
			}
		}
	}
	// An interrupt ends the program by this function's return, with the
	// terminal as it was.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	type read struct {
		line string
		err  error
	}
	done := make(chan read, 1)
	go func() {
		line, err := bufio.NewReader(m.stdin).ReadString('\n')
		done <- read{line, err}
	}()
	select {
	case <-stop:
		return "", errors.New("interrupted, and nothing is kept")
	case r := <-done:
		if r.err != nil && !errors.Is(r.err, io.EOF) {
			return "", r.err
		}
		return r.line, nil
	}
}
