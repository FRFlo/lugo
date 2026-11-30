// Private, durable snapshots of VS Code's Lua document buffers for a future
// MCP-side importer. Nothing in this module writes into a workspace.
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const crypto = require("node:crypto");

const FORMAT = "lugo-vscode-sync-v1";

function syncRoot(root) {
	return path.resolve(root);
}

function storeFor(root, base = path.join(os.homedir(), ".cache", "lugo", "vscode-sync")) {
	const canonicalRoot = syncRoot(root);
	const key = crypto.createHash("sha256").update(canonicalRoot).digest("hex");
	const dir = path.join(base, key);
	fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
	try { fs.chmodSync(dir, 0o700); } catch {}
	return { dir, snapshot: path.join(dir, "snapshot.json"), root: canonicalRoot };
}

function relativePath(root, file) {
	let canonicalRoot, canonicalFile;
	try {
		canonicalRoot = fs.realpathSync(root);
		canonicalFile = fs.realpathSync(file);
	} catch { return null; }
	const relative = path.relative(canonicalRoot, canonicalFile);
	if (!relative || relative === ".." || relative.startsWith(`..${path.sep}`) || path.isAbsolute(relative)) return null;
	if (path.extname(relative).toLowerCase() !== ".lua") return null;
	return relative.split(path.sep).join("/");
}

function writeSnapshot(root, documents, base) {
	const store = storeFor(root, base);
	const files = {};
	const untitled = {};
	for (const doc of documents) {
		if (typeof doc.uri === "string" && doc.uri.startsWith("untitled:") && Number.isSafeInteger(doc.version) && doc.version >= 0 && typeof doc.text === "string") {
			untitled[doc.uri] = { version: doc.version, text: doc.text };
			continue;
		}
		const rel = relativePath(store.root, doc.path);
		if (rel && Number.isSafeInteger(doc.version) && doc.version >= 0 && typeof doc.text === "string") {
			files[rel] = { version: doc.version, text: doc.text };
		}
	}
	let revision = 1;
	try {
		const current = JSON.parse(fs.readFileSync(store.snapshot, "utf8"));
		if (current.format === FORMAT && current.root === store.root && Number.isSafeInteger(current.revision)) revision = current.revision + 1;
	} catch {}
	const payload = JSON.stringify({ format: FORMAT, root: store.root, revision, files, untitled });
	const temp = path.join(store.dir, `.snapshot-${process.pid}-${crypto.randomBytes(6).toString("hex")}.tmp`);
	fs.writeFileSync(temp, payload, { mode: 0o600, flag: "wx" });
	try { fs.chmodSync(temp, 0o600); } catch {}
	fs.renameSync(temp, store.snapshot);
	return { ...store, revision };
}

function clearSnapshot(root, base) {
	const store = storeFor(root, base);
	try { fs.unlinkSync(store.snapshot); } catch (error) { if (error.code !== "ENOENT") throw error; }
	try { fs.rmdirSync(store.dir); } catch (error) { if (!new Set(["ENOENT", "ENOTEMPTY"]).has(error.code)) throw error; }
	return store;
}

module.exports = { FORMAT, storeFor, relativePath, writeSnapshot, clearSnapshot };
