// The hypercube machine kind on a session's worker: its `MachineEnvs` entry, for the agent's tools on a hypercube
// machine. Each environment, program and request asks the server for the machine's target first (`HypercubeTargets`,
// admitted while the session's agent has Work there), then runs on the worker's own connection to the machine, which
// the entry's object owns and closes at its end. A connection is h9 through hypercube with pi-env's daemon in it.

import { contribute, defineFacet } from "@earendil-works/pi-roam/v1";
import {
	Connection,
	chord,
	connectionFetch,
	openProcess,
	RemoteExecutionEnv,
	remoteUploadsDir,
} from "@earendil-works/pi-roam/v1/worker";
import { MachineEnvs } from "@earendil-works/pi-roam/v1/worker/environments";
import { thingHarness } from "@earendil-works/pi-roam/v1/worker/harness";
import { HypercubeConnections } from "./connections.ts";
import { HypercubeMachine, type HypercubeMachineId } from "./contract.ts";
import { HypercubeTargets } from "./own.ts";
import { hypercubePlugin } from "./plugin.ts";

export default defineFacet((host, self) => {
	thingHarness(self, HypercubeMachine);
	contribute(host, hypercubePlugin.id("envs"), (part) => {
		const connections = part.open(
			async () =>
				new HypercubeConnections({
					lookup: (machine, workspace, context) =>
						chord(async (ctx) => (await ctx.get(HypercubeTargets, { workspace, machine })).target(ctx), context),
					Connection,
					RemoteExecutionEnv,
					openProcess,
					connectionFetch,
					remoteUploadsDir,
				}),
			(opened) => opened.close(),
		);
		part.contribute(MachineEnvs, [
			{
				kind: HypercubeMachine.name,
				// The machine part asks a kind's entry only for machines of its kind.
				env: (machine, workspace, location, context) =>
					connections.value.env(machine as HypercubeMachineId, workspace, location, context),
				process: (machine, workspace, location, options, context) =>
					connections.value.process(machine as HypercubeMachineId, workspace, location, options, context),
				fetch: (machine, workspace, input, init, context) =>
					connections.value.fetch(machine as HypercubeMachineId, workspace, input, init, context),
				uploads: (machine, workspace, context) =>
					connections.value.uploads(machine as HypercubeMachineId, workspace, context),
			},
		]);
	});
});
