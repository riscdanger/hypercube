// The hypercube machine kind's connector on the server (`MachineHosts`, target §7): starts the machine through
// hypercube, stages pi-env's daemon in its home, and waits for the daemon's `hello`. A machine that can't start now
// makes it unavailable, and the problem is kept for its Settings until a connection works. The machine is the h9
// machine from `/`: the project at /mnt/term/cwd and the machine's own home (/home/cube). Its HTTP requests go through
// pi-env `http` on the same connection (`connectionFetch`). The keeper closes what a connect opened.

import type { Context, Reference } from "@earendil-works/pi-roam/v1";
import {
	Connection,
	connectionFetch,
	placedFolder,
	RemoteExecutionEnv,
	remoteUploadsDir,
} from "@earendil-works/pi-roam/v1/server";
import {
	keptTerminals,
	type MachineConnection,
	type MachineConnector,
} from "@earendil-works/pi-roam/v1/server/environments";
import { HypercubeMachine, type HypercubeMachineId } from "./contract.ts";
import { filesOf } from "./own.ts";
import { problemOf } from "./problems.ts";
import { stageDaemon } from "./stage.ts";
import type { HypercubeStore } from "./store.ts";
import { hypercubeTransport } from "./transport.ts";

/** Where the machine's project is in it: hypercube's cwd, the folder the machine works on. */
export const MACHINE_PROJECT = "/mnt/term/cwd";

/** The hypercube machine kind's connector, reading each machine's target through `store`. */
export function hypercubeConnector(store: Reference<typeof HypercubeStore>): MachineConnector {
	return {
		kind: HypercubeMachine.name,
		// The keeper calls a kind's connector only for things of its kind.
		connect: (machine, context) => connectMachine(store, machine as HypercubeMachineId, context),
	};
}

/** Hypercube machine `machine`'s connection: its host, ready to use, and its end. */
async function connectMachine(
	store: Reference<typeof HypercubeStore>,
	machine: HypercubeMachineId,
	context: Context,
): Promise<MachineConnection> {
	let connection: Connection | undefined;
	try {
		const target = await store.target({ machine }, context);
		stageDaemon(target);
		connection = new Connection({ transport: hypercubeTransport(target) });
		const info = await connection.info(context.abortSignal);
		const env = new RemoteExecutionEnv({ connection, id: filesOf(machine), cwd: MACHINE_PROJECT });
		// A session's default folder on this machine: the project, as the machine spells it.
		const placed = await placedFolder(env, MACHINE_PROJECT, context);
		if (!placed.ok) throw placed.error;
		const http = connectionFetch(connection);
		const terminals = keptTerminals(connection);
		const host = {
			env,
			hidden: [],
			platform: "posix" as const,
			home: placed.value,
			uploads: remoteUploadsDir(info),
			terminals,
			fetch: http.fetch,
		};
		await report(store, machine, null, context);
		const opened = connection;
		return {
			host,
			close: () => {
				http.close();
				opened.close();
			},
		};
	} catch (error) {
		connection?.close();
		await report(store, machine, problemOf(error), context).catch(() => {});
		throw error;
	}
}

/** Records machine `machine`'s problem (null: it started), never refusing the caller with a failed write. */
async function report(
	store: Reference<typeof HypercubeStore>,
	machine: HypercubeMachineId,
	problem: ReturnType<typeof problemOf> | null,
	context: Context,
): Promise<void> {
	await store.configure({ machine, problem }, context);
}
