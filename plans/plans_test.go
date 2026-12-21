package plans

import (
	"slices"
	"strings"
	"testing"
)

func TestBuilder(t *testing.T) {
	plan, err := New().From("the machine").
		Dir("./root", "#L", RO).
		Tmp("#L", Up).
		Dir("./home", "/mnt/home", RW).
		Bind("/mnt/home", "#L/root", "c").
		Cwd(".", RW).
		AllowRead("./.git/config", "./a dir").
		DenyRead("./.env").
		Net("outbound").
		NetAllow("tcp!example.com!443", "udp!::1!65535").
		Memory("4G").
		Timeout("30m").
		Env("LANG", "C.UTF-8").
		Env("NOTE", "it's here; # really").
		Env("EMPTY", "").
		Run("sh", "-c", "make test").
		Line("pids", "256").
		ToPlan()
	if err != nil {
		t.Fatal(err)
	}
	const want = `# the machine
dir './root:#L:ro'
tmp '#L:up'
dir ./home:/mnt/home:rw
bind '/mnt/home:#L/root:c'
cwd . rw
allow read ./.git/config
allow read './a dir'
deny read ./.env
net outbound
netallow tcp!example.com!443
netallow udp!::1!65535
memory 4G
timeout 30m
env LANG=C.UTF-8
env 'NOTE=it''s here; # really'
env EMPTY=
run sh -c 'make test'
pids 256
`
	if plan != want {
		t.Errorf("the plan is:\n%s\nnot:\n%s", plan, want)
	}
}

// A mount is written before every other line, wherever it was added, and
// a line a plan has one of replaces the one before it.
func TestOrderAndReplace(t *testing.T) {
	b := New().
		Dir("./base", "#L", RO).
		Bind("/mnt/home", "#L/root", "c").
		Memory("4G").
		Env("TERM", "xterm").
		Env("LANG", "C").
		Run("claude").
		Cwd(".", RW)
	b = b.Dir("./layer", "#L", RO).Tmp("/tmp", "").Memory("8G").Env("TERM", "dumb").Run("sh").Cwd(".", RO).Net("none").Net("outbound")
	var got []string
	for _, l := range b.Lines() {
		got = append(got, l.String())
	}
	want := []string{
		"dir './base:#L:ro'", "dir './layer:#L:ro'", "tmp /tmp",
		"bind '/mnt/home:#L/root:c'", "env LANG=C", "memory 8G", "env TERM=dumb", "run sh", "cwd . ro", "net outbound",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the lines are\n%q, not\n%q", got, want)
	}
}

