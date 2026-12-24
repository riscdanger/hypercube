// What a connection to a hypercube machine needs, worked out on the server from the machine's stored data and this
// machine's own: the hypercube program and its directory ($HYPERCUBE or the machine's own), h9 ($H9 or on $PATH), and
// pi-env's daemon for the machine's Linux, as the environments plugin ships it. Each is checked here, so a machine
// that can't start says what is missing in plain words before any process is spawned.

import { existsSync, realpathSync, statSync } from "node:fs";
import { homedir } from "node:os";
import path from "node:path";
import { piEnvDaemons } from "@earendil-works/pi-roam/v1/server";
import type { HypercubeTarget } from "./own.ts";
import type { StoredMachine } from "./store.ts";

/** The Linux pi-env runs on in an h9 machine: pi-env's name for this device's architecture. */
function linuxArch(): "arm64" | "x64" {
	switch (process.arch) {
		case "arm64":
			return "arm64";
		case "x64":
			return "x64";
		default:
			throw new Error(`no h9 machine for this architecture (${process.arch}): Pi Roam runs on arm64 and x64`);
	}
}

/** What `data` and this machine give: the paths a connection to the machine needs, each checked. */
export function resolveTarget(data: StoredMachine): HypercubeTarget {
	const schematic = data.schematic === "" ? "pi9" : data.schematic;
	const project = data.project;
	if (project === "") throw new Error("the machine has no project folder yet: set its Project folder");
	if (!isDirectory(project)) throw new Error(`the project folder ${project} isn't a folder on this machine`);

	const program = programPath();
	const directory = directoryOf(data.directory, program);
	const schematicFile = path.join(directory, "schematics", `${schematic}.star`);
	const schematicDir = path.join(directory, "schematics", schematic);
	if (!existsSync(schematicFile) && !existsSync(path.join(schematicDir, "AGENTS.plan"))) {
		throw new Error(`no schematic ${schematic}: ${directory}/schematics has none (expected ${schematic}.star)`);
	}
	const built = path.join(homedir(), ".hypercube", "vm", schematic, "built");
	if (!existsSync(built)) {
		throw new Error(`${schematic} isn't built yet: run "hypercube assemble ${schematic}" in ${directory}`);
	}

	const h9 = process.env.H9 !== undefined && process.env.H9 !== "" ? process.env.H9 : "h9";
	const arch = linuxArch();
	const daemon = piEnvDaemons().for({ platform: "linux", arch });
	if (daemon === undefined) {
		throw new Error(`no pi-env daemon for linux-${arch} here: this Pi Roam has none shipped`);
	}
	return { schematic, project, directory, program, h9, daemon };
}

/** The hypercube program: $HYPERCUBE_BIN, else the one `bin/cube` builds in ~/.hypercube/bin, else hypercube on $PATH. */
function programPath(): string {
	const named = process.env.HYPERCUBE_BIN;
	if (named !== undefined && named !== "") return named;
	const built = path.join(homedir(), ".hypercube", "bin", "hypercube");
	if (existsSync(built)) return built;
	return "hypercube";
}

/** The hypercube directory: the machine's own, else $HYPERCUBE, else one found above the hypercube program. */
function directoryOf(chosen: string | null, program: string): string {
	const set = chosen ?? (nonEmpty(process.env.HYPERCUBE) ? process.env.HYPERCUBE : undefined);
	if (set !== undefined && set !== "") {
		if (!isDirectory(set)) throw new Error(`the hypercube directory ${set} isn't a folder`);
		if (!isDirectory(path.join(set, "schematics"))) {
			throw new Error(`the hypercube directory ${set} has no schematics/: it is no hypercube checkout`);
		}
		return path.resolve(set);
	}
	const found = findAbove(program);
	if (found !== undefined) return found;
	throw new Error(
		"no hypercube directory: set the machine's Hypercube directory, or $HYPERCUBE, to a hypercube checkout (one holding schematics/)",
	);
}

/** The nearest directory at or above `program`'s own file that holds `schematics/`, links followed, as hypercube finds its own. */
function findAbove(program: string): string | undefined {
	if (!program.includes("/")) return undefined;
	let dir: string;
	try {
		dir = path.dirname(realpathOf(program));
	} catch {
		return undefined;
	}
	for (;;) {
		if (isDirectory(path.join(dir, "schematics"))) return dir;
		const parent = path.dirname(dir);
		if (parent === dir) return undefined;
		dir = parent;
	}
}

/** The real path of `file`, through links. */
function realpathOf(file: string): string {
	return realpathSync(file);
}

/** Whether `dir` is an existing directory (links followed). */
function isDirectory(dir: string): boolean {
	const info = statSync(dir, { throwIfNoEntry: false });
	return info?.isDirectory() === true;
}

/** `value` unless undefined or empty. */
function nonEmpty(value: string | undefined): value is string {
	return value !== undefined && value !== "";
}
