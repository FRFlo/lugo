const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { createApplyBridge } = require("./mcp_apply");

async function run() {
	let text = "return 1\n", version = 4, textB = "return 8\n", versionB = 2, accepted = true, delayApply = false, applyCalls = 0;
	const root = fs.mkdtempSync(path.join(os.tmpdir(), "lugo-apply-test-"));
	fs.writeFileSync(path.join(root, "main.lua"), "return 1\n");
	const document = { uri: { fsPath: path.join(root, "main.lua"), scheme: "file" }, languageId: "lua", get version() { return version; }, getText: () => text };
	fs.writeFileSync(path.join(root, "b.lua"), textB);
	const documentB = { uri: { fsPath: path.join(root, "b.lua"), scheme: "file" }, languageId: "lua", get version() { return versionB; }, getText: () => textB };
	const vscode = {
		Uri: { file: fsPath => ({ fsPath, scheme: "file" }) },
		Range: class { constructor(...values) { this.values = values; } },
		WorkspaceEdit: class { constructor() { this.entries = []; } replace(uri, range, value) { this.entries.push({ uri, range, text: value }); } },
		workspace: {
			textDocuments: [document, documentB],
			openTextDocument: async uri => uri.fsPath.endsWith("b.lua") ? documentB : document,
			applyEdit: async edit => {
				applyCalls++;
				if (delayApply) await new Promise(resolve => setTimeout(resolve, 75));
				if (!accepted) return false;
				for (const replacement of edit.entries) {
					if (replacement.uri.fsPath.endsWith("b.lua")) { textB = replacement.text; versionB++; }
					else { text = replacement.text; version++; }
				}
				return true;
			},
		},
	};
	const bridge = createApplyBridge(vscode, root, path.join(root, ".sync"));
	try {
		const result = await bridge.apply({ operationId: "0123456789abcdef0123456789abcdee", path: "main.lua", version: 4, sourceHash: bridge.hash("return 1\n"), text: "return 2\n" });
		assert.equal(result.version, 5);
		assert.equal(result.sourceHash, bridge.hash("return 2\n"));
		assert.equal(result.state, "applied");
		assert.ok(result.operationId);
		assert.equal((await bridge.status(result.operationId)).state, "applied");
		delayApply = true;
		const input = { operationId: "0123456789abcdef0123456789abcdef", path: "main.lua", version: 5, sourceHash: bridge.hash(text), text: "return 2\n" };
		const first = bridge.apply(input);
		const duplicate = bridge.apply(input);
		let pending;
		for (let attempt = 0; attempt < 20; attempt++) {
			pending = await bridge.status(input.operationId);
			if (pending.state === "pending") break;
			await new Promise(resolve => setTimeout(resolve, 5));
		}
		assert.equal(pending.state, "pending");
		const [firstResult, duplicateResult] = await Promise.all([first, duplicate]);
		assert.deepEqual(duplicateResult, firstResult);
		assert.equal(firstResult.state, "applied");
		assert.equal(text, "return 2\n");
		const beforeCalls = applyCalls;
		await assert.rejects(bridge.apply({ operationId: "3123456789abcdef0123456789abcdef", files: [
			{ path: "main.lua", version, sourceHash: bridge.hash(text), text: "return 5\n" },
			{ path: "b.lua", version: 99, sourceHash: bridge.hash(textB), text: "return 9\n" },
		] }), /version mismatch/);
		assert.equal(applyCalls, beforeCalls);
		assert.equal(text, "return 2\n");
		const batch = await bridge.apply({ operationId: "4123456789abcdef0123456789abcdef", files: [
			{ path: "main.lua", version, sourceHash: bridge.hash(text), text: "return 5\n" },
			{ path: "b.lua", version: 2, sourceHash: bridge.hash(textB), text: "return 9\n" },
		] });
		assert.equal(batch.files.length, 2);
		assert.equal(applyCalls, beforeCalls + 1);
		assert.equal(text, "return 5\n");
		assert.equal(textB, "return 9\n");
		accepted = false;
		await assert.rejects(bridge.apply({ operationId: "1123456789abcdef0123456789abcdef", path: "main.lua", version, sourceHash: bridge.hash(text), text: "return 3\n" }), /refused/);
		await assert.rejects(bridge.apply({ operationId: "2123456789abcdef0123456789abcdef", path: "main.lua", version: 4, sourceHash: bridge.hash(text), text: "return 3\n" }), /version/);
		for (let i = 0; i < 128; i++) {
			await assert.rejects(bridge.apply({ operationId: i.toString(16).padStart(32, "0"), path: "main.lua", version: 0, sourceHash: bridge.hash(text), text }), /version/);
		}
		assert.equal((await bridge.status(result.operationId)).state, "unknown");
		assert.equal((await bridge.status((127).toString(16).padStart(32, "0"))).state, "rejected");
	} finally { await bridge.close(); fs.rmSync(root, { recursive: true, force: true }); }
}

run().catch(error => { console.error(error); process.exitCode = 1; });

async function frenchRejection() {
	const root = fs.mkdtempSync(path.join(os.tmpdir(), "lugo-apply-fr-"));
	const bridge = createApplyBridge({ env: { language: "fr-FR" }, workspace: {} }, root, path.join(root, ".sync"));
	try {
		await assert.rejects(bridge.apply({ operationId: "0123456789abcdef0123456789abcdef", files: [] }), /Ensemble de fichiers à modifier invalide/);
	} finally { await bridge.close(); fs.rmSync(root, { recursive: true, force: true }); }
}

frenchRejection().catch(error => { console.error(error); process.exitCode = 1; });
