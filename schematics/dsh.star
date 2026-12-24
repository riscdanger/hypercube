# dsh: the h9 machine DSH's execution-host daemon runs in.
#
# DSH itself stays on the host. This machine runs only the daemon its tools
# use. The DSH bundle stages the matching daemon at /home/cube, this project's
# .h9/dsh/home, and starts the machine through hypercube.
#
#   bin/cube dsh assemble
#   bin/cube dsh print -l
#
# The machine has no network of its own. A project's cube adds hosts.

hyper9(
    run = ["node", "/home/cube/dsh-daemon.js", "serve", "--stdio", "--ripgrep", "/usr/bin/rg"],

    build = [
        # Node 24 for the daemon; bash and git for the tools the agent runs;
        # ripgrep for glob and grep; CA certificates for HTTPS.
        apk("bash", "git", "nodejs", "ripgrep", "ca-certificates"),
        # The build fails here if Node or ripgrep didn't arrive.
        sh("node --version && rg --version"),
    ],
)
