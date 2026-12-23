// `HypercubeTargets { workspace, machine }` on the server: a session's worker's way to a hypercube machine it works
// on. Admitted for the session's agent only, live, while the machine rule lets it Work there. It answers what the
// worker's own connection needs; nothing secret is in it.

import {
	type Admission,
	type AdmitSelf,
	allow,
	constant,
	deny,
	type FacetHost,
	type PiRoamPrincipal,
	type Watchable,
	type WorkspaceId,
} from "@earendil-works/pi-roam/v1";
import { callerOfPrincipal, givesTo } from "@earendil-works/pi-roam/v1/server";
import { machineAvailable } from "@earendil-works/pi-roam/v1/server/environments";
import { HypercubeMachine, type HypercubeMachineId } from "./contract.ts";
import { messages } from "./messages.ts";
import { HypercubeTargets } from "./own.ts";
import { HypercubeStore } from "./store.ts";

/** Serves `HypercubeTargets` on `host`. */
export function serveTargets(host: FacetHost<PiRoamPrincipal>): void {
	host.serve(
		HypercubeTargets,
		({ machine }, _principal, _admitted, self) => {
			const store = self.get(HypercubeStore, {});
			return { target: (ctx) => store.target({ machine }, ctx) };
		},
		{ admit: admitWorking },
	);
}

/** The denial of a caller that is no agent with Work on the hypercube machine there. */
const NOT_WORKING: Admission<never> = deny(
	"hypercube: not an agent working on this hypercube machine here",
	messages.message("notAgent"),
);

/** An admitted agent's admission: one value, so an unchanged one re-admits nobody. */
const WORKING: Admission<Record<string, never>> = allow({});

/** `HypercubeTargets`' admission: an agent whose answer on `machine` in `workspace` is a hypercube machine's with Work, live. */
function admitWorking(
	{ workspace, machine }: { readonly workspace: WorkspaceId; readonly machine: HypercubeMachineId },
	principal: PiRoamPrincipal,
	self: AdmitSelf,
): Watchable<Admission<Record<string, never>>> {
	const caller = callerOfPrincipal(principal);
	if (caller.kind !== "agent") return constant(NOT_WORKING);
	const answers = givesTo(self, workspace, caller);
	return self.derive([answers], ([answers]) => {
		// `machine` is the caller's text: an inherited property of the answers object is no answer.
		const answer = Object.hasOwn(answers, machine) ? answers[machine] : undefined;
		return answer?.kind === HypercubeMachine.name && machineAvailable(caller, answer) ? WORKING : NOT_WORKING;
	});
}
