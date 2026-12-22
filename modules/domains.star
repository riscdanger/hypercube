# domains.star: the hosts of a kind, by a name, for a cube's net.
#
#   load("domains.star", "CODE_HOSTING")
#   cube(net = CODE_HOSTING)
#   cube(net = DOCKER + REGISTRIES)
#
# A name is that host's HTTPS port. "*.example.com" is every name under
# example.com, of one label or more, and not example.com itself. A word
# with a '!' is h9's own pattern, as "tcp!example.com!80" is.
#
# A module brings its own: git() the hosts code is on, go() Go's. A cube
# adds another list as its net, and a list is no more than its names: a
# host reached is one the machine can send what it reads to.

# Claude's API and sign-in, which claude9 reaches.
CLAUDE = [
    "api.anthropic.com",
    "claude.ai",
    "platform.claude.com",
]

# Where code is hosted, which git() reaches.
CODE_HOSTING = [
    "github.com",
    "*.github.com",
    "*.githubusercontent.com",
    "gitlab.com",
    "*.gitlab.com",
    "bitbucket.org",
    "sourceforge.net",
    "launchpad.net",
]

# Docker's registry, and what serves its images. dhi.io is on HTTP too.
DOCKER = [
    "docker.io",
    "*.docker.io",
    "docker.com",
    "*.docker.com",
    "production.cloudflare.docker.com",
    "*.production.cloudflare.docker.com",
    "production.cloudfront.docker.com",
    "*.production.cloudfront.docker.com",
    "docker-images-prod.6aa30f8b08e16409b46e0173d6de2f56.r2.cloudflarestorage.com",
    "dhi.io",
    "tcp!dhi.io!80",
]

# The other registries of containers. The last has no name of its own: it
# is, as far as can be told, what serves public.ecr.aws's images.
REGISTRIES = [
    "ghcr.io",
    "gcr.io",
    "*.gcr.io",
    "mcr.microsoft.com",
    "*.data.mcr.microsoft.com",
    "quay.io",
    "registry.k8s.io",
    "k8s.io",
    "public.ecr.aws",
    "d2glxqk2uabbnd.cloudfront.net",
]

# Go's: its site, its proxy, its checksum database, its documentation,
# and goproxy.io, a proxy that is not Go's own. go() reaches them.
GO = [
    "golang.org",
    "proxy.golang.org",
    "sum.golang.org",
    "pkg.go.dev",
    "goproxy.io",
]
