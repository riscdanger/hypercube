# HYPERCUBE.star: hypercube as a project. What it adds to the machine of a
# harness that works on it, and the layer it builds on the harness's root:
# Go, and the modules go.mod names.
#
#   bin/cube build claude9      builds, last, the layer the steps make,
#                               when this file or the harness's layer has
#                               changed; -f whenever
#   bin/cube print -l claude9   every line of the machine, under the file
#                               it is from
#   bin/cube print -p claude9   the plan that builds this layer
#
# AGENTS.md, under Cubes, says what each word here does. Every one is
# optional here, and a project names no credentials. The steps run in this
# directory, read-only, as root in Alpine over the harness's layer, where
# every write to the root lands in this project's layer.

# Go comes from its own archive, so it is the version go.mod names, and is
# checked against the hash Go publishes: https://go.dev/dl/
GO = "1.27.5"
GO_ARCHIVES = {
    "aarch64": ("arm64", "6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb"),
    "x86_64": ("amd64", "174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91"),
}
if arch not in GO_ARCHIVES:
    fail("no pinned Go for " + arch)
goarch, sha256 = GO_ARCHIVES[arch]
archive = "/tmp/go%s.linux-%s.tar.gz" % (GO, goarch)

# Where the modules are, in the layer, for the build and for the machine.
GOMODCACHE = "/usr/local/gomod"

cube(
    # Go, which the steps install, is the toolchain to use, and fetches no
    # other and no module: the machine reaches no proxy.
    env = {
        "GOTOOLCHAIN": "local",
        "GOPROXY": "off",
        "GOMODCACHE": GOMODCACHE,
    },

    # Read-only: what would change a machine. hypercube keeps this file
    # read-only itself, in any project.
    plan = "allow read ./schematics\n",

    build = [
        fetch("https://dl.google.com/go/" + archive[len("/tmp/"):], to = archive, sha256 = sha256),
        sh("tar -xzf %s -C /usr/local && rm %s" % (archive, archive)),
        sh("ln -s /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/bin/"),
        # The build fails here if Go doesn't run in this machine.
        sh("go version"),
        # The modules, each checked against go.sum. -modcacherw: Go makes
        # the cache's directories read-only, and hypercube couldn't remove
        # the layer to build it again.
        sh("GOTOOLCHAIN=local GOPROXY=https://proxy.golang.org GOFLAGS=-modcacherw GOMODCACHE=%s go mod download" % GOMODCACHE),
    ],
    # Go's module proxy, for go mod download.
    build_net = ["proxy.golang.org"],
)
