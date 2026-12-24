# pi9: the h9 machine Pi's agents' tools run in, and how its root is built.
#
#   bin/cube assemble pi9       build its Linux root, in ~/.hypercube/vm/pi9
#   bin/cube run pi9 sh      a shell in it, on the working directory
#   bin/cube print -l pi9    every line of its plan
#   bin/cube login pi9 forge   keep the Forgejo token on the host
#
# The Pi Roam plugin autonaut.hypercube starts this schematic with its own
# program in place of the run line: pi-env's daemon for Linux, staged at
# /home/cube/pi-env (this project's .hypercube/pi9/home), which the plugin's
# connection speaks to. The model, the session and Pi's keys stay on the
# host: the machine runs only the agents' tools, and the plan is their
# permission system. A project's own HYPER9.star adds to it: hosts
# through routes, tools and files through build steps.

hyper9(
    run = ["sh"],
    memory = "4G",
    git_identity = True,
    routes = [forgejo("https://git.assembly.forum", private = ["quorum.dev"])],  # TEMP: private projects
    build = [
        # bash for the shell agents' commands run in; git and ripgrep for
        # what they read a repository with; CA certificates for HTTPS.
        apk("bash", "git", "ripgrep", "ca-certificates"),
        # The build fails here if they didn't arrive.
        sh("bash --version && git --version && rg --version && ls /etc/ssl/certs >/dev/null"),
    ],
)
