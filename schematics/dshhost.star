# dshhost: the h9 machine DSH's execution-host daemon runs in.
#
# DSH itself stays on the host. This machine runs only the daemon its tools
# use. The DSH bundle stages the matching daemon at /root, this project's
# .hypercube/dshhost/home, and starts the machine through hypercube.
#
#   bin/cube build dshhost
#   bin/cube print -l dshhost
#
# The machine has no network of its own. A project's cube adds the hosts
# its tools need.

cube(
    run = ["node", "/root/dsh-daemon.js", "serve", "--stdio", "--ripgrep", "/usr/bin/rg"],

    build = [
        # Node 24 for the daemon; bash and git for the tools the agent runs;
        # ripgrep for glob and grep; CA certificates for HTTPS.
        apk("bash", "git", "nodejs", "ripgrep", "ca-certificates"),
        # The build fails here if Node or ripgrep didn't arrive.
        sh("node --version && rg --version"),
    ],
)
