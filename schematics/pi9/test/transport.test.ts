// The transport through a hypercube machine: what is spawned, where, with what around it; bytes to and from the
// daemon; and how a machine that ends, fails to start, or is closed says so.

import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterEach, beforeEach, it } from "node:test";
import type { TransportEvents } from "@earendil-works/pi-roam/v1/worker";
import type { HypercubeTarget } from "../own.ts";
import { hypercubeTransport } from "../transport.ts";

let tmp: string;
let project: string;

beforeEach(() => {
	tmp = realpathSync(mkdtempSync(path.join(tmpdir(), "hypercube-transport-")));
	project = path.join(tmp, "project");
	mkdirSync(project);
});

afterEach(() => {
	rmSync(tmp, { recursive: true, force: true });
});

/** A stand-in hypercube program: a shell script. */
function program(body: string): string {
	const file = path.join(tmp, "hypercube");
	writeFileSync(file, `#!/bin/sh\n${body}\n`, { mode: 0o755 });
	return file;
}

function target(programFile: string): HypercubeTarget {
	return {
		schematic: "pi9",
		project,
		directory: path.join(tmp, "checkout"),
		program: programFile,
		h9: "/opt/h9",
		daemon: path.join(tmp, "pi-env"),
	};
}

/** What a transport told its connection. */
type Heard = {
	readonly heard: { readonly data: Uint8Array[]; log: string; readonly end: unknown[] };
	readonly ended: Promise<string | unknown>;
	readonly controller: AbortController;
	readonly transport: Promise<unknown>;
};

/** Starts a transport and collects what it tells its connection. */
function open(t: HypercubeTarget, token = "tok"): Heard {
	const heard: { data: Uint8Array[]; log: string; end: unknown[] } = { data: [], log: "", end: [] };
	let settle: (reason: string | unknown) => void = () => {};
	const ended = new Promise<string | unknown>((resolve) => {
		settle = resolve;
	});
	const handle: TransportEvents = {
		data: (chunk) => heard.data.push(chunk),
		log: (text) => {
			heard.log += text;
		},
		end: (reason) => {
			heard.end.push(reason);
			settle(reason);
		},
	};
	const controller = new AbortController();
	return {
		heard,
		ended,
		controller,
		transport: hypercubeTransport(t)(token, handle, controller.signal),
	};
}

const out = (data: readonly Uint8Array[]) => Buffer.concat(data.map((c) => Buffer.from(c))).toString("utf8");

/** Waits for `ready` (polling), up to 5 s: a spawned machine is slow to start on a loaded machine. */
async function arrived(ready: () => boolean): Promise<void> {
	for (let i = 0; i < 500; i++) {
		if (ready()) return;
		await new Promise((done) => setTimeout(done, 10));
	}
	throw new Error("waited 5 s");
}

it("runs hypercube on the machine's program in the project, with its directory and h9 around it", async () => {
	// The stand-in says where it is and what it got, where the daemon's stderr would go.
	const file = program(
		'echo "pwd=$(pwd) dir=$HYPERCUBE h9=$H9 args=$*" >&2\nprintf "PI-ENV tok\\n"\ncat > /dev/null\n',
	);
	const opened = open(target(file));
	const transport = (await opened.transport) as { close(): Promise<void> };
	await arrived(() => opened.heard.data.length > 0);
	assert.equal(out(opened.heard.data), "PI-ENV tok\n");
	assert.match(opened.heard.log, new RegExp(`pwd=${project}`));
	assert.match(opened.heard.log, new RegExp(`dir=${path.join(tmp, "checkout")}`));
	assert.match(opened.heard.log, /h9=\/opt\/h9/);
	assert.match(opened.heard.log, /args=run pi9 \/home\/cube\/pi-env serve --token tok/);
	// Closing ends the stream, the stand-in ends, and the end is told once.
	await transport.close();
	const reason = String(await opened.ended);
	assert.match(reason, /exited with status 0/);
	assert.equal(opened.heard.end.length, 1);
});

it("tells the end of a machine that exits badly", async () => {
	const opened = open(target(program("exit 3")));
	await opened.transport;
	assert.match(String(await opened.ended), /exited with status 3/);
});

it("rejects a program that can't be started", async () => {
	const opened = open(target(path.join(tmp, "no-such-hypercube")));
	await assert.rejects(opened.transport, /ENOENT/);
});

it("kills the machine when its stream is aborted", async () => {
	const opened = open(target(program("cat > /dev/null")));
	await opened.transport;
	opened.controller.abort();
	assert.match(String(await opened.ended), /ended by SIGTERM/);
});
