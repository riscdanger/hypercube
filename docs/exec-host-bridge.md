# An h9 execution host for DSH

Status: plan.
Checked against DSH 0.3.0-rc.4 and hypercube's `e4d0fca`.
Re-check the DSH package interfaces before starting, since this feature is experimental there.

## Decision

Add a `dshhost` schematic to hypercube and a small DSH bundle that registers it as an execution host.
The DSH exec-host daemon runs inside the h9 machine, and the host-side provider gives DSH its stdin and stdout.
DSH's existing exec-host registry owns the protocol; the bridge owns only the process and the byte channel.
No SSH, no network listener, no DSH installation inside h9, and no new wire protocol.

This is the tool-host case, not the whole-harness case.
The model, session log, API keys, approvals, and UI stay on the host.
The h9 machine sees tool code and tool arguments, its filesystem, and the plan's network.

## How it runs

```
DSH host
  exec-host-h9 provider
    spawns: hypercube run dshhost
      h9 machine
        node /root/dsh-daemon.js serve --stdio --ripgrep /usr/bin/rg
          project files at /mnt/term/cwd
             ^
             |
      framed v8 protocol over the h9 process's stdin and stdout
```

1. A DSH Session selects the registered host and a directory.
2. DSH's exec-host registry opens a channel through the provider.
3. The provider starts `hypercube run dshhost` in the project directory with piped standard input and output.
4. hypercube starts h9 with its Linux root layer, the project at `/mnt/term/cwd`, and the daemon as the machine's run program.
5. The registry performs its protocol handshake and sends tool runs to the daemon.
6. Closing the channel ends the hypercube/h9 process.

The daemon's standard output is protocol only.
The provider retains standard error so a failed start or a daemon exit is reported with h9's diagnostics.

## Pieces

### Machine: `schematics/dshhost.star`

The machine is the little tool host, not a DSH machine.
It needs:

- Node 24, for the daemon;
- `bash` and `git` for the tools the agent exercises;
- `ripgrep`, passed to the daemon as `--ripgrep`;
- `ca-certificates` for tools that make HTTPS requests.

The first version leaves the machine without a `net` declaration.
The project's own cube adds the hosts its tools need.
The model API is reached from the host, not from this machine.

The machine's run line is:

```
node /root/dsh-daemon.js serve --stdio --ripgrep /usr/bin/rg
```

Node 24 is the prerequisite that forces a base decision.
hypercube currently pins Alpine 3.22.8, whose `nodejs` is 22.24.0.
Alpine 3.23 has `nodejs` 24.24.0, which satisfies DSH's `^24.22.3 || >=26.13.1` engine requirement.
Do not mix Alpine branches inside a layer for the first version.

### Daemon: supplied by the DSH host

The daemon must match the DSH host's protocol and capabilities.
Pin a copy in the schematic only if the plugin and machine are released together; the better default is to stage the host's current copy.

The provider resolves `daemon.js` from its own `@deepseek-ai/dsh-exec-host` dependency and writes it to:

```
<project>/.hypercube/dshhost/home/dsh-daemon.js
```

That directory is the machine's `/root`, so the run line above finds it.
When `<project>/.hypercube` does not exist, the provider creates it with the same `*` `.gitignore` hypercube would create, so the staged daemon never becomes an untracked project file.
The staging step belongs behind one small function with a test, because it reaches into hypercube's data-directory convention.

The daemon is the published `lib/daemon.js` from `@deepseek-ai/dsh-exec-host`.
It is dependency-free at runtime and requires Node 24.
Do not pass the host's macOS ripgrep to it; use the machine's `/usr/bin/rg`.

### DSH bundle: `dsh/exec-host-h9/`

The bundle has no compile step and one runtime responsibility: register an execution host whose transport starts h9.
It is a host-only bundle with a local Cordis plugin and a bundle patch.

The plugin injects `execHosts` and `subprocess`.
Its configuration names one or more hosts, each with a stable handle, a display name, and the hypercube project directory.
It can also take the schematic name and the `hypercube` and `h9` executable paths, with defaults:

