// The hypercube machine kind on the server: an Editor makes one (its project, schematic pi by default, no directory),
// Edit reads and configures its fields, a Viewer reads none of it, and the store clears with the thing.

import assert from "node:assert/strict";
import { afterEach, beforeEach, it } from "node:test";
import { fileURLToPath } from "node:url";
import { BACKGROUND_CONTEXT as context, type PiRoamPrincipal, until, Workspace } from "@earendil-works/pi-roam/v1";
import { builtInPlugin, type KindServer, kindServer, pluginFacet, within } from "@earendil-works/pi-roam/v1/testing";
import { HypercubeMachine, type HypercubeMachineId, type HypercubeMachineInput } from "../contract.ts";
import { hypercubePlugin } from "../plugin.ts";
import serverFacet from "../server.ts";

const ROOT = fileURLToPath(new URL("../", import.meta.url));

// The environments plugin serves the keeper and the machine registries the kind works with: its connector and
// `reconnectMachine`.
const environments = await pluginFacet(builtInPlugin("environments"), "server", context);

let k: KindServer<typeof HypercubeMachine>;
beforeEach(async () => {
	k = await kindServer({ name: hypercubePlugin.name, root: ROOT, server: serverFacet }, HypercubeMachine, context, [
		environments,
	]);
});
afterEach(() => k.close());

/** Makes a machine in Pi as `who` (Editor there), with `input`. */
async function made(who: PiRoamPrincipal, input: unknown): Promise<HypercubeMachineId> {
	return k.host.root(
		async (ctx) => {
			const pi = await ctx.get(Workspace, { workspace: k.pi });
			await until(pi.state, () => pi.makeThing !== undefined, within("Make in Pi", ctx));
			const args = { kind: HypercubeMachine.name, name: "proj", input } as unknown as Parameters<
				NonNullable<typeof pi.makeThing>
			>[0];
			return (await pi.makeThing!(args, ctx)).thing as HypercubeMachineId;
		},
		context,
		{ principal: who },
	);
}

it("makes as an Editor: its project, schematic pi9 without one, no directory", async () => {
	const ann = await k.person("Ann");
	const machine = await made(ann, { project: "/tmp/proj", schematic: "pi9", directory: null });
	await k.holding(ann, k.pi, machine, async (ref, ctx) => {
		await until(ref.project!, (p) => p === "/tmp/proj", within("the project", ctx));
		assert.equal(ref.schematic!.value, "pi9");
		assert.equal(ref.directory!.value, null);
		assert.equal(ref.problem!.value, null);
	});
});

it("configures what is given and leaves the rest as it is", async () => {
	const ann = await k.person("Ann");
	const machine = await made(ann, { project: "/tmp/proj", schematic: "pi9" } satisfies HypercubeMachineInput);
	await k.holding(ann, k.pi, machine, async (ref, ctx) => {
		await until(ref.project!, (p) => p === "/tmp/proj", within("the project", ctx));
		await ref.configure!({ schematic: "shell" }, ctx);
		await until(ref.schematic!, (s) => s === "shell", within("the schematic", ctx));
		assert.equal(ref.project!.value, "/tmp/proj");
		assert.equal(ref.directory!.value, null);
		await ref.configure!({ directory: "/Users/me/hypercube" }, ctx);
		await until(ref.directory!, (d) => d === "/Users/me/hypercube", within("the directory", ctx));
		await ref.configure!({ directory: null }, ctx);
		await until(ref.directory!, (d) => d === null, within("the directory cleared", ctx));
		assert.equal(ref.schematic!.value, "shell");
	});
});

it("shows a Viewer nothing of Edit", async () => {
	const ann = await k.person("Ann");
	const machine = await made(ann, { project: "/tmp/proj" });
	const leo = await k.person("Leo");
	await k.role(k.pi, machine, { kind: "person", person: leo.person }, "viewer");
	await k.holding(leo, k.pi, machine, async (ref) => {
		assert.equal(ref.project, undefined);
		assert.equal(ref.schematic, undefined);
		assert.equal(ref.directory, undefined);
		assert.equal(ref.problem, undefined);
		assert.equal(ref.configure, undefined);
		assert.notEqual(ref.status, undefined);
	});
});
