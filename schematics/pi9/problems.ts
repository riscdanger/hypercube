// What a failed start of a hypercube machine says to a person: plain words, with what happened as the details.
// Never "exited N" as the message: an unknown failure says the machine couldn't be started, its words in the details.

import { isChordError, type MessageData, type Problem } from "@earendil-works/pi-roam/v1";
import { messages } from "./messages.ts";

/** The problem `error` is, a failure of a connection to a hypercube machine or of what prepares it. */
export function problemOf(error: unknown): Problem {
	const text = error instanceof Error ? error.message : String(error);
	return { message: messageOf(error), details: text.trim() };
}

/** The plain words for `error`. */
function messageOf(error: unknown): MessageData {
	// A refusal of our own carries its message already.
	const own = isChordError(error)
		? (error.details as { readonly message?: MessageData } | undefined)?.message
		: undefined;
	return own ?? messages.message("unreachable");
}
