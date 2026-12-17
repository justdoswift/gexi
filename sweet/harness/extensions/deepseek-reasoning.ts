// Written by gexi. DeepSeek models degenerate into reasoning loops when a
// harness replays old reasoning_content back to them: the model sees its own
// earlier deliberation as the immediate prefix and keeps going. Pi echoes
// every assistant thinking block when the endpoint is not in its built-in
// DeepSeek catalog (a local gateway such as magpie, for one), and it
// forwards the "max" effort unchanged. This extension removes the replayed
// reasoning from history and caps the effort, for DeepSeek models only.
const REASONING_FIELDS = ["reasoning_content", "reasoning", "reasoning_text"];
const MAX_EFFORT = "high";

function isDeepSeek(payload: any): boolean {
	const model = String(payload?.model ?? "");
	const baseUrl = String(payload?.base_url ?? "");
	return /deepseek/i.test(model) || /deepseek/i.test(baseUrl);
}

export default function (pi: any) {
	if (typeof pi?.on !== "function") return;
	pi.on("before_provider_request", (event: any) => {
		const payload = event?.payload;
		if (!payload || !isDeepSeek(payload)) return;
		let changed = false;
		const messages = Array.isArray(payload.messages) ? payload.messages : [];
		for (const msg of messages) {
			if (!msg || msg.role !== "assistant") continue;
			for (const field of REASONING_FIELDS) {
				if (field in msg) {
					delete msg[field];
					changed = true;
				}
			}
		}
		if (payload.reasoning_effort === "max" || payload.reasoning_effort === "xhigh") {
			payload.reasoning_effort = MAX_EFFORT;
			changed = true;
		}
		if (changed) return payload;
	});
}