- schematic: `dshhost`;
- `hypercube`: `$HYPERCUBE` or a path supplied by the caller;
- `h9`: `$H9` or the machine's own lookup.

For each host, the provider's `open()` does this:

```js
const child = ctx.subprocess.spawn({
  argv: [hypercube, 'run', schematic],
  cwd: host.project,
  stdio: { stdin: 'pipe', stdout: 'pipe', stderr: { maxBytes: 65536 } },
  env: maybeH9AndHypercube,
  graceMs: context.killGraceMs,
})

return {
  input: child.stdout,
  output: child.stdin,
  security: { kind: 'authenticated-transport' },
  ended: child.done.then((outcome) => new Error(/* include outcome and stderr */)),
  close: () => child.terminate(),
}
```

The provider does not implement the exec-host protocol and does not need a `copy` method.
The registry already handles authentication, feature negotiation, tool-function runs, and copies through the daemon.

The bundle patch inserts these rows, in order:

- `@deepseek-ai/dsh-exec-host` as `exec-host`;
- the new bundle package as `exec-host-h9`;
- `@deepseek-ai/dsh-tool-exec-host` as `tool-exec-host`;
- `@deepseek-ai/dsh-client-ui-exec-host` as `client-ui-exec-host`.

The last row gives the New Session option and the Session panel row.
Do not also enable the shipped `@deepseek-ai/dsh-client-ui-exec-host` bundle; that would insert the same rows a second time.
The SSH config provider is not needed for this bridge.

The bundle also carries the display metadata the DSH docs require: `locale/en.json` with a title and description, an icon, a detail document, and an `engines.dsh` range for the tested DSH version.

### Setup

1. Build the machine with `bin/cube build dshhost`.
2. Install the DSH bundle from its local directory through **Plugins** > **Add plugin**.
3. Configure one or more host entries with the hypercube project directories.
4. Start a Session, choose the host, and choose `/mnt/term/cwd` as its directory.
5. Run a file read first, then a shell command, then `glob` or `grep`.

The machine's project lives at `/mnt/term/cwd`, so that is the directory to pick even though the host path is different.
The daemon reports its home as `/root`.
Leave `HOME` alone for the first version; make the picker start in the project only if the extra typing is a real problem.

## Contract and boundaries

### Channel

The provider owns the h9 process, so the channel is an authenticated transport.
The daemon is started with `serve --stdio`.
The daemon and its workers require Node 24; the machine layer provides it.
The exec-host daemon is not a separate package the model can call; it is the tool runtime behind DSH's tools.

### Paths

The project is shared through h9's `/mnt/term/cwd`, not mounted at its host absolute path.
The Session stores the remote directory, and tool calls use it.
Keep the host and remote trees the same files; h9 writes through to the project directory.

### Permissions

Test a Session first with the permission mode the user intends to use.
The daemon can enforce file policies with bwrap or Landlock, and those runners may not work under h9.
If confined calls fail with an unavailable-runner error, either install a usable runner in the machine or select a full-access Session permission and rely on the h9 plan as the boundary.
The second is the expected first path; it matches how hypercube already treats the plan as the permission system.

### Tools

Trace the Session to confirm the supported tools:

- file operations such as read, write, and edit;
- shell commands through bash;
- glob and grep through the daemon's ripgrep.

Tools that do not support execution hosts should fail with `HOST_UNSUPPORTED` while this host is selected.
That is DSH's expected behavior, not a bridge defect.

### Secrets and network

No DSH API key, session data, or model credential goes into the machine.
The DSH host keeps its model network and the machine has no network unless the project adds one.
The transport is a local process, not an exposed port, so there is no host key to verify and no SSH agent to configure.

## Implementation chunks

Each chunk should land on its own and leave the tree runnable.
The base bump and the documentation touches share files with current in-flight work, so land those separately after that work settles.

### Chunk 1: Alpine 3.23 base

Move the shared Alpine base from 3.22.8 to the current 3.23 patch, with pinned hashes for every supported architecture.
Update the version and hashes in `build.go`.
Run the full plan test suite and rebuild the existing `claude9` machine on the new base.
This is a prerequisite for the Node 24 layer; it is not part of the bridge itself.

