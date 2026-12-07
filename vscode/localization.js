const english = require("./package.nls.json");
const french = require("./package.nls.fr.json");

function createTranslator(locale = "en") {
	const catalog = /^fr(?:-|$)/i.test(locale) ? french : english;
	return (key, ...args) => (catalog[key] ?? english[key] ?? key)
		.replace(/\{(\d+)\}/g, (match, index) => index < args.length ? String(args[index]) : match);
}

module.exports = { createTranslator };
