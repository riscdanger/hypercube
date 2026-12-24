# Hypercube machines

A Pi Roam plugin that makes a [hypercube](https://github.com/progrium/hypercube) machine a Pi machine: agents'
bash, read, write and edit run inside an [h9](https://github.com/progrium/hyper9) sandbox machine that hypercube builds
from a schematic, while the model, the session and Pi's keys stay on the host.

This is the tool-host case: the machine runs only the agents' tools. Its plan is the permission system (the project at
`/mnt/term/cwd`, the machine's own home at `/home/cube`, and the network the schematic and the project's `HYPER9.star`
allow). A connection is `hypercube run <schematic> /home/cube/pi-env serve --token …` in the project folder: h9 with hypercube's
Linux root, pi-env's daemon for Linux staged in the machine's home, speaking pi-env's protocol over the h9 console's
standard input and output (bytes as bytes over pipes, as hypercube's `TestExecHostStdio` pins).

## What it adds

- **Hypercube machine** (kind `autonaut.hypercube.machine`, implementing the machine interface
  `pi.environments.machine`; configuration): a project folder on this device, a hypercube schematic (default `pi9`, the
  machine Pi's agents' tools run in), and the hypercube directory that holds `schematics/` (none: `$HYPERCUBE`, else
  found above the hypercube program). Made by people at Editor; its Edit tick reads and changes the three fields and
  the last problem starting it. Its status is `unavailable` after a failed start, until one works.
- **The machine's folder**: a session on it works at `/mnt/term/cwd`, the project; that is also its home, so a session
  started "home" there works in the project. The project's files land on the host; writes elsewhere in the machine are
  in memory and last one run, but `/home/cube` is the project's `.hypercube/<schematic>/home`, kept between runs.
- **Connections**: the server's keeper starts the machine at its first reach (so Files, terminals and a session's
  location check its folder); each session's worker makes its own connection for its agents' tools. Both stage
  pi-env's daemon from Pi Roam's shipped Linux daemon (`piEnvDaemons`) into the project's
  `.hypercube/<schematic>/home/pi-env`.

## Setup

The plugin is this directory, `schematics/pi9/` in the hypercube repository: install it in Pi Roam as a local plugin from here and enable it.

1. Have hypercube built, h9 built (`$H9`), and a hypercube checkout (with `schematics/` and Go's `cmd/cubetool`).
   Add the schematic the machines run:

   `schematics/pi9.star` in the hypercube directory gives Alpine plus bash, git, ripgrep and CA certificates; a project
   adds its own through `HYPER9.star`. Build its layer once: `hypercube assemble pi9` in the hypercube directory.

2. In Pi: **Settings → Machines → New → Hypercube machine**. Enter
   - **Project folder**: an absolute path on this device, e.g. `/Users/risc/p/dev/code/autonaut/hypercube`;
   - **Schematic**: `pi9` (or another in the hypercube directory);
   - **Hypercube directory**: the checkout, e.g. `/Users/risc/p/dev/code/autonaut/hypercube` (empty: `$HYPERCUBE`).

   The plugin finds the hypercube program as `$HYPERCUBE_BIN`, else `~/.hypercube/bin/hypercube`, else `hypercube` on
   `$PATH`; h9 as `$H9`, else `h9` on `$PATH`. These are read from the server's environment.

3. Start a session on the machine (or move one with `pi__sessions__session__configure({ location: { machine, folder:
   "/mnt/term/cwd" } })`), given the session's agents Work there. Its coding tools now run in the h9 machine.

## For agents

No tools of their own: with Work on a hypercube machine, the coding tools and terminals run there. Find machines with
`pi__things__workspace__things({ kind: "autonaut__hypercube__machine" })` (or `"pi__environments__machine"`).

## Rules

- The plan is the permission system: edit the schematic (or the project's `HYPER9.star`) for more, never the plugin.
- A machine's project folder is fixed; the machine sees that project at `/mnt/term/cwd` and nothing else of the host.
- An unbuilt schematic isn't started: `resolveTarget` refuses with `run "hypercube assemble <schematic>"`, kept as the
  machine's problem.
- The worker never holds a secret: there are none to hold; credentials belong to the machine's routes, through MANIFOLD.

## Develop

```sh
npm install --ignore-scripts
npm run format
npm run check
npm test
```
