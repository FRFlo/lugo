const assert = require("node:assert/strict");
const vm = require("node:vm");
const { registerOnboarding, settings, validValue, page } = require("./onboarding");
const { createTranslator } = require("./localization");

(async () => {
	const config = {
		inspect: key => ({ defaultValue: key === "diagnostics.undefinedGlobals", globalValue: key === "diagnostics.typeCheck" ? true : undefined }),
		update: async (...args) => updates.push(args),
	};
	const updates = [], registered = [], panels = [];
	let receive;
	const vscode = {
		ConfigurationTarget: { Global: 1 }, ViewColumn: { Active: 1 },
		workspace: { getConfiguration: () => config },
		commands: { registerCommand: (id, handler) => { registered.push([id, handler]); return {}; } },
		window: {
			createWebviewPanel: () => { const p = { webview: { cspSource: "vscode-webview:", onDidReceiveMessage: fn => { receive = fn; }, postMessage: async msg => { p.message = msg; } }, onDidDispose: fn => { p.onDispose = fn; }, dispose: () => { p.disposed = true; p.onDispose(); }, reveal: () => { p.revealed = true; } }; panels.push(p); return p; },
			showInformationMessage: async () => {},
		},
	};
	const groups = settings(config);
	const frenchGroups = settings(config, createTranslator("fr"));
	assert.ok(groups.every(group => !/^%.*%$/.test(group.title)));
	assert.ok(frenchGroups.every(group => group.items.every(item => !/^%.*%$/.test(item.description))));
	assert.equal(frenchGroups[0].items.find(item => item.key === "workspace.maxFileSizeMB").description, createTranslator("fr")("setting.lugo.workspace.maxFileSizeMB"));
	assert.equal(groups.flatMap(g => g.items).find(i => i.key === "diagnostics.typeCheck").value, true);
	assert.equal(groups.flatMap(g => g.items).length, Object.keys(require("./package.json").contributes.configuration.reduce((all, g) => Object.assign(all, g.properties), {})).length);
	const html = page(groups, "testnonce", "vscode-webview:");
	assert.match(html, /Content-Security-Policy/);
	new vm.Script(html.match(/<script nonce="testnonce">([\s\S]*)<\/script>/)[1]);
	assert.equal(validValue({ type: "integer", minimum: 1 }, 0), false);
	assert.equal(validValue({ type: "array", items: { type: "string" } }, [3]), false);
	registerOnboarding(vscode, { subscriptions: [], globalState: { get: () => true } });
	assert.equal(registered[0][0], "lugo.setup");
	registered[0][1](); registered[0][1]();
	assert.equal(panels.length, 1);
	assert.equal(panels[0].revealed, true);
	await receive({ type: "save", changes: { "workspace.maxFileSizeMB": 0 } });
	assert.match(panels[0].message.message, /Invalid value/);
	assert.deepEqual(updates, []);
	await receive({ type: "save", changes: { "diagnostics.typeCheck": false } });
	assert.deepEqual(updates, [["diagnostics.typeCheck", false, 1]]);
	assert.equal(panels[0].disposed, true);
	console.log("ok - onboarding tab exposes settings, validates changes and reuses its panel");
})().catch(error => { console.error(error); process.exitCode = 1; });
