# claude9: the h9 machine Claude Code runs in, and how it is installed.
#
#   bin/cube build claude9      build its Linux root, in ~/.hypercube/vm/
#   bin/cube run claude9        start it on the working directory
#   bin/cube print -l claude9   every line of its plan, hypercube's too
#
# AGENTS.md, under Cubes, says what each word here does.

cube(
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

    # An API key stays on the host. With ANTHROPIC_API_KEY set there,
    # Claude Code's requests go to MANIFOLD, the gateway beside the
    # machine, which sends them to Claude's API with the key in place of
    # the word the machine has for one. With none set, there is no route
    # and no such variable: the machine is as it is without this.
    routes = [
        route(
            "anthropic",
            "https://api.anthropic.com",
            headers = {"x-api-key": credential("ANTHROPIC_API_KEY")},
            env = {"ANTHROPIC_BASE_URL": "{url}", "ANTHROPIC_API_KEY": "manifold"},
        ),
    ],

    # Without a key, use /login in the machine; the login is kept in the
    # project's .hypercube/claude9/home, for that project alone. `claude
    # setup-token` makes a token for CLAUDE_CODE_OAUTH_TOKEN, which every
    # project's machine gets: Claude Code reads it itself, so it is the
    # machine's to hold.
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
