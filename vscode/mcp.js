const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const crypto = require("node:crypto");
const { storeFor, writeSnapshot, clearSnapshot } = require("./mcp_sync");
const { createApplyBridge } = require("./mcp_apply");

function registerMcp(vscode, context, getOptions) {
	const ext = os.platform() === "win32" ? ".exe" : "";
	const command = path.join(context.extensionPath, "bin", `lugo-${os.platform()}-${os.arch()}${ext}`);
	if (!fs.existsSync(command)) return;
	const folders = () => (vscode.workspace.workspaceFolders || []).filter(folder => folder.uri.scheme === "file");
	const applyBridges = new Map();
	const bridgeFor = folder => {
		const root = path.resolve(folder.uri.fsPath);
		if (!applyBridges.has(root)) {
			try { applyBridges.set(root, createApplyBridge(vscode, root, storeFor(root).dir)); } catch { return null; }
		}
		return applyBridges.get(root);
	};
	const syncFor = folder => {
		const root = folder.uri.fsPath;
		const openDocuments = (vscode.workspace.textDocuments || []).filter(document =>
			document.languageId === "lua"
		);
		const documents = openDocuments.filter(document =>
			document.uri?.scheme === "file" && document.languageId === "lua" &&
			relativeDocument(root, document.uri.fsPath) !== null
		).map(document => ({ path: document.uri.fsPath, text: document.getText(), version: document.version }));
		// Untitled documents have no containing workspace. Assign them to the
		// first workspace folder so exactly one MCP root owns each buffer.
		if (path.resolve(folders()[0]?.uri.fsPath || root) === path.resolve(root)) {
			documents.push(...openDocuments.filter(document => document.uri?.scheme === "untitled")
				.map(document => ({ uri: document.uri.toString(), languageId: document.languageId, text: document.getText(), version: document.version })));
		}
		return writeSnapshot(root, documents);
	};
	const relativeDocument = (root, file) => {
		const relative = path.relative(path.resolve(root), path.resolve(file));
		return relative && relative !== ".." && !relative.startsWith(`..${path.sep}`) && !path.isAbsolute(relative) ? relative : null;
	};
	let previousRoots = new Set();
	const refreshSnapshots = () => {
		if (!Array.isArray(vscode.workspace.textDocuments)) return;
		const currentRoots = new Set(folders().map(folder => path.resolve(folder.uri.fsPath)));
		for (const root of previousRoots) if (!currentRoots.has(root)) clearSnapshot(root);
		for (const folder of folders()) syncFor(folder);
		previousRoots = currentRoots;
	};
	refreshSnapshots();
	for (const event of [vscode.workspace.onDidOpenTextDocument, vscode.workspace.onDidChangeTextDocument, vscode.workspace.onDidCloseTextDocument]) {
		if (event) context.subscriptions.push(event.call(vscode.workspace, refreshSnapshots));
	}
	if (vscode.workspace.onDidChangeWorkspaceFolders) context.subscriptions.push(vscode.workspace.onDidChangeWorkspaceFolders(refreshSnapshots));
	// The file lets an agent control a server and start programs: it comes from
	// the machine-scoped setting only. An untrusted workspace turns everything off,
	// including the file that the guided setup wrote in the home directory.
	const liveConfig = () => {
		const value = vscode.workspace.isTrusted === false ? "off" : vscode.workspace.getConfiguration("lugo").get("live.config");
		return typeof value === "string" ? value.trim() : "";
	};
	const optionsFor = folder => {
		try {
			const options = getOptions ? getOptions(folder.uri) : { telemetryEnabled: vscode.workspace.getConfiguration("lugo", folder.uri).get("telemetry.enabled") !== false };
			const sync = storeFor(folder.uri.fsPath);
			const syncDirs = Object.fromEntries(folders().map(item => [path.resolve(item.uri.fsPath), storeFor(item.uri.fsPath).dir]));
			const endpoints = Object.fromEntries(folders().map(item => [path.resolve(item.uri.fsPath), bridgeFor(item)?.endpointFile]).filter(([, value]) => value));
			const bridge = endpoints[path.resolve(folder.uri.fsPath)];
			return { LUGO_MCP_LOCALE: vscode.env?.language || "en", LUGO_MCP_TELEMETRY: options.telemetryEnabled === false ? "0" : "1", LUGO_MCP_OPTIONS: JSON.stringify(options), LUGO_MCP_WORKSPACE_FOLDERS: JSON.stringify(folders().map(item => item.uri.fsPath)), LUGO_MCP_UNTITLED_ROOT: path.resolve(folders()[0]?.uri.fsPath || folder.uri.fsPath), LUGO_MCP_SYNC_DIR: sync.dir, LUGO_MCP_SYNC_DIRS: JSON.stringify(syncDirs), LUGO_MCP_APPLY_ENDPOINTS: JSON.stringify(endpoints), ...(liveConfig() ? { LUGO_LIVE_CONFIG: liveConfig() } : {}), ...(bridge ? { LUGO_MCP_APPLY_ENDPOINT: bridge } : {}) };
		} catch {
			return { LUGO_MCP_LOCALE: vscode.env?.language || "en", LUGO_MCP_TELEMETRY: "0", LUGO_MCP_OPTIONS: "{}", LUGO_LIVE_CONFIG: "off" };
		}
	};
	context.subscriptions.push({ dispose: () => { for (const bridge of applyBridges.values()) void bridge.close(); applyBridges.clear(); } });

	if (vscode.cursor?.mcp) {
		const registered = new Set();
		const refresh = () => {
			for (const name of registered) vscode.cursor.mcp.unregisterServer(name);
			registered.clear();
			for (const folder of folders()) {
				const name = `lugo-${crypto.createHash("sha256").update(folder.uri.fsPath).digest("hex").slice(0, 12)}`;
				vscode.cursor.mcp.registerServer({ name, server: { command, args: ["--mcp", folder.uri.fsPath], env: optionsFor(folder) } });
				registered.add(name);
			}
		};
		refresh();
		context.subscriptions.push({ dispose: () => { for (const name of registered) vscode.cursor.mcp.unregisterServer(name); } });
		context.subscriptions.push(vscode.workspace.onDidChangeWorkspaceFolders(refresh));
		context.subscriptions.push(vscode.workspace.onDidChangeConfiguration(event => { if (event.affectsConfiguration("lugo") || event.affectsConfiguration("files.exclude") || event.affectsConfiguration("search.exclude")) refresh(); }));
	} else if (vscode.lm?.registerMcpServerDefinitionProvider && vscode.McpStdioServerDefinition) {
		const changed = new vscode.EventEmitter();
		context.subscriptions.push(changed, vscode.workspace.onDidChangeWorkspaceFolders(() => changed.fire()),
			vscode.workspace.onDidChangeConfiguration(event => { if (event.affectsConfiguration("lugo") || event.affectsConfiguration("files.exclude") || event.affectsConfiguration("search.exclude")) changed.fire(); }),
			vscode.lm.registerMcpServerDefinitionProvider("lugo", {
				onDidChangeMcpServerDefinitions: changed.event,
				provideMcpServerDefinitions: () => folders().map(folder => new vscode.McpStdioServerDefinition(`Lugo: ${folder.name}`, command, ["--mcp", folder.uri.fsPath], optionsFor(folder))),
			}));
	}
}

module.exports = { registerMcp };
