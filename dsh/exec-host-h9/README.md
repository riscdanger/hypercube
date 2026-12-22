# h9 execution host

A DSH bundle that runs a Session's file, shell, and search tools in an h9 machine through hypercube.
The model, Session log, approvals, and credentials stay on the host, and the machine receives only tool calls.

## Requirements

- DSH 0.3.0-rc.4, or a version the bundle's `engines.dsh` range accepts.
- A built `hypercube` executable and h9.
- The `dshhost` machine built for the project: `hypercube build dshhost` in the project, or `bin/cube build dshhost` from the hypercube repository.

## Install

Install this directory as a local plugin through **Plugins** > **Add plugin**, or for a CLI profile:

```sh
dsh plugin --profile <profile> add file:/absolute/path/to/hypercube/dsh/exec-host-h9
```

The bundle inserts the execution-host registry, its own provider, tool routing, and the Session selector.
Do not also enable the shipped `@deepseek-ai/dsh-client-ui-exec-host` bundle; both would insert the same rows.

## Configure

Add this row to the profile's `cordis.patch.yml` under `$DSH_HOME/profiles/<profile>`.
Replace the paths and project with the ones to expose.

```yaml
- id: exec-host-h9
  config:
    hypercube: ~/.hypercube/bin/hypercube
    hypercubeDir: ~/src/hypercube
    h9: ~/src/hyper9/zig-out/bin/h9
    hosts:
      - handle: h9-autonaut
        displayName: h9 autonaut
        project: ~/src/autonaut
        schematic: dshhost
```

Fields:

- `hypercube`: the hypercube executable, by name or absolute path.
- `hypercubeDir`: optional; sets `HYPERCUBE`, which finds the schematics when the executable is not a link into the repository.
- `h9`: optional; sets `H9`. Without it, hypercube uses `$H9` or `h9` on `PATH`.
- `daemon`: optional; the host path to `@deepseek-ai/dsh-exec-host/lib/daemon.js`. Without it, the provider resolves the daemon from `DSH_INSTALL_DIR` or its own package resolution.
- `hosts`: one entry per project. Each has a stable `handle`, a `displayName`, an absolute `project`, and an optional `schematic` that defaults to `dshhost`.
- Leading `~` in paths is expanded.

## Use

Start a Session, open the **Host** option, choose the configured host, and choose `/mnt/term/cwd` as the directory.
The remote path is the h9 machine's name for the project; the files are the same host files.
The local file tree, terminals, and diffs stay local, as with any execution host.

File tools, bash, and glob/grep run in the machine.
Tools that do not support execution hosts fail with `HOST_UNSUPPORTED` while the host is selected.

The machine has no network unless its project's cube adds one.
The model and its API credentials never enter the machine.

## Permissions

The execution-host daemon can enforce its own file policy with bwrap or Landlock, and those runners may not work under h9.
Start with a full-access Session permission and let the h9 plan be the boundary, or verify that a runner works in the machine before selecting a confined mode.

## What it writes

Before each channel opens, the provider writes the matching `dsh-daemon.js` into:

```
<project>/.hypercube/dshhost/home/dsh-daemon.js
```

That directory is the machine's `/root`.
If `<project>/.hypercube` did not exist, the provider creates it with the same `*` `.gitignore` hypercube creates.

## Limits

- DSH's execution-host feature is experimental and supports only the tools that declare execution-host support.
- h9's sandbox has not had a security audit.
- This bridge does not use SSH and does not expose a listener.
- The model, Session log, approvals, and credentials stay on the DSH host.
- The registered project's cube must not set a `run` line; it would replace the daemon and the bridge would fail.

## Development

The package has no runtime dependencies and no build step.
Run its tests with Node 24:

```sh
node --test
```
