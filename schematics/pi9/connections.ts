// A session's worker's hypercube connections (its `MachineEnvs` entry): one pi-env connection per machine, for its
// environments, its programs and the requests sent from it (`pi-env http`, `connectionFetch`). It is kept while the
// server's target for the machine stays the same, and replaced (the old one closed) when it changed. Closing latches
// first: a lookup still waiting when the entry's object ends opens nothing afterwards. A request, like a program,
// looks up the target first: a change replaces the connection before it.

import type { Context, WorkspaceId } from "@earendil-works/pi-roam/v1";
import type {
	Connection,
	ConnectionFetch,
	connectionFetch,
	ExecutionEnv,
	openProcess,
	RemoteExecutionEnv,
	remoteUploadsDir,
} from "@earendil-works/pi-roam/v1/worker";
import type { MachineProcess, MachineProcessOptions } from "@earendil-works/pi-roam/v1/worker/environments";
import type { HarnessLocation } from "@earendil-works/pi-roam/v1/worker/harness";
import type { HypercubeMachineId } from "./contract.ts";
import { filesOf, type HypercubeTarget } from "./own.ts";
import { stageDaemon } from "./stage.ts";
import { hypercubeTransport } from "./transport.ts";

/**
 * How a machine's target is found (the server's `HypercubeTargets`), and what connections, environments and programs
 * are made with.
 */
export type HypercubeConnecting = {
	readonly lookup: (machine: HypercubeMachineId, workspace: WorkspaceId, context: Context) => Promise<HypercubeTarget>;
	readonly Connection: typeof Connection;
	readonly RemoteExecutionEnv: typeof RemoteExecutionEnv;
	readonly openProcess: typeof openProcess;
	readonly connectionFetch: typeof connectionFetch;
	readonly remoteUploadsDir: typeof remoteUploadsDir;
};

/** A machine's connection on this worker, the target it was made for, and its fetch. */
type Kept = { readonly key: string; readonly connection: Connection; readonly http: ConnectionFetch };

/** The worker's hypercube connections, one per machine, for the entry's object's life. */
export class HypercubeConnections {
	readonly #connecting: HypercubeConnecting;
	readonly #kept = new Map<HypercubeMachineId, Kept>();
	#closed = false;

	constructor(connecting: HypercubeConnecting) {
		this.#connecting = connecting;
	}

	/** The environment at `location` on hypercube machine `machine`, held in `workspace`, on the machine's current connection. */
	async env(
		machine: HypercubeMachineId,
		workspace: WorkspaceId,
		location: HarnessLocation,
		context: Context,
	): Promise<ExecutionEnv> {
		const { connection } = await this.#connected(machine, workspace, context);
		return new this.#connecting.RemoteExecutionEnv({ connection, id: filesOf(machine), cwd: location.folder });
	}

	/** A program started at `location` on hypercube machine `machine`, held in `workspace`, on the machine's current connection. */
	async process(
		machine: HypercubeMachineId,
		workspace: WorkspaceId,
		location: HarnessLocation,
		options: MachineProcessOptions,
		context: Context,
	): Promise<MachineProcess> {
		const { connection } = await this.#connected(machine, workspace, context);
		return this.#connecting.openProcess(connection, { ...options, cwd: location.folder });
	}

	/** An HTTP request sent from hypercube machine `machine`, held in `workspace`, over the machine's current connection. */
	async fetch(
		machine: HypercubeMachineId,
		workspace: WorkspaceId,
		input: string | URL | Request,
		init: RequestInit | undefined,
		context: Context,
	): Promise<Response> {
		const { http } = await this.#connected(machine, workspace, context);
		return http.fetch(input, init);
	}

	/** What hypercube machine `machine`'s daemon, held in `workspace`, said in its `hello`: its uploads folder is `remoteUploadsDir`'s. */
	async uploads(machine: HypercubeMachineId, workspace: WorkspaceId, context: Context): Promise<string> {
		const { connection } = await this.#connected(machine, workspace, context);
		return this.#connecting.remoteUploadsDir(await connection.info(context.abortSignal));
	}

	/** Every connection closed, latched first: an environment on one fails from then on, and none is made after. */
	close(): void {
		this.#closed = true;
		for (const kept of this.#kept.values()) closeKept(kept);
		this.#kept.clear();
	}

	/** Machine `machine`'s connection for the target the server answers now. */
	async #connected(machine: HypercubeMachineId, workspace: WorkspaceId, context: Context): Promise<Kept> {
		const target = await this.#connecting.lookup(machine, workspace, context);
		// Closed while the lookup waited: a connection made now would outlive its owner.
		if (this.#closed) throw new Error("hypercube: the worker's hypercube connections closed");
		const key = targetKey(target);
		const have = this.#kept.get(machine);
		if (have !== undefined && have.key === key) return have;
		if (have !== undefined) {
			this.#kept.delete(machine);
			closeKept(have);
		}
		stageDaemon(target);
		const connection = new this.#connecting.Connection({ transport: hypercubeTransport(target) });
		const kept: Kept = { key, connection, http: this.#connecting.connectionFetch(connection) };
		this.#kept.set(machine, kept);
		return kept;
	}
}

/** What a connection was made for: a target that changed replaces it. */
function targetKey(target: HypercubeTarget): string {
	return JSON.stringify([
		target.schematic,
		target.project,
		target.directory,
		target.program,
		target.h9,
		target.daemon,
	]);
}

/** Ends a kept connection: its requests' fetch first, then the connection. */
function closeKept(kept: Kept): void {
	kept.http.close();
	kept.connection.close();
}
