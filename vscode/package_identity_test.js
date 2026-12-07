const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = __dirname;
const manifest = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8'));

test('activates for Lua and FiveM resources', () => {
  assert.ok(manifest.activationEvents.includes('onLanguage:lua'));
  assert.ok(manifest.activationEvents.includes('workspaceContains:**/fxmanifest.lua'));
  assert.ok(manifest.activationEvents.includes('workspaceContains:**/__resource.lua'));
});

test('contributes FiveM snippets for Lua files', () => {
  const snippets = manifest.contributes.snippets;
  assert.ok(Array.isArray(snippets));
  assert.ok(snippets.some((entry) => entry.language === 'lua' && entry.path === '%snippet.path%'));

  const fivem = JSON.parse(fs.readFileSync(path.join(root, 'snippets', 'fivem.json'), 'utf8'));
  const translated = JSON.parse(fs.readFileSync(path.join(root, 'snippets', 'fivem.fr.json'), 'utf8'));
  const templates = JSON.parse(fs.readFileSync(path.join(root, 'snippets', 'fivem.template.json'), 'utf8'));
  const english = require('./package.nls.json');
  const french = require('./package.nls.fr.json');
  assert.equal(french['snippet.path'], './snippets/fivem.fr.json');
  assert.equal(Object.keys(fivem).length, templates.length);
  assert.equal(Object.keys(translated).length, templates.length);
  for (const template of templates) {
    const key = `snippet.${template.prefix}`;
    assert.deepEqual(fivem[english[`${key}.title`]], { ...template, description: english[`${key}.description`] });
    assert.deepEqual(translated[french[`${key}.title`]], { ...template, description: french[`${key}.description`] });
  }
  for (const prefix of ['fxmanifest', 'RegisterNetEvent', 'AddEventHandler', 'CreateThread']) {
    assert.ok(Object.values(fivem).some((snippet) => snippet.prefix === prefix), `missing ${prefix} snippet`);
  }
});

test('exposes every FiveM diagnostic and adapter option', () => {
  const properties = Object.assign({}, ...manifest.contributes.configuration.map(group => group.properties));
  for (const key of [
    'lugo.fivem.diagnostics.eventDirection',
    'lugo.fivem.diagnostics.eventPayload',
    'lugo.fivem.diagnostics.unregisteredNetEvent',
    'lugo.fivem.diagnostics.unknownEvent',
    'lugo.fivem.diagnostics.unaccountedFile',
    'lugo.fivem.diagnostics.unknownExport',
    'lugo.fivem.diagnostics.unknownResource',
    'lugo.fivem.diagnostics.trustBoundary',
    'lugo.fivem.diagnostics.performance',
    'lugo.fivem.diagnostics.sql',
    'lugo.fivem.frameworkAdapters',
    'lugo.fivem.sqlAdapters',
  ]) {
    assert.ok(properties[key], `missing ${key}`);
  }

  const extension = fs.readFileSync(path.join(root, 'extension.js'), 'utf8');
  for (const key of ['frameworkAdapters', 'sqlAdapters', 'diagFiveMEventPayload', 'diagFiveMTrustBoundary', 'diagFiveMPerformance', 'diagFiveMSQL']) {
    assert.match(extension, new RegExp(`\\b${key}\\b`), `initialization options omit ${key}`);
  }
});

test('uses the canonical Lugo package and repository identity', () => {
  assert.equal(manifest.name, 'lugo-vscode-fivem-enhanced');
  assert.equal(manifest.publisher, 'FRFlo');
  assert.equal(manifest.repository.url, 'https://github.com/FRFlo/lugo.git');
  assert.equal(`${manifest.publisher}.${manifest.name}`, 'FRFlo.lugo-vscode-fivem-enhanced');
});

test('supports the VS Code API version declared by its type dependency', () => {
  const minimumVersion = (range) => range.match(/^\^?(\d+\.\d+\.\d+)/)?.[1].split('.').map(Number);
  const engine = minimumVersion(manifest.engines.vscode);
  const types = minimumVersion(manifest.devDependencies['@types/vscode']);

  assert.ok(engine && types, 'VS Code engine and type versions must use parseable ranges');
  const engineSupportsTypes = engine[0] > types[0]
    || (engine[0] === types[0] && engine[1] > types[1])
    || (engine[0] === types[0] && engine[1] === types[1] && engine[2] >= types[2]);
  assert.ok(
    engineSupportsTypes,
    `VS Code engine ${manifest.engines.vscode} must support @types/vscode ${manifest.devDependencies['@types/vscode']}`,
  );
});

function test(name, fn) {
  try {
    fn();
    console.log(`ok - ${name}`);
  } catch (error) {
    console.error(`not ok - ${name}`);
    throw error;
  }
}
