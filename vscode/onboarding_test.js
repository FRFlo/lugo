const assert = require("node:assert/strict");
const { setup, registerOnboarding } = require("./onboarding");

function mock(responses) {
	const updates = [], commands = [], registered = [];
	const vscode = {
		ConfigurationTarget: { Global: 1 },
		workspace: { getConfiguration: () => ({ inspect: key => ({ defaultValue: key !== "diagnostics.typeCheck" && key !== "features.formatOpinionated" }), update: async (...args) => updates.push(args) }) },
		window: {
			showQuickPick: async items => responses.shift()(items),
			showInformationMessage: async () => {},
		},
		commands: { executeCommand: async (...args) => commands.push(args), registerCommand: (...args) => { registered.push(args); return {}; } },
	};
	return { vscode, updates, commands, registered };
}

(async () => {
	const keep = items => items.filter(item => item.picked);
	let m = mock([keep, keep, items => items[0]]);
	await setup(m.vscode);
	assert.deepEqual(m.updates, []);

	m = mock([items => items.filter(item => item.picked && item.key !== "diagnostics.undefinedGlobals"), keep, items => items[1]]);
	await setup(m.vscode);
	assert.deepEqual(m.updates, [["diagnostics.undefinedGlobals", false, 1]]);
	assert.deepEqual(m.commands, [["workbench.action.openSettings", "@ext:FRFlo.lugo-vscode-fivem-enhanced"]]);

	m = mock([() => [], () => undefined]);
	await setup(m.vscode);
	assert.deepEqual(m.updates, []);

	m = mock([]);
	registerOnboarding(m.vscode, { subscriptions: [], globalState: { get: () => true } });
	assert.equal(m.registered[0][0], "lugo.setup");
	console.log("ok - onboarding preserves settings, applies choices and cancels safely");
})().catch(error => { console.error(error); process.exitCode = 1; });
