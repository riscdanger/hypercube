# HYPERCUBE.star: hypercube as a project. What it adds to the machine of a
# harness that works on it, and the layer it builds on the harness's root:
# git, committing as the host's git user, and Go, the version go.mod names,
# with the modules go.mod names and what bin/test runs, goimports and
# staticcheck, so that bin/fmt and bin/test run in the machine. Each brings
# the hosts of its kind: where code is, and Go's.
#
#   bin/cube build claude9      builds, last, the layer the steps make,
#                               when they or the harness's layer have
#                               changed; -f whenever
#   bin/cube print -l claude9   every line of the machine, under the file
#                               it is from
#   bin/cube print -p claude9   the plan that builds this layer
#
# AGENTS.md, under Cubes, says what each word here does, and modules/ what
# each module's function does.

load("git.star", "git")
load("go.star", "go")

cube(
    layers = [git(), go("1.27.5", tools = [
        "golang.org/x/tools/cmd/goimports@latest",
        "honnef.co/go/tools/cmd/staticcheck@latest",
    ])],
)
