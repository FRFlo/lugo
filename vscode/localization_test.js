const assert = require("node:assert/strict");
const english = require("./package.nls.json");
const canonicalEnglish = require("../localization/en.json");
const canonicalFrench = require("../localization/fr.json");
const french = require("./package.nls.fr.json");
const manifest = require("./package.json");
const { createTranslator } = require("./localization");
const { renderResource } = require("./fivem_resources");

assert.deepEqual(english, canonicalEnglish, "run node vscode/sync-locales.js after editing the English catalog");
assert.deepEqual(french, canonicalFrench, "run node vscode/sync-locales.js after editing the French catalog");
assert.deepEqual(Object.keys(french).sort(), Object.keys(english).sort());
function checkManifestMessages(value) {
	if (Array.isArray(value)) {
		for (const item of value) checkManifestMessages(item);
	} else if (value && typeof value === "object") {
		for (const item of Object.values(value)) checkManifestMessages(item);
	} else if (typeof value === "string" && /^%[^%]+%$/.test(value)) {
		const key = value.slice(1, -1);
		assert.ok(english[key], `missing English manifest message: ${key}`);
		assert.ok(french[key], `missing French manifest message: ${key}`);
	}
}
checkManifestMessages(manifest);
for (const key of Object.keys(english)) {
	const placeholders = value => [...value.matchAll(/\{\d+\}/g)].map(match => match[0]).sort();
	assert.deepEqual(placeholders(french[key]), placeholders(english[key]), key);
}
assert.equal(createTranslator("fr-CA")("runtime.library.added", "lib/**"), "« lib/** » a été ajouté aux chemins de bibliothèques.");
assert.equal(createTranslator("FR-ca")("runtime.library.added", "lib/**"), "« lib/** » a été ajouté aux chemins de bibliothèques.");
assert.equal(createTranslator("de")("runtime.library.added", "lib/**"), 'Added "lib/**" to library paths.');
assert.equal(createTranslator("france")("runtime.library.added", "lib/**"), 'Added "lib/**" to library paths.');
assert.equal(createTranslator("fr")("missing.key"), "missing.key");
for (const locale of ["en", "fr"]) {
	for (const profile of ["client", "server", "shared", "unknown"]) {
		const key = "runtime.profile." + profile;
		assert.notEqual(createTranslator(locale)(key), key);
	}
}
assert.equal(renderResource({ name: "jobs", profile: "server", dependencies: [], diagnostics: 2 }, createTranslator("fr")), "jobs · serveur · dépendances : aucune · diagnostics : 2");
console.log("localization tests passed");
