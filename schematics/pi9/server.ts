// The hypercube machine kind on the server: its object over the store, the keeper's connector, and the targets a
// session's worker asks for. The things layer admits; nothing here checks a caller.

import { contribute, defineFacet } from "@earendil-works/pi-roam/v1";
import { thingServer } from "@earendil-works/pi-roam/v1/server";
import { MachineHosts, machineGone, reconnectMachine } from "@earendil-works/pi-roam/v1/server/environments";
import { hypercubeConnector } from "./connector.ts";
import { HypercubeMachine, type HypercubeMachineId } from "./contract.ts";
import { hypercubePlugin } from "./plugin.ts";
import { HypercubeStore, serveStore } from "./store.ts";
import { serveTargets } from "./targets.ts";

export default defineFacet((host) => {
	serveStore(host);
	serveTargets(host);
	thingServer(host, HypercubeMachine, {
		// Device policy may restrict making machines (`make`, by the kind's entry or the machines' interface).
		policy: { restrict: {} },
		implement: ({ thing, self }) => {
			const store = self.get(HypercubeStore, {});
			// Pinned for this object: loaded before it goes live, kept while it lives.
			const value = store.machines.at(thing);
			// As the keeper's status: unavailable after a failed start, until one works. The problem is the connector's.
			const status = self.derive([value], ([stored]) =>
				stored.problem === null ? ("ready" as const) : ("unavailable" as const),
			);
			return {
				status,
				project: () => self.derive([value], ([stored]) => stored.project),
				schematic: () => self.derive([value], ([stored]) => stored.schematic),
				directory: () => self.derive([value], ([stored]) => stored.directory),
				problem: () => self.derive([value], ([stored]) => stored.problem),
				configure: async (args, ctx) => {
					const change: Change = { machine: thing };
					if (args.project !== undefined) change.project = args.project;
					if (args.schematic !== undefined) change.schematic = args.schematic;
					if (args.directory !== undefined) change.directory = args.directory;
					await store.configure(change, ctx);
					// The machine's kept connection starts over; a worker's replaces its own when its target changed.
					await reconnectMachine(thing, ctx);
					return null;
				},
			};
		},
		making: async ({ thing, input }, ctx) => {
			await (await ctx.get(HypercubeStore, {})).configure(
				{
					machine: thing,
					project: input.project,
					schematic: input.schematic ?? "pi9",
					directory: input.directory ?? null,
				},
				ctx,
			);
		},
		deleted: async (thing, ctx) => {
			await machineGone(thing, ctx);
			await (await ctx.get(HypercubeStore, {})).clear({ machine: thing }, ctx);
		},
	});
	contribute(host, hypercubePlugin.id("connector"), (self) => {
		self.contribute(MachineHosts, hypercubeConnector(self.get(HypercubeStore, {})));
	});
});

/** A write of a machine's data, as its `configure` method hands it to the store. */
type Change = {
	machine: HypercubeMachineId;
	project?: string;
	schematic?: string;
	directory?: string | null;
};
