// The hypercube machine's Settings part, for Edit: its project folder, schematic and hypercube directory in one form
// (Save writes what changed), and the last problem starting it. Shown from above it is read only: words, nothing to
// press. A person without Edit sees none of it.

import { Button, Field, Input, Stack, Text } from "@earendil-works/elanor-react";
import {
	ErrorLine,
	type ThingSettingsProps,
	useAction,
	useMessages,
	useMessageText,
	useWatch,
} from "@earendil-works/pi-roam/v1/web";
import { useState } from "react";
import type { HypercubeMachine } from "./contract.ts";
import { messages } from "./messages.ts";

/** The Settings part: see the file's head. */
export function HypercubeMachineSettings({ held, readOnly }: ThingSettingsProps<typeof HypercubeMachine>) {
	const edit = held.can.edit;
	const project = useWatch(edit?.project);
	const schematic = useWatch(edit?.schematic);
	const directory = useWatch(edit?.directory);
	const problem = useWatch(edit?.problem);
	const { t } = useMessages(messages);
	const say = useMessageText();
	const action = useAction(held);
	// What the person typed and the server hasn't taken yet; undefined: the field follows the machine as it is now.
	const [projectDraft, setProjectDraft] = useState<string>();
	const [schematicDraft, setSchematicDraft] = useState<string>();
	const [directoryDraft, setDirectoryDraft] = useState<string>();
	// Edit is people's: without it (or before the values are read) the part draws nothing.
	if (edit === undefined || project === undefined || schematic === undefined || directory === undefined) return null;

	const nextProject = projectDraft === undefined ? undefined : projectDraft.trim();
	const nextSchematic = schematicDraft === undefined ? undefined : schematicDraft.trim();
	const typedDirectory = directoryDraft === undefined ? undefined : directoryDraft.trim();
	const nextDirectory = typedDirectory === undefined ? undefined : typedDirectory === "" ? null : typedDirectory;
	// The change to write: what was typed that differs from the machine now; a field not typed is none.
	const change = {
		...(nextProject !== undefined && nextProject !== project ? { project: nextProject } : {}),
		...(nextSchematic !== undefined && nextSchematic !== schematic ? { schematic: nextSchematic } : {}),
		...(nextDirectory !== undefined && nextDirectory !== directory ? { directory: nextDirectory } : {}),
	};
	const dirty = Object.keys(change).length > 0;
	const save = async () => {
		if (!dirty) {
			setProjectDraft(undefined);
			setSchematicDraft(undefined);
			setDirectoryDraft(undefined);
			return;
		}
		// A save while a save is out runs nothing (`busy`): the fields stay for the next press.
		const result = await action.run((ctx) => edit.configure(change, ctx));
		if (result.kind !== "done") return;
		// Taken: the fields follow the machine again, unless the person typed on since.
		setProjectDraft((now) => (now === projectDraft ? undefined : now));
		setSchematicDraft((now) => (now === schematicDraft ? undefined : now));
		setDirectoryDraft((now) => (now === directoryDraft ? undefined : now));
	};
	return (
		<Stack align="stretch" data-hypercube-settings gap="small">
			{readOnly ? (
				<Stack align="stretch" data-hypercube-values gap="xSmall">
					<Text>{`${t("project")}: ${project}`}</Text>
					<Text>{`${t("schematic")}: ${schematic}`}</Text>
					<Text>{`${t("directory")}: ${directory ?? "$HYPERCUBE"}`}</Text>
				</Stack>
			) : (
				<>
					<Field.Root invalid={nextProject !== undefined && !nextProject.startsWith("/")}>
						<Field.Label>{t("project")}</Field.Label>
						<Input
							autoComplete="off"
							data-hypercube-project
							disabled={action.pending}
							onValueChange={setProjectDraft}
							value={projectDraft ?? project}
						/>
						<Field.Description>{t("projectHint")}</Field.Description>
					</Field.Root>
					<Field.Root>
						<Field.Label>{t("schematic")}</Field.Label>
						<Input
							autoComplete="off"
							data-hypercube-schematic
							disabled={action.pending}
							onValueChange={setSchematicDraft}
							value={schematicDraft ?? schematic}
						/>
						<Field.Description>{t("schematicHint")}</Field.Description>
					</Field.Root>
					<Field.Root>
						<Field.Label>{t("directory")}</Field.Label>
						<Input
							autoComplete="off"
							data-hypercube-directory
							disabled={action.pending}
							onValueChange={setDirectoryDraft}
							value={directoryDraft ?? directory ?? ""}
						/>
						<Field.Description>{t("directoryHint")}</Field.Description>
					</Field.Root>
					<Button data-hypercube-save disabled={!dirty || action.pending} onClick={save} pending={action.pending}>
						{t("save")}
					</Button>
					<ErrorLine text={action.error} />
				</>
			)}
			{problem === undefined || problem === null ? null : (
				<Stack align="stretch" data-hypercube-problem gap="xSmall">
					<Text>{`${t("problem")}: ${say(problem.message)}`}</Text>
					{problem.details === "" ? null : <Text>{problem.details}</Text>}
				</Stack>
			)}
		</Stack>
	);
}
