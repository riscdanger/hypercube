# hypercube

A sample repository: coding harnesses running inside [h9](https://github.com/progrium/hyper9) machines, one machine to a harness, on the project it is run in.
Claude Code is the first.
A schematic, a `.star` file of `schematics/`, is a harness's machine: it says what the harness needs, and hypercube makes two h9 plans from it.
Its name is the file's: `claude` is `schematics/claude.star`.
One is the machine the harness runs in: its Linux root, the files it reaches, its network, and what it runs.
The other is the machine that installs the harness in that root.
A project is the directory hypercube is run in, the one a machine works on.
Its own `HYPER9.star`, when it has one, is a cube too: what it says goes on top of the schematic's machine, and its `build` steps build a layer of its own over the harness's.
This repository is a project too: its `HYPER9.star` gives a harness's machine Go.
The Go package beside them, with its program in `cmd/hypercube`, builds the roots, puts the plans together, and starts h9 on them.
Package `manifold` is MANIFOLD, the gateway on the host that a machine reaches the hosts of its routes through, and that adds a credential there, outside the machine.

## Commands

A command is for a schematic, which is named first: `bin/cube SCHEMATIC COMMAND`.

- `bin/cube claude assemble` builds the machine's Linux root.
  First Alpine's minirootfs, checked against a pinned hash, and the schematic's layer, which its `build` steps install the harness in, inside h9: for claude that is Claude Code, from its apk repository.
  Both are in `~/.h9/cube/vm/`, for every project, where no machine reaches them.
  Then the project's layer, which the `build` steps of the project's `HYPER9.star` make, in the project's `.h9/`: for this repository that is git, Go and the modules `go.mod` names, and `goimports` and `staticcheck`.
  A project's layer is built again when its steps have changed, a module's among them, or the harness's layer has been built again. A comment in `HYPER9.star` changes nothing.
  `-f` builds the layers again, which is how the harness is upgraded, and what to do after a change to a script a step runs.
  A layer's build writes the full generated build plan it ran to `build.plan` beside its stamp; an assemble writes the image record, `image.json` in the project's `.h9/NAME/`, with the Alpine pin and the harness and project plans' SHA-256 digests.
  A build keeps its downloads in `~/.h9/cube/cache/`, for every project's next: a file `fetch` names, by its hash, Alpine's packages, and Go's modules. A build again downloads what has changed alone.
  Before a build, `go` on the host's `$PATH` builds `cubetool` from `cmd/cubetool` for the machines' Linux, in `~/.h9/cube/vm/tools/`: a layer every build's root has, read-only, which runs the steps shell would say poorly.
- `bin/cube claude run` starts the schematic's machine on the working directory: h9 on the plan `schematics/claude.star` makes, with the project's lines, which runs `claude`.
  Arguments after `run` replace the plan's `run` line: `bin/cube claude run claude -p 'say hi'`, `bin/cube claude run sh`.
  `--net-listen PORT`, before any program, overrides the cube's port for this run: it sets `PORT` and enables h9 listeners. h9 cannot limit listeners to that port.
  `bin/cube claude shell` is that last: the machine, with a shell in the harness's place.
  It takes the same `--edit` and `--net-listen` flags.
  A machine with routes has MANIFOLD beside it, in the same program, from its start to its end.
  `--edit`, after `run` or `shell`, lets the machine change what the next one is made from: the project's `HYPER9.star`, `AGENTS.plan` and `build.plan`, and `schematics/` and `modules/` when hypercube's directory is in the project, as in this repository. Without it they are read-only, and where they aren't, the machine can't make them.
- `bin/cube claude print` prints the machine's plan with every default spelled out, and what h9 builds from it. `--edit` prints it as `run --edit` starts it.
  `--net-listen PORT` prints it as `run --net-listen PORT` starts it; it is not for `-b` or `-p`.
  `-l` prints its lines as h9 gets them, each run of them under the file it is from.
  `-b` prints the plan that builds the schematic's layer instead, and `-p` the plan that builds the project's layer.
- `bin/cube claude login claude` keeps Claude's subscription token on the host, which `claude setup-token` prints
  It asks for the secret, shows none of it, and writes it to gopass as `manifold/claude/USER`, with the URL it is for.
  Every project's claude then has a token in its place, `manifold:claude:USER`, and needs no login of its own: see MANIFOLD.
  USER is `$MANIFOLD_USER`, else `$USER`.
  A schematic with more than one secret needs the secret's name after `login`.
- `bin/cube` is hypercube, built when its sources have changed.
  It works from any directory, builds the program as `~/.h9/cube/bin/hypercube`, and exits with the machine's own status.
- `bin/build hypercube` builds the program next to h9: beside `$H9`, else beside h9 on `$PATH`. `bin/build hypercube PATH` builds it at PATH.
- `SCHEMATIC=claude bin/build hypercube ~/bin/claude9` builds a binary for one schematic: every argument is that machine's, as `claude9`, `claude9 sh`, and `claude9 --edit` when `--edit` is first. The schematic is compiled in, so the filename is free; the built ones are `claude9`, `ds9` for `dsh`, and `pi9`.
- In another directory, the program is the same commands for that directory: `hypercube claude run`.
  Build the one you link to with `bin/build hypercube ~/.h9/cube/bin/hypercube`: a machine can write the whole project, `.h9/` among it, and reaches nothing of `~/.h9/cube`.
  It finds hypercube's directory by `$HYPERCUBE`, else by its own file, links followed.
- `bin/test` formats with `bin/fmt`, then runs `bin/cibuild`: staticcheck, every test, and vet.
  `bin/test ./plans` runs one package, `bin/test . -run TestPlanFiles` one test.
  The plan tests start real machines, so they skip without h9 or without a Linux root: `$H9_LINUX`, an unpacked root with a shell, else the built `~/.h9/cube/vm/alpine`.
- `bin/fmt` runs `go mod tidy` and `goimports` on named paths, since `.h9/` holds the sources of Go and of modules once this project's layer is built.
- h9 is `$H9`, else `h9` on `$PATH`.
- `$HYPERCUBE_SCHEMATICS`, when set, names another directory of schematics to search; a schematic found there builds from that directory.
- gopass is `$GOPASS`, else `gopass` on `$PATH`. A host with neither keeps no secret, and its machines are as they are without one.

## Go API

`hypercube.Open(MachineOptions)` returns a `Machine` for a Go host: `Assemble` builds the roots, `Start` starts h9 with its console on pipes, `Plan` returns the h9 plan, and `GuestPath` maps a host path as the machine sees it.
`MachineOptions.Operator` is a trusted Starlark cube in place of the project's `HYPER9.star`, `AGENTS.plan` or `build.plan`, and `IgnoreProject` ignores the project's cubes.
An operator cube can set the machine's values and mounts, but no credentials and no build steps.

## Cubes

A schematic is a cube in [Starlark](https://github.com/google/starlark-go/blob/master/doc/spec.md), a small Python: variables, functions, loops and comprehensions, and no files, network, clock or environment.
It calls `hyper9` once, with arguments by name:

- `run`: the program and its arguments, which the call or one of its layers has to give.
- `net`: the hosts the machine reaches, `"example.com"` for its HTTPS port, `"*.example.com"` for every name under it, or an h9 pattern, `"tcp!example.com!22"`. With none, and no routes, listen or port, it has no network.
- `routes`: the hosts the machine reaches through MANIFOLD, each a `route(name, to, env = {}, headers = {}, swap = {})`: see MANIFOLD.
- `env`: a dict of variables.
- `memory`: `"4G"` unless it says otherwise.
- `pids`: the most processes, or h9's own when omitted or 0.
- `cpus`: the vCPUs, or h9's own when omitted or 0.
- `listen`: `True` to let the machine listen, with no `PORT`; it sets `net enable`. With no `net`, it reaches every host.
- `port`: the port the machine's program listens on, 1 to 65535. It sets `PORT`, over an `env` of that name, and a credential of that name is not passed; it enables listeners. h9 cannot limit listening to that port, and the guest binds the host's port directly. The last layer to name one wins; a run's `--net-listen` overrides it. A port below 1024 may need privilege.
- `credentials`: the names of the host's variables the machine gets, when they are set.
- `plan`: lines of h9's plan language, for what the rest can't say. They go last, so they replace.
- `build`: the steps that install the harness, in order. Each is a shell of its own, and the first to fail ends the build.
  - `fetch(url, to, sha256)`: a file, checked against its hash, which `cubetool fetch` gets with Go's HTTP client.
  - `apk(*packages, repositories=[])`: Alpine's packages, or another repository's.
  - `sh(command)`: one line of shell, in `schematics/`. A longer script is a file beside the schematic's: `sh("sh ./claude.sh")`.
- `build_net`: hosts the build reaches beyond Alpine's and those `fetch` and `apk` name, which are allowed by themselves.
- `git_identity`: `True` to give the machine the host's git user, `user.name` and `user.email` as git on the host has them for the project, as `GIT_AUTHOR_*` and `GIT_COMMITTER_*`. hypercube reads them when it starts the machine, so no file holds them; a variable the plan sets already is left as it is.
- `readonly`: paths of the project the machine reads and can't change, or can't make where they aren't: `readonly = ["vendor", "LICENSE"]`. `--edit` leaves them read-only. A path is within the project, and none of `.env` or `.h9/`.
- `deny_read`: paths of the project the machine may not read, relative to the project: `deny_read = [".env", "secrets/keys"]`.
- `mounts`: host directories to mount, each a `mount(path, write = False)`. A path under the host's home is at its home-relative path under `/home/cube`; one outside stays at its own path and is read-only whatever `write` says. `write` makes a path under the home writable.
- `layers`: what modules' functions return, in order, under what the call itself says.

`cache(name)` is where a build keeps downloads of its kind for the next, `/srv/NAME` in every machine that builds a layer: `cache("gems")`.
A step finds the directory there: hypercube makes it on the host, in `~/.h9/cube/cache/`, before a build of a cube that names it, in a module it loads too.
Every project's builds share it, and no machine to work in reaches it, so a step checks what it takes from it: `fetch` by its hash, apk by its repository's signed index, and `go.star` by `go.sum`.
`fetch` keeps its files in `cache("fetch")`, and `apk` its packages in `cache("apk")`, reading the repository's index again each build.

`arch` is the machine's architecture as Alpine names it, `aarch64` or `x86_64`, for a hash or a URL that depends on it.
hypercube adds the rest, the same for every schematic: the root and its layers, `/home/cube`, the project at its host-home path under `/home/cube` (where the run program starts) and at `/mnt/term/cwd`, and the rules for `.h9/`, `.env` and `.git`.
A path under the host's home is at `/home/cube/...`; one outside stays at its own path, read-only. The host's home itself and paths that would overlap `/home` are refused.
`bin/cube NAME print -l` shows every line and what it is from.

A project's `HYPER9.star` calls `hyper9` with the same arguments, each of them optional, but `credentials`, which a project can't name, in a route's header either, nor a secret in a route's swap.
Its `run`, `memory`, `pids`, `cpus`, `listen`, `env`, `port` and `plan` go on top of the schematic's, its `net` adds hosts, its `routes` add routes, one of a schematic's name in its place, its `readonly` and `deny_read` paths add, and its `build` steps run in the project, read-only, over the harness's layer. With no steps, the project has no layer.

A schematic can be h9's plans themselves instead: a directory of `schematics/` with an `AGENTS.plan`, a `build.plan`, and `credentials`, the variables' names. A name is one or the other.
So can a project's lines: an `AGENTS.plan`, h9's lines on top of the schematic's, and a `build.plan`, the lines of the machine that builds its layer. A project has those or a `HYPER9.star`, never both.

## MANIFOLD

MANIFOLD is a gateway on the host, package `manifold`, which hypercube starts beside a machine that has routes, and beside a layer's build for the routes that name `build = True`, and ends with it.
A route is a name and one host: `route("goproxy", "https://proxy.golang.org", env = {"GOPROXY": "{url}"})`.
The machine reaches it at a URL of the host's loopback, `http://127.0.0.1:PORT/TOKEN/goproxy`, and a request there goes to the route's host over HTTPS, as the path and query that follow the route's name, and to no other host, whatever the request says.

- `to`: an `https://` URL, a host and, if any, the path every request's path follows.
  That path is a fence: a request with a `.` or a `..` in its path, however spelled, goes to no host.
- `build`: `True` makes the route available to the machines that build layers as well as to the machine; the default is `False`.
- `net`: hosts or h9 patterns the machine and its builds also reach when the route is made, besides the gateway's own port.
- `env`: the machine's variables that tell a program where the route is, `{url}` in a value being the route's URL. They go on top of the cubes' `env`.
  A variable a route sets is the route's: the machine gets no credential of that name beside it.
- `headers`: what the gateway sets on each request, in place of the machine's own of those names: a string, or `credential("NAME", prefix = "")`, the host's variable, read when the machine starts, after the prefix: `credential("TOKEN", prefix = "Bearer ")`.
  The credential is the gateway's: no line of a plan holds it, and the machine has no way to read it.
  Only a schematic names one, as with `credentials`, and a variable is one or the other.
  A route whose credential the host has none of is not made, and the machine gets none of its variables: claude without an API key is claude as it was.
- `swap`: the headers in which the gateway puts a secret where the machine sent its token: `{"authorization": secret("claude", prefix = "Bearer ")}`.
  `secret(name, prefix = "", login = "")` is one the host keeps in [gopass](https://www.gopass.pw), as the entry `manifold/NAME/USER`: the secret on its first line, and on a line after it `url:` and the URL it is for.
  The machine has the token `manifold:NAME:USER` in its place, `{token}` in a value of the route's `env`: a word that says which secret, and is none.
  A request with the token in that header, after the prefix, leaves with the secret there.
  Any other leaves as it came, a credential of the machine's own too, but one with a token of no secret of the route's, which goes to no host.
  The gateway looks nowhere else: a token in a body, a query or another header is a word, and stays one.
  A secret goes to the URL its entry names, or a path under it: with a route to any other host, the machine doesn't start, whatever schematic says so.
  An answer is the host's as it comes: a host that sends a secret back in one gives it to the machine.
  hypercube runs gopass and links none of it. `gopass ls` says whether an entry is there, decrypts nothing, and is all `print` runs. `gopass show` reads it, once, when a machine starts and before it has the terminal, so a passphrase is asked for there. `gopass insert` writes it, for `login`.
  A route whose secret gopass keeps none of is not made, as with a credential. Only a schematic can use a route with one, and a route has one.
  `login` is a line `hypercube login` prints: where the user gets a secret to paste.
  `manifold` is a folder of gopass's store, or a store of its own mounted there, with its own recipients and remote.
- The port is the system's to pick and the token is random, each for one run. The plan allows `tcp!127.0.0.1!PORT` and no other port of the loopback. The loopback is every program's on the host, a page in a browser among them, so a request without the token is not found.
  `print` shows `127.0.0.1:0` and `TOKEN` in their place.
- A route's host needs no `net` line: a machine of routes alone reaches the gateway and nothing else.
- The later route of a name is in place of the earlier, a project's of a schematic's.
- The gateway follows no redirect, keeps no log, and is no proxy: it refuses `CONNECT`. An answer that redirects to another host leads where the machine's `net` lets it.

claude keeps a login there: after `bin/cube claude login claude`, its route `claude` is Claude's API with the subscription's token as `Authorization: Bearer`, and the machine has `ANTHROPIC_BASE_URL`, the route, and `CLAUDE_CODE_OAUTH_TOKEN=manifold:claude:USER`, the token, in every project.
It keeps `ANTHROPIC_API_KEY` there too: its route `anthropic` is Claude's API with the key as `x-api-key`, and the machine has `ANTHROPIC_BASE_URL`, the route, and `ANTHROPIC_API_KEY=manifold`, a word for Claude Code to send in the key's place.
With both, Claude Code sends the key, and the key's route is the one it is told.
`go.star` has Go's proxy and checksum database as the routes `goproxy` and `gosumdb`.

## Modules

`git`, `go`, and `forgejo` are standard: they are compiled into hypercube, and every schematic and project file has their exports without a load, so it calls `git()`, `go(...)`, or `forgejo(...)` directly.
The other modules of `modules/` are compiled in too; any not compiled in is read from `modules/` at run time. A file loads a module by name: `load("docker.star", "DOCKER_HOSTS")`.
Changing a compiled-in module takes a rebuild.
It has what a file has but `hyper9`, and `layer(...)`, which takes what `hyper9` does, every argument optional, but `credentials`.
A module's function returns a `layer` for `hyper9(layers = [...])`: `hyper9(layers = [git(), go("1.27.5")])`.
It can also return a route for `hyper9(routes = [...])`, as `forgejo.star` does.
The layers' lines go in order, and the call's own last, so its `env`, `run`, `memory`, `port` and `plan` replace theirs; hosts and steps add up.
Each line is from the file that says it: `print -l` shows `modules/go.star` above Go's.
`load` takes a module by its name with no path: a compiled-in one first, then one from `modules/`. A module can load another.

- `go.star`: `go(version, sha256 = None, modules = True, tools = [], net = GO_HOSTS)`, Go from its archive, by the hashes `RELEASES` pins or those given by architecture; every module of `go.mod`'s graph, which `go mod tidy` reads: into `cache("gomod")` from Go's proxy, and into the layer from there, which Go checks against `go.sum`, or Go's checksum database where it has none; and `tools`, each a `package@version`, installed in `/usr/local/bin` with `go install`, every module checked against the checksum database.
  A build works on a copy of `go.mod` and `go.sum`: Go writes `go.sum` the hashes it lacks, and the project is read-only there.
  In the machine, a module the layer lacks comes through MANIFOLD, by the routes `goproxy` and `gosumdb`, checked against the database, and lasts that run. The machine reaches `net` too: `GO_HOSTS`, Go's site, proxy, checksum database and documentation.
- `git.star`: `git(name = None, email = None, net = GIT_HOSTS)`, git, committing as the name and email given, or else as the host's git user, and reaching `net` by HTTPS: `GIT_HOSTS`, the hosts code is on, GitHub, GitLab, Bitbucket, SourceForge and Launchpad. The machine has no key or token for them.
- `docker.star`: hosts alone, for a cube's `net`: `DOCKER_HOSTS`, Docker's registry, and `REGISTRY_HOSTS`, the other registries of containers. It is not standard, so load it to use them: `load("docker.star", "DOCKER_HOSTS", "REGISTRY_HOSTS")`, then `hyper9(net = DOCKER_HOSTS + REGISTRY_HOSTS)`. No module installs a program for them yet.
- `forgejo.star`: `forgejo(server, private = [], name = "forge", build = True)`: a route to a Forgejo server for private Git and Go modules, with its token in gopass as the secret `name`. `private` are the Go module hosts the machine and its builds reach directly. This is temporary while the projects are private: remove its route entry from a schematic when they are public.

A module has its own hosts: a list by a name of its own, `GO_HOSTS` in `go.star`, which is the default of its function's `net`, so that `net = []` brings none and `net = GO_HOSTS + [...]` more.
No file holds every module's: a module for another kind of work, `ruby.star`, brings what it reaches with it.

## Layout

- `schematics/claude.star`: Claude Code's machine, and its installation.
- `cube.go`: what a schematic or a project's `HYPER9.star` can say, and the plans made from it.
- `testdata/claude/`: claude's plans as they were by hand, for the test that reads and writes plans.
- `HYPER9.star`: hypercube as a project.
  What it adds to a harness's machine, and the steps that build its layer, from `modules/`: git, Go and the modules, and what `bin/test` runs.
- `manifold/`: package manifold, MANIFOLD: `manifold.New(routes...)`, `Listen`, `URL(name)`, `Close`. It is an `http.Handler` before it listens.
  A `Route` has `Swaps`, each a header, a `Token(words...)` and the secret that goes in its place.
- `plans/`: package plans, which builds h9 plans: `plans.New().Dir(...).NetAllow(...).Run(...).ToPlan()`.
  `Parse` reads a plan's text, `Layer` puts one plan's lines on another's, and each line keeps the file it is from.
- `cmd/hypercube/`: the program, which runs the root package's `Command`.
- `cmd/cubetool/`, `internal/tool/`: `cubetool`, which a machine that builds a layer runs for a step: `cubetool fetch -cache DIR URL TO SHA256`. A step that is more than a line of shell goes here, with its tests.
- `bin/`: the scripts under Commands.
- `cli.go`: the commands, with cobra.
- `machine.go`: how a machine's plan is put together, how MANIFOLD is started for its routes, and how h9 is started on it.
- `secrets.go`: the secrets a route swaps in: how gopass is asked whether it keeps one, and for it, and `login`, which has it keep one.
- `build.go`, `untar.go`: the Linux roots, built in `~/.h9/cube/vm/`.
- `modules/`: the Starlark modules compiled into hypercube; a module not compiled in is read from here at run time.
- `plan_test.go`: what the plans allow and refuse, checked in real machines: on a scratch copy of this repository, and on projects apart from it.
- `~/.h9/cube/vm/`, every project's: `alpine`, the base root every machine shares, and for each schematic its layer, `claude/layer`, with `claude/built`, made when a build ends well, and `claude/build.plan`, the full plan that built it. `tools`, the layer `cubetool` is in. `~/.h9/cube/cache/`, every build's downloads, one directory to a `cache(name)`, which the user can empty. `~/.h9/cube/empty/` is the empty tree a home is hung under in `#L`. `~/.h9/cube/bin/` holds the program `bin/cube` builds.
- `.h9/` (ignored by git) in a project, this one too, under each schematic's name: `home`, the machine's `/home/cube`; `project`, the project's layer; `project.built`, what that layer was built from; `build.plan`, the full plan that built it; and `image.json`, the image record.
  A `.h9/` hypercube makes ignores itself in git.

## Inside the machine

If you are the agent a schematic runs, this is where you are.

- The project is `/mnt/term/cwd`, and also its path under `/home/cube`, where the run program starts; your writes land on the host. A host directory the machine mounts is under `/home/cube` too, or, outside the home, at its own path read-only.
- Yours to read and write: the whole project, `.h9/` among it, but what follows.
  Read-only unless the operator started the machine with `--edit`: what the next machine is made from, `HYPER9.star`, `AGENTS.plan` and `build.plan`, and in this repository `schematics/` and `modules/`. To change one, say what and why, and the operator runs `--edit`.
  Read-only always: `.git/hooks` and `.git/config`, which git on the host runs and obeys; your schematic's layer of the project, `.h9/NAME/project`, and its stamp, `project.built`, which the next machine runs on and only a build makes; and the paths the cubes' `readonly` names, which `bin/cube NAME print -l` shows.
  What of those a project lacks, you can't make: in a directory that is no repository, `git init` is the operator's, on the host.
  `.env` is hidden, and so is what `.h9/` holds of every other schematic.
  The plan of the machine you are in is set when it starts: say what you need, or, in a machine started with `--edit`, change `HYPER9.star` for the next one, and tell the operator.
- The userland is Alpine: musl, BusyBox, `bash`, `git`, and what the project's layer adds. You are uid 0, which grants nothing outside the plan.
  In this repository the layer adds git and Go, the version `go.mod` names. It adds the modules `go.mod` names too, in `$GOMODCACHE`. Go fetches no other toolchain: `GOTOOLCHAIN=local`. A module the layer lacks, Go fetches through MANIFOLD and checks, `$GOPROXY` and `$GOSUMDB` being its routes: it is in memory, and lasts one run, so after a change to `go.mod` say so, and the operator builds the layer again. git commits as the operator's git user.
- `bin/fmt` and `bin/test` run here, with the `goimports` and `staticcheck` of the project's layer, and the modules `go mod tidy` reads. The plan tests skip, since a machine has no h9, and the rest run.
- `/home/cube`, your home, is the project's, and is kept between machines. Every other write to the root, and `/tmp`, is in memory and ends with the machine: what you install there lasts one run.
- The network reaches only the hosts the plan's `netallow` lines name. Any other name fails to resolve. A program can't listen unless the plan enables listeners: a cube's `port` or `listen` does, and h9 then lets it bind any host port; the allowlist still limits outbound connects.
  In this repository they are Claude's, the hosts code is on, GitHub among them, and Go's. git has no key or token for a host: it clones and fetches what is public.
  One line is a port of `127.0.0.1`: MANIFOLD, a gateway on the host, at the URLs your environment has, each a route to one host. The rest of the loopback is refused.
- The environment is the plans' `env` lines. Nothing comes from the host but the terminal's `TERM` and a credential.
  An API key is not among them: where `ANTHROPIC_API_KEY` is the word `manifold`, the gateway has the key, and adds it to what you send Claude's API.
  Nor is a login: where `CLAUDE_CODE_OAUTH_TOKEN` starts with `manifold:`, it is a token for one the host keeps, which the gateway puts in its place in what you send Claude's API. It is worth nothing anywhere else.
- What you make gets no more permission than the directory it is made in has: a directory made in one of mode 0700 is 0700, whatever mode you ask for and whatever the umask. `chmod` it after, when the mode matters.
- There is no inotify: a watch mode fails, so run the thing once.

## Rules

- The plan is the permission system. To give a harness's machine more in every project, edit the schematic; to give it more in one project, edit that project's `HYPER9.star`. Add a case to `plan_test.go` for what the line allows or refuses.
- A project's `HYPER9.star` or `AGENTS.plan` is as trusted as the schematic's: it can add any line, a mount of the host among them. Before a machine runs in a directory you didn't write, read `print -l`.
  A machine can't change those files without `--edit`, so after a run with it, read `git diff` and `print -l` before the next.
- A harness gets a machine of its own: a file of `schematics/`, and its layer in `~/.h9/cube/vm/` under the same name.
  hypercube hides from each machine what the project's `.h9/` holds of the others, and the plan tests run on every schematic.
- Put plans together with package plans, never by joining text: h9 runs the lines that mount a tree first and refuses one after a `bind`, and takes the last of the lines a plan has one of.
- A schematic's `plan` holds rules only for paths every project has: h9 refuses a rule that allows a path that isn't there.
  For the rest hypercube adds a line when it starts a machine (`guarded` in `machine.go`): read-only where the path is, and a `deny read` where it isn't, which also keeps the machine from making it.
- Check what h9 does with a test in `plan_test.go`, not by hand: h9 has no release and changes often, and a test can be run again on the next h9.
- What a build takes from a `cache(name)` is checked as it is taken, against a hash, a signature, or a lock file: another project's build can write the cache.
- No secret goes in a plan file or a schematic. hypercube passes the variables a schematic's `credentials` name, for claude `CLAUDE_CODE_OAUTH_TOKEN`, from the host's environment as lines of the plan h9 reads from a pipe, never as a flag, and `print` leaves them out.
  A credential a route's header holds goes in no plan: MANIFOLD adds it on the host, as it does claude's `ANTHROPIC_API_KEY`.
  Nor does a secret a route swaps in, which gopass keeps: the plan has its token, as it does for claude's login.
  Where a program takes the URL of its host, give it a route: a credential the machine holds is one it can send wherever its network reaches.
  With no login kept and no key, use `/login` in the machine; that login is kept in the project's `.h9/claude/home`, so it is that project's alone. A token in the host's `CLAUDE_CODE_OAUTH_TOKEN` is every project's, and the machine's to hold.
- No test runs the host's gopass, which has its user's secrets. `TestMain` gives the tests a `$GOPASS` that is no file, and a test that needs gopass makes `standIn`'s, a script that keeps an entry as a file, with values made up for the test.
- A host in a machine's `net` is one the machine can send what it reads to. Give a module the hosts of its kind, in the module, and a project the rest.
- h9 resolves a plan's relative paths from its working directory, and runs in the project. A schematic's plan names the two roots every project shares as `~/.h9/cube/vm/alpine` and `~/.h9/cube/vm/NAME/layer`, and hypercube puts in where they are. The plan that builds its layer runs in hypercube's directory.
- In a plan, a word that starts with `#` starts a comment: quote it, as in `tmp '#L:up'`. `plans.Quote` does.
- A directory mounted in the Linux root, on `#L`, under a layer that takes the root's writes loses its own to that layer.
  Mount a home beside the root and `bind` it in, as `newCube` does.
- Under `netallow` lines, a name lookup that asks for the machine's own address families fails unless the plan allows `udp!127.0.0.1!65535` and `udp!::1!65535`, which `net` does: musl connects a UDP socket there to find them, and h9 refuses it.
  Claude Code's lookups ask so, and it reports the failure as `ESERVFAIL`. BusyBox's and git's don't.
- A test that needs a server serves through the HTTP client, as `served` in `build_test.go` does, so that it runs in a machine, which can't listen. MANIFOLD's own tests call its handler, with a `Transport` in place of the hosts; the tests of a gateway that listens are plan tests.
- A mode is set with `chmod`, never left to the call that makes the file: in a machine that call gets no more than the directory it makes the file in has (`TestPlanModes`).
- Read h9's `MANUAL.md` and `spec/sandbox.md` before changing a plan line or a flag, and check the result with `bin/cube NAME print`.
- Few dependencies: cobra for the commands, Starlark for the schematics, and the standard library for the rest. After a change to `go.mod`, `bin/cube claude assemble -f` puts the new modules in this project's layer.
- h9's sandbox has had no security audit. This is a sample, not a place for code you don't trust.
