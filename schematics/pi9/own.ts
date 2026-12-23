// The plugin's own names, which its facets share: not its public API (its contract files), so no other plugin imports
// them. Data only: the server and a session's worker both import this module.

import { method, obj, Server, type Static, str, WorkspaceId } from "@earendil-works/pi-roam/v1";
import { HypercubeMachineId } from "./contract.ts";
import { hypercubePlugin } from "./plugin.ts";

/**
 * What a connection to a hypercube machine needs, resolved on the server: the machine's project and schematic, the
 * hypercube directory and its program, the h9 program, and pi-env's daemon for the machine's Linux.
 */
export const HypercubeTarget = obj({
	schematic: str(),
	project: str(),
	directory: str(),
	program: str(),
	h9: str(),
	daemon: str(),
});

/** What a connection to a hypercube machine needs (see `HypercubeTarget`). */
export type HypercubeTarget = Static<typeof HypercubeTarget>;

/**
 * A session's worker's way to its hypercube machines: for the session's agent with Work on `machine` in `workspace`
 * (the machine rule), `target` answers what the worker's own connection needs. Nothing secret is in it: the paths are
 * the server's, and the worker runs on the same machine.
 */
export const HypercubeTargets = hypercubePlugin.remote("targets", {
	version: 1,
	params: { workspace: WorkspaceId, machine: HypercubeMachineId },
	hostAddress: () => Server(),
	admission: obj({}),
	methods: {
		target: method(undefined, HypercubeTarget),
	},
});

/** The file namespace of hypercube machine `machine`'s environments (`FileSystem.id`): the same on the server and workers. */
export function filesOf(machine: HypercubeMachineId): string {
	return `autonaut.hypercube:${machine}`;
}
