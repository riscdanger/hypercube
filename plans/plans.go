// Package plans builds h9 plans: the lines of text that are a machine.
//
//	plan, err := plans.New().
//		Dir("./root", "#L", plans.RO).
//		Tmp("#L", plans.Up).
//		Cwd(".", plans.RW).
//		Net("outbound").
//		NetAllow("tcp!example.com!443").
//		Env("LANG", "C.UTF-8").
//		Run("sh", "-c", "make test").
//		ToPlan()
//
// A Builder is a value: a method returns a new one and leaves its receiver
// as it was, so one plan can be the base of several. Parse reads a plan's
// text into a Builder, and Layer puts one plan's lines on another's, which
// is how a project's plan adds to a harness's. Each line keeps what it is
// from, a file or whoever added it, and ToPlan writes that beside it.
//
// A Builder knows what h9 does with a line's place, and no more: it
// writes the lines that mount a tree first, as h9 runs them, and a line a
// plan has one of, such as memory, replaces the one before it. What a
// line's words mean is h9's to check.
package plans

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// How a mount or the working directory is reached: read-only, read and
// write, or as the layer of a union that takes its writes.
const (
	RO = "ro"
	RW = "rw"
	Up = "up"
)

// A Line is one line of a plan.
type Line struct {
	Words  []string // the command and its values, as h9 reads them: unquoted
	From   string   // what the line is from: a file's name, or who added it
	Number int      // its line in From, when From is a file
}

// String returns the line as a plan writes it.
func (l Line) String() string {
	words := make([]string, len(l.Words))
	for i, w := range l.Words {
		words[i] = Quote(w)
	}
	return strings.Join(words, " ")
}

// The lines that mount a tree. h9 runs them before every other line, in
// their order, and refuses one that comes after a bind.
var mounts = set("dir url archive builtin tmp")

// The lines a plan has one of: h9 takes the last.
var single = set("profile write net devices memory pids cpus timeout engine arch cwd gfx serveroot servetoken servenet run")

func set(words string) map[string]bool {
	s := map[string]bool{}
	for _, w := range strings.Fields(words) {
		s[w] = true
	}
	return s
}

// key returns what the line sets, when a plan has one line for it: the
// command, or for env the variable. A line replaces the ones with its key.
func (l Line) key() string {
	switch {
	case len(l.Words) == 0:
		return ""
	case single[l.Words[0]]:
		return l.Words[0]
	case l.Words[0] == "env" && len(l.Words) == 2:
		name, _, _ := strings.Cut(l.Words[1], "=")
		return "env " + name
	}
	return ""
}

// A Builder is a plan in the making: its lines, in the order they were
// added. The zero Builder is an empty plan.
type Builder struct {
	lines []Line
	from  string
	err   error
}

// New returns an empty plan.
func New() Builder { return Builder{} }

// From names what the lines added after it are from.
func (b Builder) From(name string) Builder {
	b.from = name
	return b
}

// add returns b with l as its last line, and without the lines l replaces.
// The first line that can't be one is the Builder's error, which ToPlan
// returns.
func (b Builder) add(l Line) Builder {
	if b.err != nil {
		return b
	}
	if len(l.Words) == 0 || l.Words[0] == "" {
		b.err = errors.New("plans: a line with no command")
		return b
	}
	for i, w := range l.Words {
		if strings.Contains(w, "\n") {
			// A word may be a secret, so the error doesn't hold it.
			what := "its command"
			if i > 0 {
				what = "a word of its " + l.Words[0] + " line"
			}
			b.err = fmt.Errorf("plans: %s holds a newline, which a line can't", what)
			return b
		}
	}
	if strings.Contains(l.From, "\n") {
		b.err = fmt.Errorf("plans: a line is from %q, which holds a newline", l.From)
		return b
	}
	l.Words = slices.Clone(l.Words)
	key := l.key()
	lines := make([]Line, 0, len(b.lines)+1)
	for _, old := range b.lines {
		if key == "" || old.key() != key {
			lines = append(lines, old)
		}
	}
	b.lines = append(lines, l)
	return b
}

// fail returns b with an error, if it has none yet.
func (b Builder) fail(format string, args ...any) Builder {
	if b.err == nil {
		b.err = fmt.Errorf("plans: "+format, args...)
	}
	return b
}

// Line adds any line, by its words: the command and its values.
func (b Builder) Line(words ...string) Builder {
	return b.add(Line{Words: words, From: b.from})
}

// Layer returns b with over's lines on it, each as its own method would
// add it: a line a plan has one of replaces b's. The lines keep what they
// are from.
func (b Builder) Layer(over Builder) Builder {
	if b.err == nil {
		b.err = over.err
	}
	for _, l := range over.lines {
		b = b.add(l)
	}
	return b
}

// Map returns b with each line as f returns it.
func (b Builder) Map(f func(Line) Line) Builder {
	mapped := Builder{from: b.from, err: b.err}
	for _, l := range b.lines {
		l.Words = slices.Clone(l.Words)
		mapped = mapped.add(f(l))
	}
	return mapped
}

// mount adds a line that takes one value, its parts joined by colons:
// SRC:DST:ACCESS. An empty part after the first is left out.
func (b Builder) mount(command string, parts ...string) Builder {
	for _, p := range parts[:len(parts)-1] {
		if strings.Contains(p, ":") {
			return b.fail("%s %q: h9 takes a ':' for the end of a path", command, p)
		}
	}
	for len(parts) > 1 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return b.Line(command, strings.Join(parts, ":"))
}

// Dir mounts the host's src at dst, which is a path in the machine or the
// name of a union, such as #L, the Linux root. access is RO, RW, or Up.
func (b Builder) Dir(src, dst, access string) Builder {
	return b.mount("dir", src, dst, access)
}

