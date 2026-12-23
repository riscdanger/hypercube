// The plugin's texts people read: its kind's and fields' titles, its ticks' labels, and why a machine won't start.

import { hypercubePlugin } from "./plugin.ts";

export const messages = hypercubePlugin.messages({
	en: {
		kindTitle: "Hypercube machine",
		tickEdit: "Edit",
		project: "Project folder",
		projectHint:
			"An absolute path on this device: hypercube starts on it, and the machine works in it at /mnt/term/cwd.",
		projectMissing: "Enter the project's folder: an absolute path.",
		schematic: "Schematic",
		schematicHint:
			"A hypercube schematic: schematics/NAME.star in the hypercube directory. pi9 is the machine Pi's agents' tools run in.",
		directory: "Hypercube directory",
		directoryHint: "A hypercube checkout, which holds schematics/. Empty: $HYPERCUBE.",
		save: "Save",
		saved: "Saved.",
		problem: "Problem",
		unreachable: "The machine could not be started.",
		notAgent: "Only a session's agent working on this machine here can reach it.",
	},
	de: {
		kindTitle: "Hypercube-Maschine",
		tickEdit: "Bearbeiten",
		project: "Projektordner",
		projectHint:
			"Ein absoluter Pfad auf diesem Gerät: hypercube startet darauf, und die Maschine arbeitet darin unter /mnt/term/cwd.",
		projectMissing: "Gib den Ordner des Projekts an: einen absoluten Pfad.",
		schematic: "Schema",
		schematicHint:
			"Ein hypercube-Schema: schematics/NAME.star im hypercube-Verzeichnis. pi9 ist die Maschine, in der die Werkzeuge der Agenten laufen.",
		directory: "hypercube-Verzeichnis",
		directoryHint: "Ein hypercube-Checkout mit schematics/. Leer: $HYPERCUBE.",
		save: "Speichern",
		saved: "Gespeichert.",
		problem: "Problem",
		unreachable: "Die Maschine konnte nicht gestartet werden.",
		notAgent: "Nur der Agent einer Sitzung, der hier auf dieser Maschine arbeitet, erreicht sie.",
	},
});
