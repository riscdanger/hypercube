// The pi-env daemon staged in the machine's home: `<project>/.hypercube/<schematic>/home/pi-env`, mode 0755, the
// project's data folder ignoring itself in git as hypercube makes it, and the file copied again only when it changed.

import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterEach, beforeEach, it } from "node:test";
import type { HypercubeTarget } from "../own.ts";
import { MACHINE_DAEMON, stageDaemon } from "../stage.ts";

let tmp: string;
let daemon: string;

beforeEach(() => {
	tmp = mkdtempSync(path.join(tmpdir(), "hypercube-stage-"));
	mkdirSync(path.join(tmp, "project"));
	writeFileSync(path.join(tmp, "daemon"), "first\n", { mode: 0o644 });
	daemon = path.join(tmp, "daemon");
});

afterEach(() => {
	rmSync(tmp, { recursive: true, force: true });
});

function target(change: Partial<HypercubeTarget> = {}): HypercubeTarget {
	return {
		schematic: "pi9",
		project: path.join(tmp, "project"),
		directory: path.join(tmp, "hypercube"),
		program: "/usr/bin/hypercube",
		h9: "h9",
		daemon,
		...change,
	};
}

it("stages the daemon at /home/cube/pi-env, executable, and the project's data folder ignores itself", () => {
	assert.equal(stageDaemon(target()), MACHINE_DAEMON);
	const data = path.join(tmp, "project", ".hypercube");
	assert.equal(readFileSync(path.join(data, ".gitignore"), "utf8"), "*\n");
	const staged = path.join(data, "pi9", "home", "pi-env");
	assert.equal(readFileSync(staged, "utf8"), "first\n");
	assert.equal(statSync(staged).mode & 0o777, 0o755);
});

it("keeps an existing .gitignore that is the person's, and copies the daemon again only when its size changed", () => {
	const data = path.join(tmp, "project", ".hypercube");
	mkdirSync(data);
	writeFileSync(path.join(data, ".gitignore"), "notes\n");
	stageDaemon(target());
	assert.equal(readFileSync(path.join(data, ".gitignore"), "utf8"), "notes\n");
	const staged = path.join(data, "pi9", "home", "pi-env");
	const first = statSync(staged).ino;
	// The same size: the staged one stays (honest here: same size, and no reason to copy a daemon that didn't change).
	stageDaemon(target());
	assert.equal(statSync(staged).ino, first);
	// Another size: the daemon there is replaced, whole, beside it.
	writeFileSync(daemon, "second, longer\n", { mode: 0o644 });
	stageDaemon(target());
	assert.equal(readFileSync(staged, "utf8"), "second, longer\n");
	assert.equal(statSync(staged).mode & 0o777, 0o755);
	assert.equal(existsSync(path.join(data, "pi9", "home", `pi-env.${process.pid}.tmp`)), false);
});
