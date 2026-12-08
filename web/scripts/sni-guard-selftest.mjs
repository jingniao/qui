import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import ts from 'typescript';

// Transpile one TS module and its relative imports into data: URLs (same
// approach as core-install-options-selftest).
async function tsModuleUrl(url, cache = new Map()) {
  if (cache.has(url.href)) return cache.get(url.href);
  let code = ts.transpileModule(readFileSync(url, 'utf8'), { compilerOptions: { target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.ESNext } }).outputText;
  const vueMock = `data:text/javascript;base64,${Buffer.from('export const ref = (v) => ({ value: v });').toString('base64')}`;
  code = code.replace(/from\s+['"]vue['"]/g, `from '${vueMock}'`);
  const specs = [...new Set([...code.matchAll(/from\s+'([^']+)'/g)].map(m => m[1]).filter(v => v.startsWith('.')))];
  for (const spec of specs) {
    const target = new URL(spec, url);
    if (!/\.tsx?$/.test(target.pathname)) target.pathname += '.ts';
    code = code.split(`from '${spec}'`).join(`from '${await tsModuleUrl(target, cache)}'`);
  }
  const moduleUrl = `data:text/javascript;base64,${Buffer.from(code).toString('base64')}`;
  cache.set(url.href, moduleUrl);
  return moduleUrl;
}

const guard = await import(await tsModuleUrl(new URL('../src/modules/proxy/components/node-editor/sniGuardModel.ts', import.meta.url)));
// Installed: switch directly. Supported but missing: confirm the install. Old Agent: upgrade first.
assert.equal(guard.sniGuardAction(true, { installed: true, supported: true, installing: false }), 'set');
assert.equal(guard.sniGuardAction(true, { installed: false, supported: true, installing: false }), 'confirm-install');
assert.equal(guard.sniGuardAction(true, { installed: false, supported: false, installing: false }), 'upgrade-agent');
assert.equal(guard.sniGuardAction(true, { installed: false, supported: true, installing: true }), 'set');
// Switching off never asks anything, even where Nginx cannot be installed.
assert.equal(guard.sniGuardAction(false, { installed: false, supported: false, installing: false }), 'set');
console.log('PASS SNI_GUARD_TOGGLE: installed switches, missing asks to install, old Agent asks to upgrade, off always switches');

const settings = await import(await tsModuleUrl(new URL('../src/modules/proxy/components/node-editor/serverSettingsModel.ts', import.meta.url)));
const base = { public_key: '', handshake_target: 'cdn.example.com:443', server_names: ['cdn.example.com'], short_ids: ['01'] };
assert.equal(settings.publicReality({ ...base, sni_guard: true }).sni_guard, true);
assert.equal('sni_guard' in settings.publicReality({ ...base, sni_guard: false }), false, 'false is omitted so old payloads stay identical');
assert.equal('sni_guard' in settings.publicReality(base), false);
console.log('PASS SNI_GUARD_PAYLOAD: sni_guard round-trips when on and is omitted when off');

const presets = await import(await tsModuleUrl(new URL('../src/modules/system/realityPresetModel.ts', import.meta.url)));
const preset = { id: 'p', name: 'CDN', handshakeTarget: 'cdn.example.com:443', serverNames: ['cdn.example.com'], transport: '', flow: '', sniGuard: true };
const applied = presets.applyRealityPreset({ security: 'reality', reality: { ...base, handshake_target: '' } }, preset, undefined, '');
assert.equal(applied.reality.sni_guard, true, 'a guarded preset switches the guard on');
const plain = presets.applyRealityPreset({ security: 'reality', reality: { ...base } }, { ...preset, sniGuard: false }, undefined, '');
assert.equal(plain.reality.sni_guard, undefined);
console.log('PASS SNI_GUARD_PRESET: the preset copies sniGuard into the inbound');

const summary = await import(await tsModuleUrl(new URL('../src/modules/nodes/coreSummary.ts', import.meta.url)));
assert.equal(summary.coreLabel('nginx'), 'Nginx（Reality 防偷守卫）');
const lines = summary.guardTargetLines({ heartbeat: { cores: [{ name: 'nginx', healthy: true, guardTargets: [
  { serverName: 'a.example.com', target: 'a.example.com:443', latencyMs: 42, lastError: '', consecutiveFailures: 0, checkedAt: '2026-12-08T09:00:00Z' },
  { serverName: 'b.example.com', target: 'b.example.com:443', latencyMs: 0, lastError: 'dial tcp: i/o timeout', consecutiveFailures: 3, checkedAt: '2026-12-08T09:00:00Z' }
] }] } });
assert.deepEqual(lines, [
  { text: 'a.example.com → a.example.com:443：42 ms', failing: false },
  { text: 'b.example.com → b.example.com:443：连续 3 次失败（dial tcp: i/o timeout）', failing: true }
]);
assert.deepEqual(summary.guardTargetLines({ heartbeat: { cores: [{ name: 'xray', healthy: true }] } }), []);
console.log('PASS SNI_GUARD_STATUS: guard routes show latency, failures show the last error');

// The web installs exactly the Nginx this panel builds: its pinned version must
// match release.QuiNginxVersion in Go.
const goVersion = readFileSync(new URL('../../pkg/contracts/release/core_source.go', import.meta.url), 'utf8').match(/const QuiNginxVersion = "([^"]+)"/)?.[1];
const webVersion = readFileSync(new URL('../src/modules/system/coreReleases.ts', import.meta.url), 'utf8').match(/export const QUI_NGINX_VERSION = '([^']+)'/)?.[1];
assert.ok(goVersion, 'QuiNginxVersion not found in core_source.go');
assert.equal(webVersion, goVersion, 'QUI_NGINX_VERSION must equal release.QuiNginxVersion');
console.log(`PASS SNI_GUARD_NGINX_VERSION: web installs Nginx ${webVersion}, the version the panel builds`);
