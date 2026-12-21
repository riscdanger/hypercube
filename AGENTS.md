# viber9

A sample repository: coding harnesses running inside [h9](https://github.com/progrium/hyper9) machines, one machine to a harness.
Claude Code is the first.
A schematic, a directory of `schematics/`, is a harness's machine as h9 plans.
Its `AGENTS.plan` is the machine the harness runs in: its Linux root, the files it reaches, its network, and what it runs.
Its `build.plan` is the machine that installs the harness in that root.
The Go program beside them builds the root and starts h9 on the plans.

## Commands

- `go run . build claude9` builds the schematic's Linux root in `.vm/`: Alpine's minirootfs, checked against a pinned hash, then the schematic's layer, which its `build.plan` installs the harness in, inside h9.
  For claude9 that is Claude Code, from its apk repository.
  `-f` builds the layer again, which is how the harness is upgraded.
- `go run . run claude9` starts the schematic's machine: h9 on `schematics/claude9/AGENTS.plan`, which runs `claude`.
  Arguments after the schematic replace the plan's `run` line: `go run . run claude9 claude -p 'say hi'`, `go run . run claude9 sh`.
- `go run . print claude9` prints the plan with every default spelled out, and what h9 builds from it.
  `-b` prints `build.plan` instead.
- `go test ./...` runs the unit tests and the plan tests.
  The plan tests start real machines, so they skip without h9 or without a Linux root: `$H9_LINUX`, an unpacked root with a shell, else the built `.vm/alpine`.
- h9 is `$H9`, else `h9` on `$PATH`.

## Layout

- `schematics/claude9/`: Claude Code's machine.
  - `AGENTS.plan`: the machine. Its comments say what each line is for.
  - `build.plan`, `build.sh`: the machine that builds its layer, and what runs in it.
  - `credentials`: the names of the host's variables the machine gets.
- `main.go`: the commands, and how h9 is started on a schematic's plans.
- `build.go`, `untar.go`: the Linux root, built in `.vm/`.
- `plan_test.go`: what each schematic's plans allow and refuse, checked in real machines on a scratch copy of this repository.
- `.vm/` (ignored by git): `alpine`, the base root every schematic shares, and a directory for each schematic.
  In `claude9/`: `layer`, the layer with Claude Code; `home`, the machine's `/root`; `built`, made when a build ends well.

## Inside the machine

If you are the agent a schematic's `AGENTS.plan` runs, this is where you are.

- This repository is `/mnt/term/cwd`, your working directory, and your writes to it land on the host.
- Read-only there: `schematics/`, `.vm/`, `.git/hooks`, and `.git/config`.
  `.env` is hidden, and so is what `.vm/` holds of every other schematic.
  You cannot widen the plan from inside: say what you need, and the operator edits it.
- The userland is Alpine: musl, BusyBox, `bash`, `git`. You are uid 0, which grants nothing outside the plan.
- `/root`, your home, is kept between machines. Every other write to the root, and `/tmp`, is in memory and ends with the machine: what you install there lasts one run.
- The network reaches only the hosts the plan's `netallow` lines name. Any other name fails to resolve.
- The environment is the plan's `env` lines. Nothing comes from the host but the terminal's `TERM` and a credential.
- There is no inotify: a watch mode fails, so run the thing once.

## Rules

- The plan is the permission system. To give a machine more, edit its `AGENTS.plan`, and add a case to `plan_test.go` for what the line allows or refuses.
- A harness gets a machine of its own: a directory of `schematics/` with its `AGENTS.plan`, `build.plan`, and `credentials`, and its layer and home in `.vm/` under the same name.
  `run` hides from each machine what `.vm/` holds of the others, and the plan tests run on every schematic.
- Check what h9 does with a test in `plan_test.go`, not by hand: h9 has no release and changes often, and a test can be run again on the next h9.
- No secret goes in a plan. `run` passes the variables a schematic's `credentials` names, for claude9 `ANTHROPIC_API_KEY` and `CLAUDE_CODE_OAUTH_TOKEN`, from the host's environment down a pipe, never as a flag.
  Without one, use `/login` in the machine; the login is kept in `.vm/claude9/home`.
- h9 resolves a plan's relative paths from its working directory, so every h9 here runs in this directory, the one that holds `schematics/`.
- In a plan, a word that starts with `#` starts a comment: quote it, as in `tmp '#L:up'`.
- A directory mounted in the Linux root, on `#L`, under a layer that takes the root's writes loses its own to that layer.
  Mount a home beside the root and `bind` it in, as claude9's plan does.
- Under `netallow` lines, a name lookup that asks for the machine's own address families fails unless the plan allows `udp!127.0.0.1!65535` and `udp!::1!65535`: musl connects a UDP socket there to find them, and h9 refuses it.
  Claude Code's lookups ask so, and it reports the failure as `ESERVFAIL`. BusyBox's and git's don't.
- Read h9's `MANUAL.md` and `spec/sandbox.md` before changing a plan line or a flag, and check the result with `go run . print`.
- The standard library only: nothing to fetch before `go run`.
- h9's sandbox has had no security audit. This is a sample, not a place for code you don't trust.