If this change is too broad to take now, the fallback is a separate 3.23 base for `dshhost`, but prefer one base for all schematics.

### Chunk 2: The `dshhost` machine

Add `schematics/dshhost.star` with the package set above and the daemon run line.
The daemon is staged by hand during this chunk so the machine can be tested without DSH.
Build the layer, print its plan, and verify Node's version and that the daemon starts with the expected protocol banner.
Add a binary round-trip smoke test through h9's standard input and output.
This test should prove that framed bytes survive the console before DSH is involved.

### Chunk 3: The DSH bundle

Add `dsh/exec-host-h9/` with the package manifest, the bundle patch, the provider, the locale file, the icon, and the detail page.
Factor argument construction and daemon staging into small tested functions.
Install it into a test DSH profile and confirm the three things the docs ask for:

- the bundle appears with its title, description, and icon;
- the `exec-host-h9` row activates;
- the new Session option lists the configured host.

### Chunk 4: End-to-end

Stage the host's daemon from the provider and open a real channel.
Verify a read, an edit, a bash command, and a search against a throwaway project.
Confirm the file changes appear on the host and that no network or API key is available inside the machine.
Verify that closing the Session or stopping DSH ends the hypercube/h9 process.
Test the stale-layer error and a missing `node` or daemon error so the diagnostic names the thing to fix.

### Chunk 5: Permissions and lifecycle

Try the target Session permission modes and record which work.
Add the full-access fallback to the setup documentation if the sandbox runner is unavailable under h9.
Check reconnect and resume behavior for a Session that selected the h9 host.
Check that the staged daemon is overwritten on a DSH upgrade and that an old machine keeps running its already-loaded copy.

### Chunk 6: Documentation and cleanup

Document the bridge in the hypercube docs and add the new schematic and bundle to the layout in `AGENTS.md`.
Update the README-like build and run examples if the bridge needs a dedicated command.
Record the DSH version the bundle and machine were tested against.
Keep the h9 sandbox warning and the experimental DSH exec-host status visible in the bridge docs.

## Verification

Run these in the order that finds integration failures cheapest:

- `bin/cube print -l dshhost` for the plan and its sources.
- `bin/cube build dshhost` for the layer.
- the binary stdio smoke test through h9.
- the DSH bundle's unit tests for argv, staging, and errors.
- `bin/test` in hypercube; the new schematic joins the per-schematic plan tests.
- a DSH Session with a throwaway project: read, edit, bash, glob, grep.
- a failed run with no layer, no daemon, and no Node.

What is not verified by the plan alone:

- whether h9's console preserves arbitrary binary frames in both directions;
- whether the daemon's worker threads and sandbox probes behave under h9;
- whether the Desktop profile's plugin installation enables all four rows without a restart;
- whether the target DSH version's supported-tool set matches the list above.

## Open questions

- Does the Desktop profile accept a local bundle through **Plugins** > **Add plugin** with the client UI row included, or should the bundle be split into a host-only provider and a UI switch?
- Is `hypercube run`'s signal handling sufficient to end h9 reliably when DSH closes the channel, or does this need a dedicated stdio bridge command?
- Should the first version set the machine's `HOME` to `/mnt/term/cwd` to open the directory picker in the project?
- Is a single host per project better than one machine mounting several project trees?
- Should the provider also stage a pinned Linux ripgrep, or is Alpine's `ripgrep` acceptable for DSH's search tools?

## Non-goals

- Running DSH itself in h9.
- SSH, a guest listener, or host-key management.
- Moving the model, credentials, or Session log into the machine.
- Supporting tools that do not declare execution-host support.
- A production security claim for h9's sandbox.

## Sequencing with work in progress

Other work in this repo is changing shared files, including the manifest, machine plan construction, CLI, MANIFOLD, and claude9.
Keep this feature in new files until that work lands:

- `schematics/dshhost.star`;
- `dsh/exec-host-h9/`;
- this document.

The base bump in `build.go`, the layout additions in `AGENTS.md`, and any change to the shared CLI are separate reviewable chunks, after the in-flight work.
Do not add a DSH credential to a schema, a plan, or a provider configuration; the bridge has no secret of its own.
