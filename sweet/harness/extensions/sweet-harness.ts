// Written by gexi. The sweet harness: small, additive Pi extensions that
// give sweet its own behavior without forking Pi. Sweet loads each file in
// this folder with `-e`; an extension must only use Pi's documented
// extension API, so updating Pi keeps working. Anything that fails to
// register is skipped instead of breaking the session.
export const HARNESS_VERSION = "0.0.1";

export default function (pi: any) {
	// Feature-detect before registering, so a Pi update that drops or
	// changes an API leaves sweet running without this extension.
	if (typeof pi?.registerCommand !== "function") return;

	pi.registerCommand("harness", {
		description: "Show the sweet harness version",
		handler: async (_args: string, ctx: any) => {
			ctx?.ui?.notify?.("sweet harness " + HARNESS_VERSION, "info");
		},
	});
}
