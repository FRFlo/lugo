const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { FORMAT, storeFor, writeSnapshot, clearSnapshot } = require("./mcp_sync");

const temp = fs.mkdtempSync(path.join(os.tmpdir(), "lugo-sync-test-"));
try {
	const base = path.join(temp, "private");
	const rootA = path.join(temp, "workspace-a");
	const rootB = path.join(temp, "workspace-b");
	fs.mkdirSync(rootA); fs.mkdirSync(rootB);
	const source = path.join(rootA, "main.lua");
	const outside = path.join(rootB, "secret.lua");
	fs.writeFileSync(source, "disk version\n"); fs.writeFileSync(outside, "outside\n");
	let symlinkCreated = false;
	try { fs.symlinkSync(outside, path.join(rootA, "linked.lua")); symlinkCreated = true; } catch {}
	const first = writeSnapshot(rootA, [
		{ path: source, text: "unsaved version\n", version: 3 },
		...(symlinkCreated ? [{ path: path.join(rootA, "linked.lua"), text: "outside through symlink", version: 6 }] : []),
		{ path: outside, text: "must not leak", version: 4 },
		{ path: path.join(rootA, "notes.txt"), text: "ignored", version: 1 },
	], base);
	const saved = JSON.parse(fs.readFileSync(first.snapshot, "utf8"));
	assert.equal(saved.format, FORMAT);
	assert.equal(saved.revision, 1);
	assert.deepEqual(Object.keys(saved.files), ["main.lua"]);
	assert.equal(saved.files["main.lua"].text, "unsaved version\n");
	assert.equal(fs.readFileSync(source, "utf8"), "disk version\n");
	assert.equal(fs.statSync(first.dir).mode & 0o777, 0o700);
	assert.equal(fs.statSync(first.snapshot).mode & 0o777, 0o600);
	const next = writeSnapshot(rootA, [{ path: source, text: "changed\n", version: 5 }], base);
	assert.equal(JSON.parse(fs.readFileSync(next.snapshot, "utf8")).revision, 2);
	assert.notEqual(storeFor(rootA, base).dir, storeFor(rootB, base).dir);
	clearSnapshot(rootA, base);
	assert.equal(fs.existsSync(next.snapshot), false);
	assert.equal(fs.existsSync(next.dir), false);
} finally {
	fs.rmSync(temp, { recursive: true, force: true });
}
