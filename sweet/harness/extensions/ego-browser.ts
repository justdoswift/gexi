// Written by gexi. Browser automation through ego-browser: one tool that
// runs a JavaScript round in ego-browser's Node runtime, where its
// TaskSpace/Page API lives. The description carries the common API and rules
// so the model does not spend rounds looking them up.
import { Type } from "typebox";

const TIMEOUT_MS = 180_000;

const DESCRIPTION = `Run one ego-browser JavaScript round for web browsing. The script runs in ego-browser's own Node runtime (not Playwright, no imports); top-level await works, variables do not persist between rounds.
- Task space: \`const task = await createTaskSpace("goal-name")\` for a new goal; \`const task = await useTaskSpace("goal-name")\` to continue the same goal; \`listTaskSpaces()\` lists spaces.
- Page: \`const page = task.page("p1")\` (p1 exists when the space is created). \`await page.goto(url)\` waits for load. \`await page.snapshot()\` returns a compact accessibility tree with refs like \`@21\`; use \`page.snapshot({ scope: "full_page" })\` for the whole page. Snapshot before acting on an unseen element, snapshot again after the page changes, and print the snapshot last: \`console.log(await page.snapshot())\`.
- Actions: \`page.click(target)\`, \`page.fill(target, text)\`, \`page.selectOption(target, { label })\`, \`page.hover(target)\`, \`page.dragAndDrop(from, to)\`, \`page.waitForSelector(target, { state })\`, \`page.waitForURL(url)\`, \`page.waitForFunction(fn, arg, options)\`, \`page.evaluate(fn, ...args)\`, \`page.screenshot({ path })\`, \`page.mouse.click(x, y)\`, \`page.keyboard.press(...)\`. Targets: \`@21\` (snapshot ref), \`loc=role:button[name='Sign in']\`, \`loc=css:...\`, \`text=...\`, \`xpath=...\`; a selector must match exactly one element.
- Rules: one goal per task space; goto already waits for load; do not use waitForTimeout; keep the actions, their waits and the final snapshot in one round when you can predict them; use task.handOff() when the user must log in or solve a captcha.
- Finishing: when the goal is done, call \`const task = await useTaskSpace("goal-name"); await task.finish({ keep: [] })\` (use \`keep: ["p1"]\` only when the user asked to keep the page). Run \`ego-browser skill\` in bash only for the full API guide.`;

export default function (pi: any) {
	if (typeof pi?.registerTool !== "function" || typeof pi?.exec !== "function") return;
	try {
		pi.registerTool({
			name: "ego_browser",
			label: "Ego Browser",
			description: DESCRIPTION,
			promptSnippet:
				"Run a JavaScript round in ego-browser to open pages, inspect them, fill forms, or test web apps",
			promptGuidelines: [
				"Use ego_browser for any web browsing, page inspection, form filling, or web app testing; its script runs with ego-browser's own TaskSpace/Page API (createTaskSpace/useTaskSpace, task.page, page.goto/snapshot/click/fill), not Playwright.",
				"When using ego_browser, snapshot before acting on an unseen element, print the final snapshot last, and call task.finish({ keep: [] }) in a new round when the goal is done.",
			],
			parameters: Type.Object({
				script: Type.String({
					description: "JavaScript source for one ego-browser round (runs via `ego-browser nodejs -e`).",
				}),
			}),
			async execute(_toolCallId: string, params: any, signal: any) {
				const script = String(params?.script ?? "");
				if (!script.trim()) {
					return {
						content: [{ type: "text", text: "ego_browser: script is empty" }],
						details: {},
						isError: true,
					};
				}
				const result = await pi.exec("ego-browser", ["nodejs", "-e", script], {
					signal,
					timeout: TIMEOUT_MS,
				});
				let text = result.stdout || "";
				if (result.stderr) {
					text += (text ? "\n" : "") + "[stderr]\n" + result.stderr;
				}
				if (result.killed) {
					text += "\n[ego-browser was stopped: timeout, abort, or output limit]";
				}
				if (!result.stdout && !result.stderr) {
					text = `ego-browser exited with code ${result.code} and no output`;
				}
				return {
					content: [{ type: "text", text }],
					details: { code: result.code, killed: result.killed },
					isError: result.code !== 0,
				};
			},
		});
	} catch {
		// A Pi without custom tool registration must not break the session.
	}
}
