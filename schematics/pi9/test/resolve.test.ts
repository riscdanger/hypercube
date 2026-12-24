// What a connection to a hypercube machine needs: the paths from the machine's data and this machine's own, each
// checked, and what is missing said in plain words.

import assert from "node:assert/strict";
import { chmodSync, mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterEach, beforeEach, it } from "node:test";
import { resolveTarget } from "../resolve.ts";
import type { StoredMachine } from "../store.ts";

const KEEP = {
	HOME: process.env.HOME,
	HYPERCUBE: process.env.HYPERCUBE,
	HYPERCUBE_BIN: process.env.HYPERCUBE_BIN,
	H9: process.env.H9,
	PI_ROAM_PI_ENV_DAEMONS: process.env.PI_ROAM_PI_ENV_DAEMONS,
};
const ARCH = process.arch === "arm64" ? "arm64" : "x64";

let tmp: string;
let project: string;
let hypercube: string;
let home: string;

beforeEach(() => {
	// Through links: the daemon's folder and the directory found above the program are real paths.
	tmp = realpathSync(mkdtempSync(path.join(tmpdir(), "hypercube-resolve-")));
	project = path.join(tmp, "project");
	hypercube = path.join(tmp, "hypercube");
	home = path.join(tmp, "home");
	mkdirSync(project);
	mkdirSync(path.join(hypercube, "schematics"), { recursive: true });
	mkdirSync(path.join(hypercube, "bin"));
	writeFileSync(path.join(hypercube, "bin", "cube"), "#!/bin/sh\n", { mode: 0o755 });
	chmodSync(path.join(hypercube, "bin", "cube"), 0o755);
	writeFileSync(path.join(hypercube, "schematics", "pi9.star"), "cube()\n");
	mkdirSync(path.join(home, ".hypercube", "vm", "pi9"), { recursive: true });
	writeFileSync(path.join(home, ".hypercube", "vm", "pi9", "built"), "now\n");
	const daemons = path.join(tmp, "daemons");
	mkdirSync(path.join(daemons, `pi-env-linux-${ARCH}`), { recursive: true });
	writeFileSync(path.join(daemons, `pi-env-linux-${ARCH}`, "pi-env"), "daemon\n");
	process.env.HOME = home;
	delete process.env.HYPERCUBE;
	delete process.env.HYPERCUBE_BIN;
	delete process.env.H9;
	process.env.PI_ROAM_PI_ENV_DAEMONS = daemons;
});

afterEach(() => {
	rmSync(tmp, { recursive: true, force: true });
	for (const [key, value] of Object.entries(KEEP)) {
		if (value === undefined) delete process.env[key];
		else process.env[key] = value;
	}
});

/** A machine's stored data: `change` over the base one. */
function stored(change: Partial<StoredMachine> = {}): StoredMachine {
	return { project, schematic: "pi9", directory: hypercube, problem: null, revision: 0, ...change };
}

it("resolves the machine's project, schematic, directory, program, h9 and daemon", () => {
	process.env.H9 = "/opt/h9";
	const target = resolveTarget(stored());
	assert.deepEqual(target, {
		schematic: "pi9",
		project,
		directory: hypercube,
		// No $HYPERCUBE_BIN and none in ~/.hypercube/bin: hypercube on $PATH.
		program: "hypercube",
		h9: "/opt/h9",
		daemon: path.join(tmp, "daemons", `pi-env-linux-${ARCH}`, "pi-env"),
	});
	// $HYPERCUBE_BIN first, then the one bin/cube assembles in ~/.hypercube/bin.
	process.env.HYPERCUBE_BIN = path.join(tmp, "bin", "hypercube");
	assert.equal(resolveTarget(stored()).program, process.env.HYPERCUBE_BIN);
	delete process.env.HYPERCUBE_BIN;
	mkdirSync(path.join(home, ".hypercube", "bin"), { recursive: true });
	writeFileSync(path.join(home, ".hypercube", "bin", "hypercube"), "");
	assert.equal(resolveTarget(stored()).program, path.join(home, ".hypercube", "bin", "hypercube"));
});

it("takes the machine's directory over $HYPERCUBE, and $HYPERCUBE over one found above the program", () => {
	process.env.HYPERCUBE = path.join(tmp, "other");
	assert.equal(resolveTarget(stored()).directory, hypercube);
	// Neither the machine's nor $HYPERCUBE's: the checkout above the program.
	delete process.env.HYPERCUBE;
	process.env.HYPERCUBE_BIN = path.join(hypercube, "bin", "cube");
	assert.equal(resolveTarget(stored({ directory: null })).directory, hypercube);
	// $HYPERCUBE names another checkout: the machine's null takes it.
	process.env.HYPERCUBE = hypercube;
	assert.equal(resolveTarget(stored({ directory: null })).directory, hypercube);
});

it("takes the schematic pi9 when the machine names none", () => {
	assert.equal(resolveTarget(stored({ schematic: "" })).schematic, "pi9");
});

it("takes a directory schematic with the default root", () => {
	mkdirSync(path.join(hypercube, "schematics", "shell"));
	writeFileSync(path.join(hypercube, "schematics", "shell", "AGENTS.plan"), "");
	mkdirSync(path.join(home, ".hypercube", "vm", "shell"));
	writeFileSync(path.join(home, ".hypercube", "vm", "shell", "built"), "now\n");
	assert.equal(resolveTarget(stored({ schematic: "shell" })).schematic, "shell");
});

it("refuses a machine that can't start, saying what is missing", () => {
	assert.throws(() => resolveTarget(stored({ project: "" })), /no project folder/);
	assert.throws(() => resolveTarget(stored({ project: path.join(tmp, "gone") })), /isn't a folder/);
	assert.throws(() => resolveTarget(stored({ schematic: "gone" })), /no schematic gone/);
	assert.throws(() => resolveTarget(stored({ directory: project })), /no schematics/);
	assert.throws(() => resolveTarget(stored({ directory: path.join(tmp, "gone") })), /isn't a folder/);
	rmSync(path.join(home, ".hypercube", "vm", "pi9", "built"));
	assert.throws(() => resolveTarget(stored()), /isn't built yet: run "hypercube assemble pi9"/);
});

it("refuses when Pi Roam here ships no daemon for the machine's Linux", () => {
	process.env.PI_ROAM_PI_ENV_DAEMONS = path.join(tmp, "empty");
	mkdirSync(process.env.PI_ROAM_PI_ENV_DAEMONS);
	assert.throws(() => resolveTarget(stored()), /no pi-env daemon for linux-/);
});
