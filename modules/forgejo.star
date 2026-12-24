# forgejo.star: a Forgejo Git host for private repositories and the Go
# modules among them, through MANIFOLD, with a token kept in gopass.
#
#   hyper9(routes = [forgejo("https://git.example.com", private = ["go.example.com"])])
#
# Use it in a schematic whose repositories are private; public schematics do
# not include it. The helper owns the route's secret, named by name, so
# `hypercube login <schematic> NAME` keeps its token. Only a schematic can
# include the route; a project's cube cannot name the secret.
#
# private are the Go module path prefixes fetched directly, not through a
# public proxy: they become GOPRIVATE and hosts the machine and its builds
# reach. server is the Forgejo HTTPS URL; name is the route and secret name
# ("forge" by default); build makes the route available to layer builds.
def forgejo(server, private = [], name = "forge", build = True):
    base = server[:-1] if server.endswith("/") else server
    env = {
        "GIT_CONFIG_PARAMETERS": "'url.{url}/.insteadOf'='" + base + "/' 'http.{url}/.extraHeader'='Authorization: Bearer {token}'",
    }
    if private:
        env["GOPRIVATE"] = ",".join(private)
    return route(
        name,
        base,
        build = build,
        net = private,
        swap = {"authorization": secret(
            name,
            prefix = "Bearer ",
            login = "Make a Forgejo token for " + base + " with read access to the private repositories.",
        )},
        env = env,
    )
