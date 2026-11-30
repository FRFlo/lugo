const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const crypto = require("node:crypto");

const hash = text => crypto.createHash("sha256").update(text, "utf8").digest("hex");

function createApplyBridge(vscode, root, dir) {
	const canonicalRoot = fs.realpathSync(root);
	fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
	const endpointFile = path.join(dir, "apply-endpoint.json");
	const token = crypto.randomBytes(32).toString("hex");
	let applyQueue = Promise.resolve();
	const operations = new Map();
	const applyInput = async input => {
		const legacy = Array.isArray(input.files) === false;
		const files = legacy ? [{ path: input.path, version: input.version, sourceHash: input.sourceHash, text: input.text }] : input.files;
		if (!Array.isArray(files) || files.length === 0) throw Error("invalid apply file set");
		let snapshot;
		try { snapshot = JSON.parse(fs.readFileSync(path.join(dir, "snapshot.json"), "utf8")); } catch {}
		const checked = [], seen = new Set();
		for (const item of files) {
			if (!Number.isSafeInteger(item.version) || item.version < 0 || typeof item.path !== "string" || typeof item.sourceHash !== "string" || typeof item.text !== "string") throw Error("invalid apply request");
			const untitled = item.path.startsWith("untitled:");
			let key, document;
			if (untitled) {
				const snap = snapshot?.untitled?.[item.path];
				let snapshotRoot;
				try { snapshotRoot = fs.realpathSync(snapshot?.root); } catch {}
				if (snapshotRoot !== canonicalRoot || !snap || snap.version !== item.version || hash(snap.text) !== item.sourceHash) throw Error("untitled buffer is not present in the authorized editor snapshot");
				document = (vscode.workspace.textDocuments || []).find(doc => doc.uri.toString() === item.path);
				if (!document) throw Error("untitled editor buffer is no longer open");
				key = item.path;
			} else {
				const file = path.resolve(canonicalRoot, item.path), relative = path.relative(canonicalRoot, file);
				if (!relative || relative === ".." || relative.startsWith(`..${path.sep}`) || path.isAbsolute(relative) || path.extname(file).toLowerCase() !== ".lua") throw Error("path is outside workspace");
				if (path.relative(file, fs.realpathSync(file)) !== "") throw Error("editor target traverses a symlink");
				key = process.platform === "win32" ? file.toLowerCase() : file;
				document = (vscode.workspace.textDocuments || []).find(doc => doc.uri.scheme === "file" && path.resolve(doc.uri.fsPath) === file) || await vscode.workspace.openTextDocument(vscode.Uri.file(file));
			}
			if (seen.has(key)) throw Error("duplicate or colliding workspace paths");
			seen.add(key);
			if (document.languageId !== "lua" || document.version !== item.version) throw Error(`${item.path}: editor buffer version mismatch`);
			if (hash(document.getText()) !== item.sourceHash) throw Error(`${item.path}: editor buffer source hash mismatch`);
			checked.push({ item, document });
		}
		const edit = new vscode.WorkspaceEdit();
		for (const { item, document } of checked) {
			const lines = document.getText().split(/\r?\n/);
			edit.replace(document.uri, new vscode.Range(0, 0, lines.length - 1, lines[lines.length - 1].length), item.text);
		}
		if (!await vscode.workspace.applyEdit(edit)) throw Error("VS Code refused workspace.applyEdit; no successful apply was acknowledged");
		const results = [];
		for (const { item, document } of checked) {
			const after = await vscode.workspace.openTextDocument(document.uri);
			if (after.getText() !== item.text || after.version <= item.version) throw Error(`${item.path}: VS Code did not confirm applied buffer contents; outcome may be partial`);
			results.push({ path: item.path, version: after.version, sourceHash: hash(after.getText()) });
		}
		return legacy ? { applied: true, version: results[0].version, sourceHash: results[0].sourceHash } : { applied: true, files: results };
	};
	const server = http.createServer(async (request, response) => {
		const reply = (status, body) => { response.writeHead(status, { "content-type": "application/json" }); response.end(JSON.stringify(body)); };
		if (request.headers.authorization !== `Bearer ${token}`) return reply(401, { error: "unauthorized" });
		if (request.method === "GET" && request.url.startsWith("/status/")) {
			const operation = operations.get(request.url.slice("/status/".length));
			const appliedFiles = operation && operation.state === "applied" ? (Array.isArray(operation.input.files) ? operation.input.files : [operation.input]).map(file => ({ path: file.path, text: file.text })) : [];
			return reply(200, operation ? { ...operation.result, ...(appliedFiles.length === 1 ? appliedFiles[0] : {}), ...(appliedFiles.length > 1 ? { files: operation.result.files.map((result, index) => ({ ...result, text: appliedFiles[index].text })) } : {}), state: operation.state } : { state: "unknown" });
		}
		if (request.method !== "POST" || request.url !== "/apply") return reply(404, { error: "not found" });
		let raw = "";
		request.setEncoding("utf8");
		for await (const part of request) { raw += part; if (raw.length > 16 * 1024 * 1024) return reply(413, { error: "request too large" }); }
		try {
			const input = JSON.parse(raw);
			if (typeof input.operationId !== "string" || !/^[a-f0-9]{32}$/.test(input.operationId)) throw Error("invalid operation id");
			let operation = operations.get(input.operationId);
			if (operation && JSON.stringify(operation.input) !== JSON.stringify(input)) throw Error("operationId was already used with a different request");
			if (!operation) {
				// Keep pending requests and a bounded history for status reconciliation.
				if (operations.size >= 128) {
					const completed = [...operations].find(([, item]) => item.state !== "pending");
					if (!completed) throw Error("too many pending editor operations");
					operations.delete(completed[0]);
				}
				operation = { state: "pending", input, result: { operationId: input.operationId, state: "pending" } };
				operations.set(input.operationId, operation);
				const task = applyQueue.then(() => applyInput(input));
				applyQueue = task.then(() => undefined, () => undefined);
				operation.promise = task.then(result => {
					operation.state = "applied";
					operation.result = { ...result, operationId: input.operationId, state: "applied" };
					return operation.result;
				}, error => {
					operation.state = "rejected";
					operation.result = { operationId: input.operationId, state: "rejected", error: String(error.message || error) };
					return operation.result;
				});
			}
			const result = await operation.promise;
			reply(result.state === "applied" ? 200 : 409, result);
		} catch (error) { reply(409, { state: "rejected", error: String(error.message || error) }); }
	});
	server.maxConnections = 16;
	server.listen(0, "127.0.0.1");
	const ready = new Promise((resolve, reject) => { server.once("listening", resolve); server.once("error", reject); });
	server.on("listening", () => {
		const address = server.address();
		const temp = `${endpointFile}.${process.pid}.tmp`;
		fs.writeFileSync(temp, JSON.stringify({ root: canonicalRoot, host: "127.0.0.1", port: address.port, token }), { mode: 0o600, flag: "w" });
		fs.chmodSync(temp, 0o600);
		fs.renameSync(temp, endpointFile);
	});
	return {
		endpointFile,
		hash,
		async apply(input) { await ready; return new Promise((resolve, reject) => {
			const request = http.request({ host: "127.0.0.1", port: server.address().port, path: "/apply", method: "POST", headers: { authorization: `Bearer ${token}`, "content-type": "application/json" } }, response => {
				let body = ""; response.setEncoding("utf8"); response.on("data", chunk => body += chunk); response.on("end", () => {
					let result; try { result = JSON.parse(body); } catch { return reject(Error("invalid editor bridge response")); }
					if (response.statusCode !== 200 || result.applied !== true) return reject(Error(result.error || "editor apply failed"));
					resolve(result);
				});
			});
			request.on("error", reject); request.end(JSON.stringify(input));
		}); },
		status(operationId) { return new Promise((resolve, reject) => {
			const request = http.request({ host: "127.0.0.1", port: server.address().port, path: `/status/${operationId}`, method: "GET", headers: { authorization: `Bearer ${token}` } }, response => {
				let body = ""; response.setEncoding("utf8"); response.on("data", chunk => body += chunk); response.on("end", () => { try { resolve(JSON.parse(body)); } catch { reject(Error("invalid editor bridge response")); } });
			});
			request.on("error", reject); request.end();
		}); },
		close() { try { fs.unlinkSync(endpointFile); } catch {} return new Promise(resolve => server.close(() => resolve())); },
	};
}

module.exports = { createApplyBridge, hash };
