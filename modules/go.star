# go.star: Go, in a layer of a harness's machine, and the modules a
# project's go.mod names.
#
#   load("go.star", "go")
#   cube(layers = [go("1.27.5")])
#
# Go comes from its own archive, checked against the hash Go publishes:
# https://go.dev/dl/. RELEASES pins the versions this module knows; for
# another, give its hashes: go("1.28.0", sha256 = {"aarch64": ..., ...}).
#
# In the machine, Go is the toolchain to use, and fetches no other and no
# module: the machine reaches no proxy. The modules are in the layer,
# downloaded when it is built, each checked against go.sum: after a change
# to go.mod, build the layer again with -f.

RELEASES = {
    "1.27.5": {
        "aarch64": "6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb",
        "x86_64": "174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91",
    },
}

# Go's names for Alpine's architectures.
GOARCH = {"aarch64": "arm64", "x86_64": "amd64"}

# Where the modules are, in the layer, for the build and for the machine.
GOMODCACHE = "/usr/local/gomod"

def go(version, sha256 = None, modules = True):
    """Go of the version given and, with modules, the modules go.mod names."""
    sums = sha256 if sha256 != None else RELEASES.get(version)
    if sums == None:
        fail("go.star pins no hashes for Go %s: give them, go(%r, sha256 = {...}), from https://go.dev/dl/" % (version, version))
    if arch not in sums or arch not in GOARCH:
        fail("no hash of Go %s for %s" % (version, arch))
    archive = "go%s.linux-%s.tar.gz" % (version, GOARCH[arch])
    steps = [
        fetch("https://dl.google.com/go/" + archive, to = "/tmp/" + archive, sha256 = sums[arch]),
        sh("tar -xzf /tmp/%s -C /usr/local && rm /tmp/%s" % (archive, archive)),
        sh("ln -s /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/bin/"),
        # The build fails here if Go doesn't run in this machine.
        sh("go version"),
    ]
    if modules:
        # In the project, when it has a go.mod. -modcacherw: Go makes the
        # cache's directories read-only, and hypercube couldn't remove the
        # layer to build it again.
        steps.append(sh(
            "[ ! -f go.mod ] || GOTOOLCHAIN=local GOPROXY=https://proxy.golang.org " +
            "GOFLAGS=-modcacherw GOMODCACHE=%s go mod download" % GOMODCACHE,
        ))
    return layer(
        env = {
            "GOTOOLCHAIN": "local",
            "GOPROXY": "off",
            "GOMODCACHE": GOMODCACHE,
        },
        build = steps,
        build_net = ["proxy.golang.org"] if modules else [],
    )
