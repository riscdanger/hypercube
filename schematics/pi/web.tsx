// The hypercube machine on the page: the kind's title and icon, its Make form and its Settings part, and its texts.

import { defineFacet, Translations } from "@earendil-works/pi-roam/v1";
import { ComputerIcon, thingPage } from "@earendil-works/pi-roam/v1/web";
import { HypercubeMachine } from "./contract.ts";
import { HypercubeMachineMake } from "./make.tsx";
import { messages } from "./messages.ts";
import { HypercubeMachineSettings } from "./settings.tsx";

export default defineFacet((_host, self) => {
	thingPage(self, HypercubeMachine, {
		title: messages.message("kindTitle"),
		icon: ComputerIcon,
		views: [],
		configuration: true,
		make: { component: HypercubeMachineMake },
		settings: { component: HypercubeMachineSettings },
	});
	self.contribute(Translations, messages.translations);
});
