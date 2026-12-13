const assert = require("node:assert/strict");
const fs = require("node:fs");
const { registerMcp } = require("./mcp");
const exists = fs.existsSync;
fs.existsSync = () => true;
try {
	const folder = { name: "project", uri: { scheme: "file", fsPath: "/project" } };
	let provider, workspaceChanged;
	const workspace = {
		workspaceFolders: [folder],
		getConfiguration: () => ({ get: () => false }),
		onDidChangeWorkspaceFolders: fn => (workspaceChanged = fn, { dispose() {} }),
		onDidChangeConfiguration: () => ({ dispose() {} }),
	};
	class EventEmitter { constructor() { this.event = () => {}; } fire() {} dispose() {} }
	class Definition { constructor(label, command, args, env) { Object.assign(this, { label, command, args, env }); } }
	const context = { extensionPath: "/extension", subscriptions: [] };
	registerMcp({ workspace, env: { language: "fr-CA" }, EventEmitter, McpStdioServerDefinition: Definition, lm: { registerMcpServerDefinitionProvider: (id, value) => (assert.equal(id, "lugo"), provider = value, { dispose() {} }) } }, context);
	const definitions = provider.provideMcpServerDefinitions();
	assert.equal(definitions.length, 1);
	assert.deepEqual(definitions[0].args, ["--mcp", "/project"]);
	assert.equal(definitions[0].env.LUGO_MCP_TELEMETRY, "0");
	assert.equal(definitions[0].env.LUGO_MCP_LOCALE, "fr-CA");
	const registered = [], removed = [];
	registerMcp({ workspace, cursor: { mcp: { registerServer: server => registered.push(server), unregisterServer: name => removed.push(name) } } }, { extensionPath: "/extension", subscriptions: [] });
	assert.deepEqual(registered[0].server.args, ["--mcp", "/project"]);
	workspace.workspaceFolders = [];
	workspaceChanged();
	assert.deepEqual(removed, [registered[0].name]);
	// The live control file comes from the machine setting, trimmed, and is
	// withheld from an untrusted workspace and from a non-string value.
	const liveEnv = (value, trusted) => {
		let live;
		const configured = { ...workspace, isTrusted: trusted, getConfiguration: () => ({ get: key => key === "live.config" ? value : false }) };
		registerMcp({ workspace: configured, env: {}, EventEmitter, McpStdioServerDefinition: Definition, lm: { registerMcpServerDefinitionProvider: (_, p) => (live = p, { dispose() {} }) } }, { extensionPath: "/extension", subscriptions: [] });
		return live.provideMcpServerDefinitions()[0].env;
	};
	workspace.workspaceFolders = [folder];
	assert.equal(liveEnv("  /home/me/live.json ", true).LUGO_LIVE_CONFIG, "/home/me/live.json");
	assert.equal(liveEnv("/home/me/live.json", undefined).LUGO_LIVE_CONFIG, "/home/me/live.json");
	assert.equal("LUGO_LIVE_CONFIG" in liveEnv("/home/me/live.json", false), false);
	assert.equal("LUGO_LIVE_CONFIG" in liveEnv("", true), false);
	assert.equal("LUGO_LIVE_CONFIG" in liveEnv(false, true), false);
	assert.equal("LUGO_LIVE_CONFIG" in definitions[0].env, false);
	const manifest = require("./package.json");
	assert.equal(manifest.contributes.configuration[0].properties["lugo.live.config"].scope, "machine");
	assert.equal(manifest.capabilities, undefined, "the extension must stay disabled in untrusted workspaces");
} finally { fs.existsSync = exists; }
