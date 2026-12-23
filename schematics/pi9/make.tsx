// The hypercube machine's Make form, as rows under the make step's frame (`MakeProps`): the project folder on this
// device, the schematic (pi9 without one) and the hypercube directory (none: $HYPERCUBE). The name it proposes is the
// project folder's own: the last part of the path.

import { Field, Input, Stack } from "@earendil-works/elanor-react";
import { type MakeProps, useMakeState, useMessages } from "@earendil-works/pi-roam/v1/web";
import { useState } from "react";
import type { HypercubeMachineInput } from "./contract.ts";
import { messages } from "./messages.ts";

/** The schematic a machine gets when none is named: the machine Pi's agents' tools run in. */
const DEFAULT_SCHEMATIC = "pi9";

/** The form: see the file's head. */
export function HypercubeMachineMake({ onState, blocked, prefill }: MakeProps<HypercubeMachineInput>) {
	const { t } = useMessages(messages);
	const [project, setProject] = useState(prefill?.project ?? "");
	const [schematic, setSchematic] = useState(prefill?.schematic ?? DEFAULT_SCHEMATIC);
	const [directory, setDirectory] = useState(prefill?.directory ?? "");
	const wanted = project.trim();
	const named = schematic.trim() === "" ? DEFAULT_SCHEMATIC : schematic.trim();
	const where = directory.trim();
	useMakeState(
		onState,
		() =>
			wanted === "" || !wanted.startsWith("/")
				? { kind: "missing", line: t("projectMissing") }
				: {
						kind: "ready",
						name: lastPart(wanted),
						input: { project: wanted, schematic: named, directory: where === "" ? null : where },
					},
		[wanted, named, where, t],
	);
	return (
		<Stack align="stretch" data-hypercube-machine-make gap="small">
			<Field.Root invalid={wanted !== "" && !wanted.startsWith("/")}>
				<Field.Label>{t("project")}</Field.Label>
				<Input
					autoComplete="off"
					data-hypercube-project
					disabled={blocked}
					onValueChange={setProject}
					value={project}
				/>
				<Field.Description>{t("projectHint")}</Field.Description>
			</Field.Root>
			<Field.Root>
				<Field.Label>{t("schematic")}</Field.Label>
				<Input
					autoComplete="off"
					data-hypercube-schematic
					disabled={blocked}
					onValueChange={setSchematic}
					value={schematic}
				/>
				<Field.Description>{t("schematicHint")}</Field.Description>
			</Field.Root>
			<Field.Root>
				<Field.Label>{t("directory")}</Field.Label>
				<Input
					autoComplete="off"
					data-hypercube-directory
					disabled={blocked}
					onValueChange={setDirectory}
					value={directory}
				/>
				<Field.Description>{t("directoryHint")}</Field.Description>
			</Field.Root>
		</Stack>
	);
}

/** The last part of a path, its trailing slashes left out: the name the form proposes. */
function lastPart(path: string): string {
	return path.replace(/\/+$/, "").split("/").pop() ?? "";
}