// One plan can be the base of several.
func TestBuilderIsAValue(t *testing.T) {
	base := New().Dir("./root", "#L", RO).Memory("1G").NetAllow("tcp!a!443")
	one := base.Memory("2G").NetAllow("tcp!b!443")
	two := base.Run("sh").Map(func(l Line) Line {
		l.Words[0] = strings.ToUpper(l.Words[0])
		return l
	})
	text := func(b Builder) string {
		plan, err := b.ToPlan()
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	for plan, want := range map[string]string{
		text(base): "dir './root:#L:ro'\nmemory 1G\nnetallow tcp!a!443\n",
		text(one):  "dir './root:#L:ro'\nnetallow tcp!a!443\nmemory 2G\nnetallow tcp!b!443\n",
		text(two):  "DIR './root:#L:ro'\nMEMORY 1G\nNETALLOW tcp!a!443\nRUN sh\n",
	} {
		if plan != want {
			t.Errorf("a plan is %q, not %q", plan, want)
		}
	}
}

// A plan's lines on another's: each keeps what it is from, and the one a
// plan has one of replaces the base's.
func TestLayer(t *testing.T) {
	harness, err := Parse("harness.plan", "# the harness\ndir ./alpine:'#L':ro\ntmp '#L:up'\nbind /mnt/home:'#L'/root:c\nmemory 4G\nenv TERM=xterm\nrun claude\n")
	if err != nil {
		t.Fatal(err)
	}
	project, err := Parse("AGENTS.plan", "\n\nmemory 8G ; netallow tcp!proxy.golang.org!443\nenv TERM=dumb\n")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := harness.From("hypercube").Dir("./project", "#L", RO).Layer(project).From("hypercube").DenyRead("./.git").ToPlan()
	if err != nil {
		t.Fatal(err)
	}
	const want = `# harness.plan
dir './alpine:#L:ro'
tmp '#L:up'

# hypercube
dir './project:#L:ro'

# harness.plan
bind '/mnt/home:#L/root:c'
run claude

# AGENTS.plan
memory 8G
netallow tcp!proxy.golang.org!443
env TERM=dumb

# hypercube
deny read ./.git
`
	if plan != want {
		t.Errorf("the plan is:\n%s\nnot:\n%s", plan, want)
	}
	lines := harness.Layer(project).Lines()
	if l := lines[len(lines)-3]; l.From != "AGENTS.plan" || l.Number != 3 || !slices.Equal(l.Words, []string{"memory", "8G"}) {
		t.Errorf("the project's memory line is %+v", l)
	}
}

func TestParse(t *testing.T) {
	for text, want := range map[string][][]string{
		"":                                     nil,
		"\n\n  \t\r\n":                         nil,
		"# a comment; run sh\nrun  claude\t-p": {{"run", "claude", "-p"}},
		"  # indented; run sh":                 nil,
		"memory 4G # why; run sh":              {{"memory", "4G"}, {"run", "sh"}},
		"memory 4G;run sh ; ;":                 {{"memory", "4G"}, {"run", "sh"}},
		"tmp '#L:up'\r\ncwd . rw\r\n":          {{"tmp", "#L:up"}, {"cwd", ".", "rw"}},
		"tmp #L:up":                            {{"tmp"}},
		"env A=b#c":                            {{"env", "A=b#c"}},
		"env 'A=it''s; a # b' x":               {{"env", "A=it's; a # b", "x"}},
		"env A='b c'd''":                       {{"env", "A=b cd"}},
		"run sh -c ''":                         {{"run", "sh", "-c", ""}},
		"run sh -c ''''":                       {{"run", "sh", "-c", "'"}},
	} {
		b, err := Parse("a.plan", text)
		if err != nil {
			t.Errorf("Parse(%q): %v", text, err)
			continue
		}
		var got [][]string
		for _, l := range b.lines {
			got = append(got, l.Words)
		}
		if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
			t.Errorf("Parse(%q) has the lines %q, not %q", text, got, want)
		}
	}
	if _, err := Parse("a.plan", "memory 4G\n\nrun sh -c 'echo\n"); err == nil || !strings.HasPrefix(err.Error(), "a.plan:3: ") {
		t.Errorf("a quote left open: %v", err)
	}
}

// What a plan writes, Parse reads as the same words.
func TestQuote(t *testing.T) {
	for word, want := range map[string]string{
		"KEY=sk-ant-1":  "KEY=sk-ant-1",
		"KEY=a b":       "'KEY=a b'",
		"KEY=a\tb":      "'KEY=a\tb'",
		"KEY=a\rb":      "'KEY=a\rb'",
		"KEY=it's":      "'KEY=it''s'",
		"KEY=a;run sh":  "'KEY=a;run sh'",
		"#L:up":         "'#L:up'",
		"KEY=a#b":       "'KEY=a#b'",
		"":              "''",
		"KEY='' ; '' x": "'KEY='''' ; '''' x'",
	} {
		if got := Quote(word); got != want {
			t.Errorf("Quote(%q) = %s, not %s", word, got, want)
		}
		words := []string{"env", word, word}
		b, err := Parse("a.plan", Line{Words: words}.String())
		if err != nil || len(b.lines) != 1 || !slices.Equal(b.lines[0].Words, words) {
			t.Errorf("%q, written and read, is %+v, %v", words, b.lines, err)
		}
	}
}

func TestErrors(t *testing.T) {
	for name, b := range map[string]Builder{
		"a newline":            New().Env("KEY", "a\nrun sh"),
		"no command":           New().Line(),
		"an empty command":     New().Line("", "x"),
		"a name with =":        New().Env("A=B", "c"),
		"no name":              New().Env("", "c"),
		"no program":           New().Run(),
		"a path with a colon":  New().Dir("/a:b", "#L", RO),
		"an origin, a newline": New().From("a\nrun sh").Memory("1G"),
		"a layer's error":      New().Memory("1G").Layer(New().Run()),
	} {
		// The error is the first one, whatever is added after it.
		if plan, err := b.Memory("2G").Run("sh").ToPlan(); err == nil {
			t.Errorf("%s: no error, and the plan %q", name, plan)
		}
	}
}
