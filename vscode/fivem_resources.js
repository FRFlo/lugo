const fs = require("node:fs");
const path = require("node:path");
const { createTranslator } = require("./localization");

function parseManifest(text, manifestPath) {
	const resourceName = firstString(text, /\bname\s*['"]([^'"]+)['"]/) || path.basename(path.dirname(manifestPath));
	const hasClient = /\bclient_script\s*['"]/.test(text) || /\bclient_scripts\s*\{/.test(text);
	const hasServer = /\bserver_script\s*['"]/.test(text) || /\bserver_scripts\s*\{/.test(text);
	const hasShared = /\bshared_script\s*['"]/.test(text) || /\bshared_scripts\s*\{/.test(text);
	const profile = hasShared || (hasClient && hasServer) ? "shared" : hasServer ? "server" : hasClient ? "client" : "unknown";
	const dependencies = [...text.matchAll(/\bdepend(?:ency|encies)\s*(?:['"]([^'"]+)['"]|\{([^}]*)\})/g)]
		.flatMap(match => match[1] ? [match[1]] : [...(match[2] || "").matchAll(/['"]([^'"]+)['"]/g)].map(item => item[1]))
		.filter((value, index, values) => values.indexOf(value) === index)
		.sort();
	return { name: resourceName, profile, dependencies, manifestPath, diagnostics: 0 };
}

function firstString(text, pattern) {
	const match = text.match(pattern);
	return match && match[1];
}

async function findManifests(root, onManifest, results = [], cancelled = () => false, visited = new Set(), physicalRoot = path.resolve(root), traversalRoot = root) {
	if (cancelled()) return results;
	// Keep the user's workspace path for resource URIs while identifying
	// directories by their physical location across workspace aliases.
	const directory = path.resolve(physicalRoot, path.relative(traversalRoot, root));
	if (visited.has(directory)) return results;
	let entries;
	try { entries = await fs.promises.readdir(root, { withFileTypes: true }); } catch { return results; }
	visited.add(directory);
	for (const entry of entries) {
		if (cancelled()) break;
		if (entry.name === "node_modules" || entry.name === ".git") continue;
		const fullPath = path.join(root, entry.name);
		if (entry.isDirectory()) await findManifests(fullPath, onManifest, results, cancelled, visited, physicalRoot, traversalRoot);
		else if (entry.name === "fxmanifest.lua" || entry.name === "__resource.lua") {
			results.push(fullPath);
			if (onManifest) await onManifest(fullPath);
		}
	}
	return results;
}

// Discovery reports each parsed resource as soon as its manifest is found, so
// large workspaces do not wait for a complete traversal before updating the view.
async function discoverResources(workspaceFolders, diagnostics = [], onResource, cancelled = () => false) {
	const resources = [];
	const visited = new Set();
	for (const folder of workspaceFolders || []) {
		if (cancelled()) break;
		let physicalRoot;
		try { physicalRoot = await fs.promises.realpath(folder); } catch { physicalRoot = path.resolve(folder); }
		await findManifests(folder, async manifestPath => {
			try {
				const resource = parseManifest(await fs.promises.readFile(manifestPath, "utf8"), manifestPath);
				const root = path.dirname(manifestPath) + path.sep;
				resource.diagnostics = diagnostics.filter(item => item.path === manifestPath || item.path.startsWith(root)).reduce((total, item) => total + item.count, 0);
				resources.push(resource);
				if (onResource) onResource(resource);
			} catch { /* Ignore unreadable manifests. */ }
		}, [], cancelled, visited, physicalRoot, folder);
	}
	return resources.sort((a, b) => a.name.localeCompare(b.name) || a.manifestPath.localeCompare(b.manifestPath));
}

function renderResource(resource, t = createTranslator()) {
	const dependencies = resource.dependencies.length ? resource.dependencies.join(", ") : t("runtime.resource.none");
	return t("runtime.resource.detail", resource.name, t("runtime.profile." + resource.profile), dependencies, resource.diagnostics);
}

module.exports = { parseManifest, discoverResources, renderResource, findManifests };
