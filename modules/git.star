# git.star: git, in a layer of a harness's machine, and who commits with it.
#
#   load("git.star", "git")
#   cube(layers = [git()])
#   cube(layers = [git(name = "Build Bot", email = "bot@example.com")])
#
# With no name or email, the machine gets the host's, as git on the host
# has them for the project: hypercube reads user.name and user.email when
# it starts the machine, so they are in no file, and a project's file
# names no one's email. Either way, git in the machine reads them from
# GIT_AUTHOR_NAME, GIT_AUTHOR_EMAIL, GIT_COMMITTER_NAME and
# GIT_COMMITTER_EMAIL.

def git(name = None, email = None):
    """git, committing as name and email, or else as the host's git user."""
    env = {}
    if name:
        env["GIT_AUTHOR_NAME"] = name
        env["GIT_COMMITTER_NAME"] = name
    if email:
        env["GIT_AUTHOR_EMAIL"] = email
        env["GIT_COMMITTER_EMAIL"] = email
    return layer(
        env = env,
        build = [apk("git")],
        git_identity = not (name and email),
    )
