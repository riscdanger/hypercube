// The pi-env daemon, staged where the machine runs it: in the machine's home, `<project>/.hypercube/<schematic>/home`,
// which the machine mounts at /home/cube. The server's connection and each session's worker's stage it, so the first of them
// to reach the machine leaves it there and the others find it. Only Node's own modules: both facets import this.

import { chmodSync, copyFileSync, existsSync, mkdirSync, renameSync, statSync, writeFileSync } from "node:fs";
import path from "node:path";
import type { HypercubeTarget } from "./own.ts";

/** Where the machine's home has the daemon: the program its run line is replaced with. */
export const MACHINE_DAEMON = "/home/cube/pi-env";

/**
 * Stages `target`'s pi-env daemon as the machine's `/home/cube/pi-env`, and answers that path. The project's data folder
 * ignores itself in git, as hypercube's own `prepare` makes it; the daemon is written beside and renamed, and chmod'd
 * after, so a machine starting meanwhile runs a whole one.
 */
export function stageDaemon(target: HypercubeTarget): string {
	const data = path.join(target.project, ".hypercube");
	if (!existsSync(data)) {
		mkdirSync(data, { recursive: true, mode: 0o755 });
		writeFileSync(path.join(data, ".gitignore"), "*\n");
	}
	const home = path.join(data, target.schematic, "home");
	mkdirSync(home, { recursive: true, mode: 0o755 });
	const dest = path.join(home, "pi-env");
	if (!sameFile(target.daemon, dest)) {
		const temp = path.join(home, `pi-env.${process.pid}.tmp`);
		copyFileSync(target.daemon, temp);
		chmodSync(temp, 0o755);
		renameSync(temp, dest);
	}
	return MACHINE_DAEMON;
}

/** Whether `dest` is a file of `source`'s size already. */
function sameFile(source: string, dest: string): boolean {
	const want = statSync(source);
	const have = statSync(dest, { throwIfNoEntry: false });
	return have?.isFile() === true && have.size === want.size;
}
