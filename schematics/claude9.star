# claude9: the h9 machine Claude Code runs in, and how it is installed.
#
#   bin/cube build claude9      build its Linux root, in ~/.hypercube/vm/
#   bin/cube run claude9        start it on the working directory
#   bin/cube print -l claude9   every line of its plan, hypercube's too
#   bin/cube login claude9 claude  keep Claude's token on the host
#   bin/cube login claude9 forge   keep the Forgejo token on the host
#
# AGENTS.md, under Cubes, says what each word here does.

load("forgejo.star", "forgejo")

hyper9(
    run = ["claude"],
    memory = "4G",

    # Claude's API and sign-in. The machine reaches no other host, but
    # what a project's cube adds.
    net = [
        "api.anthropic.com",
        "claude.ai",
        "platform.claude.com",
    ],
    env = {"DISABLE_AUTOUPDATER": "1"},

    # A login stays on the host. `hypercube login claude9 claude` keeps a
    # subscription's token in gopass, once, for every project. With one
    # there, the machine has a token in its place, manifold:claude:USER,
    # which says which secret and is none, and Claude Code's requests go to
    # MANIFOLD, the gateway beside the machine, which sends them to
    # Claude's API with the secret where the token was. With none kept,
    # there is no route and no such variable: the machine is as it is
    # without this.
    #
    # An API key stays there too: with ANTHROPIC_API_KEY set on the host,
    # the gateway sends the key in place of the word the machine has for
    # one. Its route is the later, so that with both Claude Code, which
    # sends a key before a token, finds the route that has the key.
    routes = [
        route(
            "claude",
            "https://api.anthropic.com",
            swap = {"authorization": secret(
                "claude",
                prefix = "Bearer ",
                login = "`claude setup-token` makes one, good for a year: paste the token it prints.",
            )},
            env = {"ANTHROPIC_BASE_URL": "{url}", "CLAUDE_CODE_OAUTH_TOKEN": "{token}"},
        ),
        route(
            "anthropic",
            "https://api.anthropic.com",
            headers = {"x-api-key": credential("ANTHROPIC_API_KEY")},
            env = {"ANTHROPIC_BASE_URL": "{url}", "ANTHROPIC_API_KEY": "manifold"},
        ),
        forgejo("https://git.assembly.forum", private = ["quorum.dev"]),  # TEMP: private projects
    ],

    # With neither, use /login in the machine; the login is kept in the
    # project's .hypercube/claude9/home, for that project alone. A token in
    # the host's CLAUDE_CODE_OAUTH_TOKEN is the machine's to hold, in every
    # project, unless gopass keeps one: then the machine has the token that
    # stands for that.
    credentials = ["CLAUDE_CODE_OAUTH_TOKEN"],

    # Claude Code comes from its apk repository, as its setup guide has it:
    # https://code.claude.com/docs/en/setup#install-with-linux-package-managers
    build = [
        # The repository's signing key, by the hash the guide gives.
        fetch(
            "https://downloads.claude.ai/keys/claude-code.rsa.pub",
            to = "/etc/apk/keys/claude-code.rsa.pub",
            sha256 = "395759c1f7449ef4cdef305a42e820f3c766d6090d142634ebdb049f113168b6",
        ),
        # The stable channel: `bin/cube build -f claude9` installs its
        # newest. bash is the shell Claude Code runs its commands in, and
        # git what it reads a repository with.
        apk(
            "bash", "git", "claude-code",
            repositories = ["https://downloads.claude.ai/claude-code/apk/stable"],
        ),
        # The build fails here if Claude Code doesn't run in this machine.
        sh("claude --version"),
    ],
)
