# ds9: the h9 machine DSH's execution-host daemon runs in.
#
# DSH itself stays on the host. This machine runs only the daemon its tools
# use. The DSH bundle stages the matching daemon at /home/cube, this project's
# .hypercube/ds9/home, and starts the machine through hypercube.
#
#   bin/cube assemble ds9
#   bin/cube print -l ds9
#   bin/cube login ds9 forge   keep the Forgejo token on the host
#
# The machine has no network of its own beyond its forge route, which adds
# quorum.dev for Go's module metadata. A project's cube adds further hosts.

hyper9(
    run = ["node", "/home/cube/dsh-daemon.js", "serve", "--stdio", "--ripgrep", "/usr/bin/rg"],

    routes = [forgejo("https://git.assembly.forum", private = ["quorum.dev"])],  # TEMP: private projects

    build = [
        # Node 24 for the daemon; bash and git for the tools the agent runs;
        # ripgrep for glob and grep; CA certificates for HTTPS.
        apk("bash", "git", "nodejs", "ripgrep", "ca-certificates"),
        # The build fails here if Node or ripgrep didn't arrive.
        sh("node --version && rg --version"),
    ],
)
