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
#
# A build keeps the modules it downloads in cache("gomod"), for every
# project's next build, and puts them in the layer from there, with the
# cache as its proxy: Go checks each against go.sum as it takes it, so a
# module another project's build left there that doesn't match fails the
# build. The archive is kept in fetch()'s cache.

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

# Where the build keeps them for the next, as Go lays out its own cache.
SHARED = cache("gomod")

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
        # In the project, when it has a go.mod: what the cache lacks, from
        # the proxy, and then the layer's, from the cache alone.
        # -modcacherw: Go makes a cache's directories read-only, and
        # neither the layer nor the cache could be removed.
        env = "GOTOOLCHAIN=local GOFLAGS=-modcacherw "
        steps.append(sh(
            "[ ! -f go.mod ] || " + env +
            "GOPROXY=https://proxy.golang.org GOMODCACHE=%s go mod download" % SHARED,
        ))
        steps.append(sh(
            "[ ! -f go.mod ] || " + env +
            "GOPROXY=file://%s/cache/download GOSUMDB=off GOMODCACHE=%s go mod download" % (SHARED, GOMODCACHE),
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
