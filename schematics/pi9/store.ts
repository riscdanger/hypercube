// The hypercube plugin's store (`autonaut.hypercube.store`): each machine's own data, one document per machine keyed
// by its id. Read by key, never listed: a document, not a table. It checks no caller: the things layer admits the
// kind's members and methods by their ticks, and the keeper and the workers' targets are server code.

import {
	type FacetHost,
	int,
	keyed,
	method,
	nul,
	obj,
	opt,
	type PiRoamPrincipal,
	Problem,
	type Static,
	str,
	union,
} from "@earendil-works/pi-roam/v1";
import { HypercubeMachineId } from "./contract.ts";
import { HypercubeTarget } from "./own.ts";
import { hypercubePlugin } from "./plugin.ts";
import { resolveTarget } from "./resolve.ts";

/** A hypercube machine's stored data: the contract's fields, unbounded (the arguments' schemas bound them). */
const Stored = obj({
	project: str(),
	schematic: str(),
	/** The hypercube directory, or null for $HYPERCUBE. */
	directory: union([str(), nul()]),
	/** Why the machine last failed to start, or null. */
	problem: union([Problem, nul()]),
	/** Counts the changes of the project, schematic and directory: the worker's connection is replaced when it changes. */
	revision: int(),
});

/** A hypercube machine's stored data (see `Stored`). */
export type StoredMachine = Static<typeof Stored>;

/** Every hypercube machine's data, by its id; absent until made (`at` answers a blank machine). */
const Machines = hypercubePlugin.document("machines", {
	schema: Stored,
	version: 1,
	keyed: true,
	persist: true,
	initial: () => ({ project: "", schematic: "pi9", directory: null, problem: null, revision: 0 }),
	// Each write replaces the whole value: only the latest is kept, and a load replays nothing.
	checkpointWhen: () => true,
});

/** The hypercube machines' data, its writes, and what a connection to one needs. */
export const HypercubeStore = hypercubePlugin.local("store", {
	version: 1,
	params: {},
	members: {
		/** Hypercube machine `key`'s data: `get` answers `undefined` until it is made, `at` a blank machine. */
		machines: keyed(Stored),
		/** What a connection to machine `machine` needs now: the paths resolved and checked. Rejects saying what is missing. */
		target: method(obj({ machine: HypercubeMachineId }), HypercubeTarget),
		/**
		 * Writes the fields given of machine `machine`'s data; one left out stays as it is, and a null directory means
		 * $HYPERCUBE. The project, schematic and directory count a revision when they change; the problem never does.
		 */
		configure: method(
			obj({
				machine: HypercubeMachineId,
				project: opt(str()),
				schematic: opt(str()),
				directory: opt(union([str(), nul()])),
				problem: opt(union([Problem, nul()])),
			}),
			nul(),
		),
		/** Removes machine `machine`'s data. Safe to repeat. */
		clear: method(obj({ machine: HypercubeMachineId }), nul()),
	},
});

/** Serves `HypercubeStore` on `host`. */
export function serveStore(host: FacetHost<PiRoamPrincipal>): void {
	host.serve(HypercubeStore, (_params, self) => {
		const machines = self.document(Machines);
		return {
			machines,
			target: async ({ machine }, ctx) => resolveTarget((await machines.get(machine, ctx)) ?? BLANK),
			configure: async ({ machine, project, schematic, directory, problem }, ctx) => {
				await machines.change(
					machine,
					(draft) => {
						let changed = false;
						if (project !== undefined) {
							draft.project = project;
							changed = true;
						}
						if (schematic !== undefined) {
							draft.schematic = schematic;
							changed = true;
						}
						if (directory !== undefined) {
							draft.directory = directory;
							changed = true;
						}
						if (changed) draft.revision += 1;
						if (problem !== undefined) draft.problem = problem;
					},
					ctx,
				);
				return null;
			},
			clear: async ({ machine }, ctx) => {
				await machines.retire(machine, ctx);
				return null;
			},
		};
	});
}

/** A machine's data before it was ever written: the document's initial value. */
const BLANK: StoredMachine = { project: "", schematic: "pi9", directory: null, problem: null, revision: 0 };
