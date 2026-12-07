// VS Code requires catalogs beside package.json; their source lives in localization/.
const fs = require("node:fs");
const path = require("node:path");

for (const [source, target] of [["en.json", "package.nls.json"], ["fr.json", "package.nls.fr.json"]]) {
	fs.copyFileSync(path.join(__dirname, "..", "localization", source), path.join(__dirname, target));
}

// VS Code loads snippet files separately from package.nls; localize the path in
// package.json and generate both files from one language-independent template.
const english = require("../localization/en.json");
const french = require("../localization/fr.json");
const messages = /^fr(?:-|$)/i.test(process.env.LUGO_MCP_LOCALE || "") ? french : english;
const snippets = require("./snippets/fivem.template.json");
for (const [catalog, filename] of [[english, "fivem.json"], [french, "fivem.fr.json"]]) {
	const translated = {};
	for (const snippet of snippets) {
		const key = `snippet.${snippet.prefix}`;
		const title = catalog[`${key}.title`];
		const description = catalog[`${key}.description`];
		if (!title || !description || translated[title]) {
			throw new Error(messages["sync.snippet-invalid"].replace("{0}", snippet.prefix));
		}
		translated[title] = { ...snippet, description };
	}
	fs.writeFileSync(path.join(__dirname, "snippets", filename), JSON.stringify(translated, null, 2) + "\n");
}
