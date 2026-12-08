import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import ts from 'typescript';
const read = path => readFileSync(new URL('../src/' + path, import.meta.url), 'utf8');
const compile = code => ts.transpileModule(code, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.None } }).outputText;
const panel = read('modules/system/components/NodeVersionPanel.vue');
const shared = read('modules/system/nodeBaseline.ts').replace(/^import .*;\r?\n/gm, '').replaceAll('export ', '');
const { needsBaseline } = new Function(compile(shared + '\nreturn { needsBaseline };'))();

// A zero or missing confirmed revision needs a baseline; any confirmed revision does not.
for (const heartbeat of [{ current_revision: 0 }, {}, undefined]) assert.equal(needsBaseline({ heartbeat }), true, JSON.stringify(heartbeat));
for (const heartbeat of [{ current_revision: 4 }, { successful_revision: 5, current_revision: 0 }]) assert.equal(needsBaseline({ heartbeat }), false, JSON.stringify(heartbeat));

// The baseline and the upgrade after it run on the panel (baseline_upgrade job):
// the page picks the version first and never waits for the baseline itself.
assert.match(panel, /import \{ needsBaseline \} from '\.\.\/nodeBaseline'/);
assert.doesNotMatch(panel, /publishBaselineAndWait|withBaseline/);
assert.match(panel, /operationJobsAPI\.baselineUpgrade\(/);
assert.match(panel, /action: 'agent_update', version: versionItem\.version/, 'Agent upgrades of unpublished servers go to the job');
assert.equal((panel.match(/action: 'core_install'/g) || []).length, 3, 'core add, single and batch upgrades of unpublished servers go to the job');
assert.match(panel, /followActiveBaselineJob\(\)/, 'reopening the page shows a running baseline upgrade');

// Saving a tunnel no longer installs GOST or publishes a baseline in the page.
assert.doesNotMatch(read('modules/tunnels/applyTunnels.ts'), /installGost|publishBaseline|coreUpdatesAPI/);
console.log('PASS tunnel baseline: zero/missing revision, confirmed revision, baseline and upgrade handed to the panel');