// Tmp mounts an empty tree in memory at dst.
func (b Builder) Tmp(dst, access string) Builder {
	return b.mount("tmp", dst, access)
}

// Bind binds the machine's src at dst, with a namespace's flags, such as
// "c" to allow new files.
func (b Builder) Bind(src, dst, flags string) Builder {
	return b.mount("bind", src, dst, flags)
}

// Cwd shares the host's path as the machine's working directory, RO or RW.
func (b Builder) Cwd(path, access string) Builder {
	if access == "" {
		return b.Line("cwd", path)
	}
	return b.Line("cwd", path, access)
}

func (b Builder) each(command, what string, values []string) Builder {
	for _, v := range values {
		if what == "" {
			b = b.Line(command, v)
		} else {
			b = b.Line(command, what, v)
		}
	}
	return b
}

// AllowRead makes each host path read-only to the machine.
func (b Builder) AllowRead(paths ...string) Builder { return b.each("allow", "read", paths) }

// AllowWrite lets the machine write each host path.
func (b Builder) AllowWrite(paths ...string) Builder { return b.each("allow", "write", paths) }

// DenyRead hides each host path from the machine, whether or not it is
// there: the machine can neither read it nor make it.
func (b Builder) DenyRead(paths ...string) Builder { return b.each("deny", "read", paths) }

// Net sets what the machine's network does: none, outbound, or all.
func (b Builder) Net(mode string) Builder { return b.Line("net", mode) }

// NetAllow lets the machine reach each pattern, such as
// tcp!example.com!443. With one, it reaches no other.
func (b Builder) NetAllow(patterns ...string) Builder { return b.each("netallow", "", patterns) }

// Memory bounds the machine's memory, as in 512M or 4G.
func (b Builder) Memory(size string) Builder { return b.Line("memory", size) }

// Timeout ends the machine after a time, as in 30s or 5m.
func (b Builder) Timeout(d string) Builder { return b.Line("timeout", d) }

// Env sets a variable of the machine's environment, in place of the
// plan's line for it.
func (b Builder) Env(name, value string) Builder {
	if name == "" || strings.ContainsAny(name, "=/") {
		return b.fail("env %q: not a variable's name", name)
	}
	return b.Line("env", name+"="+value)
}

// Run names the program the machine runs, and its arguments.
func (b Builder) Run(prog ...string) Builder {
	if len(prog) == 0 {
		return b.fail("run needs a program")
	}
	return b.Line(append([]string{"run"}, prog...)...)
}

// Lines returns the plan's lines as ToPlan writes them: the ones that
// mount a tree, then the rest, each in the order it was added.
func (b Builder) Lines() []Line {
	lines := make([]Line, 0, len(b.lines))
	for _, first := range []bool{true, false} {
		for _, l := range b.lines {
			if mounts[l.Words[0]] == first {
				l.Words = slices.Clone(l.Words)
				lines = append(lines, l)
			}
		}
	}
	return lines
}

// ToPlan returns the plan's text, for h9 --plan: its lines, each run of
// them under a comment that names what they are from. Its error is the
// first line that can't be one.
func (b Builder) ToPlan() (string, error) {
	if b.err != nil {
		return "", b.err
	}
	var text strings.Builder
	from := ""
	for i, l := range b.Lines() {
		if l.From != from || i == 0 {
			if i > 0 {
				text.WriteString("\n")
			}
			if l.From != "" {
				text.WriteString("# " + l.From + "\n")
			}
			from = l.From
		}
		text.WriteString(l.String() + "\n")
	}
	return text.String(), nil
}

// Quote returns word as a plan writes it: in single quotes, with a quote
// doubled, when it is empty or holds a blank, a quote, a ';' or a '#'.
func Quote(word string) string {
	if word != "" && !strings.ContainsAny(word, " \t\r\n';#") {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", "''") + "'"
}

// Parse returns the plan that text is, read as h9 reads it. A line whose
// first character is a '#' is a comment. In any other, words are separated
// by blanks, a ';' ends a line as a newline does, a word in single quotes
// holds blanks and ';', with a quote written twice, and a '#' that starts a word
// starts a comment, to the next ';' or the line's end.
//
// The lines are from name, each with its line number.
func Parse(name, text string) (Builder, error) {
	var b Builder
	for n, raw := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimLeft(raw, " \t\r"), "#") {
			continue
		}
		for rest := raw; rest != ""; {
			var words []string
			var err error
			if words, rest, err = split(rest); err != nil {
				return Builder{}, fmt.Errorf("%s:%d: %w", name, n+1, err)
			}
			if len(words) > 0 {
				b = b.add(Line{Words: words, From: name, Number: n + 1})
			}
		}
	}
	return b, b.err
}

// split returns the words of line's first plan line, and what of line
// comes after it.
func split(line string) (words []string, rest string, err error) {
	blank := func(c byte) bool { return c == ' ' || c == '\t' || c == '\r' }
	i := 0
	for {
		for i < len(line) && blank(line[i]) {
			i++
		}
		if i >= len(line) {
			return words, "", nil
		}
		if line[i] == ';' {
			return words, line[i+1:], nil
		}
		if line[i] == '#' {
			_, rest, _ = strings.Cut(line[i:], ";")
			return words, rest, nil
		}
		var word []byte
		quoted := false
		for ; i < len(line); i++ {
			c := line[i]
			if c == '\'' {
				if quoted && i+1 < len(line) && line[i+1] == '\'' {
					word = append(word, '\'')
					i++
				} else {
					quoted = !quoted
				}
				continue
			}
			if !quoted && (blank(c) || c == ';') {
				break
			}
			word = append(word, c)
		}
		if quoted {
			return nil, "", errors.New("a quote isn't closed")
		}
		words = append(words, string(word))
	}
}
