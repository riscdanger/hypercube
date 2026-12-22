# docker.star: the hosts containers' images come from, for a cube's net.
#
#   load("docker.star", "DOCKER_HOSTS", "REGISTRY_HOSTS")
#   hyper9(net = DOCKER_HOSTS + REGISTRY_HOSTS)
#
# These are the hosts alone: no module installs a program that pulls an
# image yet, so no layer brings them, and a cube that wants them says so.
# A name is that host's HTTPS port, "*.example.com" every name under
# example.com, of one label or more, and a word with a '!' h9's own
# pattern.

# Docker's registry, and what serves its images. dhi.io is on HTTP too.
DOCKER_HOSTS = [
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
REGISTRY_HOSTS = [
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
