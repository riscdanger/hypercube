# go.star: Go, in a layer of a harness's machine, the modules a project's
# go.mod names, Go's programs a project works with, and the hosts Go
# reaches.
#
#   hyper9(layers = [go("1.27.5")])
#   hyper9(layers = [go("1.27.5", tools = ["golang.org/x/tools/cmd/goimports@latest"])])
#   hyper9(layers = [go("1.27.5", net = [])])
#
# Go comes from its own archive, checked against the hash Go publishes:
# https://go.dev/dl/. RELEASES pins the versions this module knows; for
# another, give its hashes: go("1.28.0", sha256 = {"aarch64": ..., ...}).
#
# In the machine, Go is the toolchain to use, and fetches no other. The
# modules are in the layer, downloaded when it is built: every module of
# go.mod's graph, those the tests of its modules import among them, which
# go mod tidy reads. A module the layer lacks, Go fetches through
# MANIFOLD, the gateway on the host: GOPROXY is the route to Go's proxy,
# and GOSUMDB the route to its checksum database, which Go checks the
# module against. It is the machine's for that run, in memory: after a
# change to go.mod, build the layer again with -f.
#
# The machine reaches Go's hosts too, GO_HOSTS: its site and its
# documentation, and the proxy and the database by their own names. net
# is other hosts in their place, and with [] go adds none.
#
# A build keeps the modules it downloads in cache("gomod"), for every
# project's next build, and puts them in the layer from there, with the
# cache as its proxy: Go checks each as it takes it against go.sum, or
# against Go's checksum database where go.sum has none, so a module
# another project's build left there that doesn't match fails the build.
# The archive is kept in fetch()'s cache.
#
# go mod download all writes go.sum the hashes it lacks, those of the
# modules no package of the project imports, and a build has the project
# read-only: Go reads and writes a copy of go.mod and of go.sum instead,
# which ends with the build. The project's go.sum is as it was.
#
# A tool, a package and its version, is installed in /usr/local/bin with
# go install, from the cache where it has the modules and else from the
# proxy, each module checked against the checksum database, and the
# modules are kept in the cache. Its build is no part of the layer.

# Go's hosts: its site, its proxy, its checksum database, its
# documentation, and goproxy.io, a proxy that is not Go's own.
GO_HOSTS = [
    "golang.org",
    "proxy.golang.org",
    "sum.golang.org",
    "pkg.go.dev",
    "goproxy.io",
]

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
# Registered when go() is called, so loading the module names no cache.
def _shared():
    return cache("gomod")

# Go's checksum database, by its name alone: Go takes it from a proxy that
# serves it, and else from the database itself, so the build reaches both.
# An address here is the only one Go asks, and the proxy's answers 404,
# which fails every module go.sum has no hash of.
SUMDB = "sum.golang.org"

# The copies of the project's go.mod and go.sum that go mod download reads
# and writes: -modfile names the first, and Go finds the second beside it.
MODFILE = "/tmp/project.mod"
MODSUM = "/tmp/project.sum"

# Where a tool's modules and build are while it is installed: in the
# build's root, which the layer takes, until they are removed.
TOOLS_MODCACHE = "/tmp/gotools"
TOOLS_BUILD = "/tmp/gotools-build"

# What a tool's name can't hold: it is a word of a shell's line.
UNSAFE = " \t\n'\"$`;&|<>()\\*?[]{}!#~"

def _tool(tool):
    """The line of shell that installs tool, a package@version."""
    if "@" not in tool:
        fail("go.star: tool %r has no @version: a tool is a package and its version" % tool)
    for c in tool.elems():
        if c in UNSAFE:
            fail("go.star: tool %r holds %r" % (tool, c))
    return (
        "GOTOOLCHAIN=local GOFLAGS=-modcacherw CGO_ENABLED=0 GOBIN=/usr/local/bin " +
        "GOMODCACHE=%s GOCACHE=%s " % (TOOLS_MODCACHE, TOOLS_BUILD) +
        "GOPROXY=file://%s/cache/download,https://proxy.golang.org GOSUMDB=%s " % (_shared(), SUMDB) +
        "go install " + tool
    )

def go(version, sha256 = None, modules = True, tools = [], net = GO_HOSTS):
    """Go of the version given; with modules, the modules go.mod names; the
    tools, each a package@version, in /usr/local/bin; and net, the hosts
    the machine reaches."""
    shared = _shared() if modules or tools else ""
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
        # -modfile: the hashes go.sum lacks go in the copy, which the
        # first download checks against the checksum database, and the
        # second checks the cache's modules against.
        env = "GOTOOLCHAIN=local GOFLAGS=-modcacherw GOSUMDB=%s " % SUMDB
        download = "go mod download -modfile=%s all" % MODFILE
        steps.append(sh("[ ! -f go.mod ] || cp go.mod %s" % MODFILE))
        steps.append(sh("[ ! -f go.sum ] || cp go.sum %s" % MODSUM))
        steps.append(sh(
            "[ ! -f go.mod ] || " + env +
            "GOPROXY=https://proxy.golang.org GOMODCACHE=%s " % shared + download,
        ))
        steps.append(sh(
            "[ ! -f go.mod ] || " + env +
            "GOPROXY=file://%s/cache/download GOMODCACHE=%s " % (shared, GOMODCACHE) + download,
        ))
        steps.append(sh("rm -f %s %s" % (MODFILE, MODSUM)))
    if tools:
        steps.extend([sh(_tool(t)) for t in tools])
        # The modules the tools took from the proxy, for the next build;
        # then neither they nor the tools' build is the layer's.
        steps.append(sh(
            "mkdir -p %s/cache/download && cp -R %s/cache/download/. %s/cache/download/ && rm -rf %s %s" %
            (shared, TOOLS_MODCACHE, shared, TOOLS_MODCACHE, TOOLS_BUILD),
        ))
    return layer(
        env = {
            "GOTOOLCHAIN": "local",
            "GOMODCACHE": GOMODCACHE,
        },
        net = net,
        # By name, the database's own key is the one Go checks it with.
        routes = [
            route("goproxy", "https://proxy.golang.org", env = {"GOPROXY": "{url}"}),
            route("gosumdb", "https://" + SUMDB, env = {"GOSUMDB": SUMDB + " {url}"}),
        ],
        build = steps,
        # Go's proxy redirects module downloads to its storage host.
        build_net = ["proxy.golang.org", "sum.golang.org", "storage.googleapis.com"] if modules or tools else [],
    )
