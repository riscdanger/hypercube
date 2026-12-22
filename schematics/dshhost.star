# dshhost: the h9 machine DSH's execution-host daemon runs in.
#
# DSH itself stays on the host. This machine runs only the daemon its tools
# use. The DSH bundle stages the matching daemon at /root, this project's
# .hypercube/dshhost/home, and starts the machine through hypercube.
#
#   bin/cube build dshhost
#   bin/cube print -l dshhost
#   bin/cube login dshhost forge   keep the Forgejo token on the host
#
# The machine has no network of its own beyond its forge route, which adds
# quorum.dev for Go's module metadata. A project's cube adds further hosts.

cube(
    run = ["node", "/root/dsh-daemon.js", "serve", "--stdio", "--ripgrep", "/usr/bin/rg"],

    # A Forgejo token stays on the host. Git in this machine reaches the
    # forge through MANIFOLD, and a layer build does too, so a private Go
    # module can be fetched through git during a build or a run.
    routes = [
        route(
            "forge",
            "https://git.assembly.forum",
            build = True,
            net = ["quorum.dev"],
            swap = {"authorization": secret(
                "forge",
                prefix = "Bearer ",
                login = "Make a Forgejo token with read access to the private repositories.",
            )},
            env = {
                "GOPRIVATE": "quorum.dev",
                "GIT_CONFIG_PARAMETERS": "'url.{url}/.insteadOf'='https://git.assembly.forum/' 'http.{url}/.extraHeader'='Authorization: Bearer {token}'",
            },
        ),
    ],

    build = [
        # Node 24 for the daemon; bash and git for the tools the agent runs;
        # ripgrep for glob and grep; CA certificates for HTTPS.
        apk("bash", "git", "nodejs", "ripgrep", "ca-certificates"),
        # The build fails here if Node or ripgrep didn't arrive.
        sh("node --version && rg --version"),
    ],
)
