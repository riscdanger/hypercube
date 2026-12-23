// The hypercube machine kind (`autonaut.hypercube.machine`): a machine Pi's agents' tools run in, which hypercube
// makes from a schematic on a project folder. The plan hypercube makes is the permission system: the machine sees the
// project at /mnt/term/cwd and its own home, and the network the schematic and the project's cube allow. The model, the
// session and Pi's keys stay on the host. Data only: every facet imports it.

import {
	described,
	editor,
	type IdOf,
	method,
	nul,
	obj,
	opt,
	Problem,
	type Static,
	str,
	union,
} from "@earendil-works/pi-roam/v1";
import { Machine } from "@earendil-works/pi-roam/v1/environments";
import { messages } from "./messages.ts";
import { hypercubePlugin } from "./plugin.ts";

// The plugin's message catalog, for translations (`translations`).
export { messages } from "./messages.ts";

/** A schematic's name: a file `schematics/NAME.star`, or a directory `schematics/NAME/` of plans, in the hypercube directory. */
export const SchematicName = described(
	str({ min: 1, max: 100, pattern: "^[a-z0-9][a-z0-9-]*$" }),
	"A hypercube schematic: schematics/NAME.star or schematics/NAME/ in the hypercube directory",
);

/** A project folder on the server's machine: an absolute path. */
export const ProjectPath = described(
	str({ min: 1, max: 4096, pattern: "^/" }),
	"The project's folder on the server's machine, absolute: hypercube starts on it, and the machine sees it at /mnt/term/cwd",
);

/** A hypercube directory: one holding `schematics/`. An absolute path. */
export const DirectoryPath = described(
	str({ min: 1, max: 4096, pattern: "^/" }),
	"The hypercube directory, which holds schematics/: $HYPERCUBE when left out",
);

/** The machine's directory setting: a hypercube directory, or null for $HYPERCUBE. */
export const DirectoryChoice = union([DirectoryPath, nul()]);

/** What a make hands over: the project, the schematic (pi9 without one) and the hypercube directory (none: $HYPERCUBE). */
export const HypercubeMachineInput = obj({
	project: ProjectPath,
	schematic: opt(SchematicName),
	directory: opt(DirectoryChoice),
});

/** What a make hands over (see `HypercubeMachineInput`). */
export type HypercubeMachineInput = Static<typeof HypercubeMachineInput>;

/**
 * A hypercube machine: its project, its schematic, its hypercube directory (null: $HYPERCUBE), and the last problem
 * starting it (null: it started, or wasn't reached yet).
 */
export const HypercubeMachine = hypercubePlugin.thing("machine", {
	implements: Machine,
	version: 1,
	make: { atLeast: editor, for: "people" },
	state: {
		project: ProjectPath,
		schematic: SchematicName,
		directory: DirectoryChoice,
		problem: union([Problem, nul()]),
	},
	methods: {
		/**
		 * Changes what is given; a field left out stays as it is, and a null directory means $HYPERCUBE. A change starts
		 * the machine's connections over.
		 */
		configure: method(
			obj({ project: opt(ProjectPath), schematic: opt(SchematicName), directory: opt(DirectoryChoice) }),
			nul(),
		),
	},
	ticks: {
		edit: {
			label: messages.message("tickEdit"),
			for: "people",
			gives: ["project", "schematic", "directory", "problem", "configure"],
			atLeast: editor,
		},
	},
	input: HypercubeMachineInput,
});

/** A hypercube machine's id. */
export type HypercubeMachineId = IdOf<typeof HypercubeMachine>;

/** A hypercube machine's id as a schema (see `HypercubeMachine`). */
export const HypercubeMachineId = str<HypercubeMachineId>();
