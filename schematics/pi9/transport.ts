// A pi-env connection's byte stream, through a hypercube machine: hypercube is started in the project folder on the
// schematic with pi-env's daemon as the machine's program (`hypercube run <schematic> /home/cube/pi-env`), and its standard
// input and output are the daemon's. h9's console passes bytes as bytes when both ends are pipes (hypercube's
// TestExecHostStdio), so the framed protocol goes through as it is. Only Node's own modules: both facets import this.

import { spawn } from "node:child_process";
import type { Transport, TransportEvents } from "@earendil-works/pi-roam/v1/worker";
import type { HypercubeTarget } from "./own.ts";
import { MACHINE_DAEMON } from "./stage.ts";

/** How a pi-env `Connection` opens its stream to a daemon: what its `transport` option takes. */
export type TransportOf = (token: string, events: TransportEvents, signal: AbortSignal) => Promise<Transport>;

/**
 * The transport to `target`'s machine: each call starts a fresh h9 machine through hypercube, in the project folder,
 * and speaks pi-env's protocol to the daemon in it. Closing the stream (its standard input ends) ends the machine; one
 * that hasn't ended 2 seconds after is ended with a signal. The machine's own stderr is the connection's log.
 */
export function hypercubeTransport(target: HypercubeTarget): TransportOf {
	return (token, events, signal) =>
		new Promise<Transport>((resolve, reject) => {
			const child = spawn(target.program, ["run", target.schematic, MACHINE_DAEMON, "serve", "--token", token], {
				cwd: target.project,
				// As hypercube itself finds them: its directory and h9.
				env: { ...process.env, HYPERCUBE: target.directory, H9: target.h9 },
				stdio: ["pipe", "pipe", "pipe"],
			});
			let started = false;
			let ended = false;
			const kill = () => {
				if (child.exitCode === null && child.signalCode === null) child.kill("SIGTERM");
			};
			const end = (reason: string) => {
				if (ended) return;
				ended = true;
				signal.removeEventListener("abort", kill);
				events.end(reason);
			};
			signal.addEventListener("abort", kill, { once: true });
			if (signal.aborted) kill();
			child.stdout.on("data", (chunk: Buffer) => events.data(new Uint8Array(chunk)));
			child.stderr.on("data", (chunk: Buffer) => events.log(chunk.toString("utf8")));
			child.on("close", (code, sig) => {
				end(
					sig !== null
						? `hypercube: the machine ended by ${sig}`
						: `hypercube: the machine exited with status ${code}`,
				);
			});
			child.once("error", (error) => {
				if (started) return end(`hypercube: ${error.message}`);
				signal.removeEventListener("abort", kill);
				reject(error);
			});
			child.once("spawn", () => {
				started = true;
				resolve({
					write: (data: Uint8Array) => {
						if (child.stdin.writable) child.stdin.write(data);
					},
					close: () =>
						new Promise<void>((done) => {
							if (child.exitCode !== null || child.signalCode !== null) return done();
							const timer = setTimeout(kill, 2000);
							child.once("close", () => {
								clearTimeout(timer);
								done();
							});
							child.stdin.end();
						}),
				});
			});
		});
}
