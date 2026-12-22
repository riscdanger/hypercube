# git.star: git, in a layer of a harness's machine, who commits with it,
# and the hosts it reaches.
#
#   load("git.star", "git")
#   hyper9(layers = [git()])
#   hyper9(layers = [git(name = "Build Bot", email = "bot@example.com")])
#   hyper9(layers = [git(net = [])])
#
# With no name or email, the machine gets the host's, as git on the host
# has them for the project: hypercube reads user.name and user.email when
# it starts the machine, so they are in no file, and a project's file
# names no one's email. Either way, git in the machine reads them from
# GIT_AUTHOR_NAME, GIT_AUTHOR_EMAIL, GIT_COMMITTER_NAME and
# GIT_COMMITTER_EMAIL.
#
# The machine reaches the hosts code is on, GIT_HOSTS, by HTTPS: to clone
# and to fetch what is public there. It has no key and no token of the
# host's, so it pushes nowhere that asks for one. net is other hosts in
# their place, and with [] git adds none.

# Where code is hosted. A name is that host's HTTPS port, and
# "*.example.com" every name under example.com, of one label or more.
GIT_HOSTS = [
    "github.com",
    "*.github.com",
    "*.githubusercontent.com",
    "gitlab.com",
    "*.gitlab.com",
    "bitbucket.org",
    "sourceforge.net",
    "launchpad.net",
]

def git(name = None, email = None, net = GIT_HOSTS):
    """git, committing as name and email, or else as the host's git user,
    and reaching net, the hosts code is on."""
    env = {}
    if name:
        env["GIT_AUTHOR_NAME"] = name
        env["GIT_COMMITTER_NAME"] = name
    if email:
        env["GIT_AUTHOR_EMAIL"] = email
        env["GIT_COMMITTER_EMAIL"] = email
    return layer(
        env = env,
        net = net,
        build = [apk("git")],
        git_identity = not (name and email),
    )
