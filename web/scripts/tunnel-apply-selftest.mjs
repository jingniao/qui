import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import ts from 'typescript';

const read = path => readFileSync(new URL('../src/' + path, import.meta.url), 'utf8');
const source = read('modules/tunnels/applyTunnels.ts').replace(/^import .*;\r?\n/gm, '').replaceAll('export ', '');
const code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.None } }).outputText;
class APIError extends Error { constructor(status, code, message = code, details = {}) { super(message); this.status = status; this.code = code; this.details = details; } }
const resultLabels = { applied: '已应用', unchanged: '无变更', failed: '失败', rolled_back: '已回滚', skipped: '已跳过', publishing: '发布中' };
const NOTE = '操作在服务器上进行，关闭页面不影响。';
// The panel runs the job; the page only follows the reads it is given.
function load(tunnelAPI, reads = []) {
  const followOperationJob = async (job, onUpdate, alive) => {
    let current = job;
    onUpdate(current);
    for (const next of reads) {
      if (!alive()) return null;
      current = next;
      onUpdate(current);
    }
    return current;
  };
  const operationActive = job => !!job && (job.status === 'running' || job.status === 'paused' || job.steps.some(s => s.status === 'running' || s.status === 'waiting'));
  return new Function('APIError', 'followOperationJob', 'OPERATION_BACKGROUND_NOTE', 'operationActive', 'operationJobsAPI', 'tunnelAPI', 'resultLabels',
    code + '\nreturn { applyTunnelChanges, applyProblem, clause, tunnelJobProgress };')(APIError, followOperationJob, NOTE, operationActive, {}, tunnelAPI, resultLabels);
}
const selection = { tunnelIds: [], ruleIds: ['r'] };
const ok = { ok: true, conflicts: [], warnings: [], servers: [] };
const job = (status, steps, extra = {}) => ({ id: 'j', kind: 'tunnel_apply', status, message: '', steps, ...extra });
const step = (action, status, nodeName = '香港') => ({ position: 0, nodeId: 'n', nodeName, action, status, message: '' });

// A refused plan creates no job and names the conflict.
{
  const m = load({ apply: async () => ({ plan: { ok: false, message: '端口冲突', conflicts: [{ nodeId: 'n', port: 80, usedBy: 'x' }], warnings: [], servers: [{ nodeId: 'n', nodeName: '香港' }] }, job: null }) });
  await assert.rejects(m.applyTunnelChanges(selection), /端口冲突；香港:80 已被 x 占用/);
}
// The page reports the server's progress and returns the publication result.
{
  const progress = [];
  const done = { status: 'success', servers: [{ nodeName: '香港', status: 'applied' }] };
  const m = load({ apply: async () => ({ plan: ok, job: job('running', [step('baseline', 'waiting')]) }) }, [
    job('running', [step('baseline', 'success'), step('core_install', 'waiting')]),
    job('running', [step('baseline', 'success'), step('core_install', 'success'), step('tunnel_publish', 'waiting')]),
    job('succeeded', [step('tunnel_publish', 'success')], { result: { publish: done } })
  ]);
  assert.deepEqual(await m.applyTunnelChanges(selection, text => progress.push(text)), done);
  assert.match(progress.join('\n'), /正在为 香港 发布基础配置/);
  assert.match(progress.join('\n'), /正在为 香港 安装 GOST/);
  assert.match(progress.join('\n'), /正在下发到服务器/);
  assert.ok(progress.slice(1).every(text => text.endsWith(NOTE)), 'every progress line says the page may be closed');
}
// A refused publication start surfaces with its code; a failed installation with its message.
{
  const refused = load({ apply: async () => ({ plan: ok, job: job('failed', [], { result: { error: { code: 'stale', message: '发布期间草稿已改变' } } }) }) });
  await assert.rejects(refused.applyTunnelChanges(selection), e => e instanceof APIError && e.code === 'stale');
  const install = load({ apply: async () => ({ plan: ok, job: job('failed', [], { message: 'GOST 安装未全部成功，未应用到服务器；已安装的核心保留。香港：等待安装超时（5 分钟）' }) }) });
  await assert.rejects(install.applyTunnelChanges(selection), /未应用到服务器/);
}
// An unconfirmed publication, or a page closed while following, reads as still publishing.
{
  const unconfirmed = load({ apply: async () => ({ plan: ok, job: job('finished_with_errors', [step('tunnel_publish', 'unconfirmed')]) }) });
  assert.equal((await unconfirmed.applyTunnelChanges(selection)).status, 'publishing');
  const closed = load({ apply: async () => ({ plan: ok, job: job('running', [step('core_install', 'waiting')]) }) }, [job('running', [])]);
  assert.equal((await closed.applyTunnelChanges(selection, () => {}, () => false)).status, 'publishing');
}
// Result summary.
{
  const { applyProblem } = load({});
  assert.equal(applyProblem({ status: 'success', servers: [{ nodeName: 'a', status: 'applied' }, { nodeName: 'b', status: 'unchanged' }] }), '');
  assert.equal(applyProblem({ status: 'failed', servers: [{ nodeName: 'a', status: 'rolled_back', message: '启动失败' }, { nodeName: 'b', status: 'skipped' }] }), 'a：启动失败；b：已跳过');
  assert.match(applyProblem({ status: 'publishing', servers: [] }), /仍在应用/);
}
// GOST installation and the one re-plan run on the panel, never in the page.
assert.doesNotMatch(source, /coreUpdatesAPI|installGost|publishBaseline/);
// The page has no separate publish step any more.
const page = read('modules/tunnels/pages/TunnelsPage.vue');
// Banners append their own sentence end, so a message's closing 。 is dropped once (no 「。。」).
{
  const { clause } = load({});
  assert.equal(clause('服务暂时无法完成操作，请稍后重试。'), '服务暂时无法完成操作，请稍后重试');
  assert.equal(clause('端口冲突'), '端口冲突');
  assert.doesNotMatch(page, /\$\{tunnelError\(e\)\}。|\$\{problem\}。/);
}
assert.doesNotMatch(page, /PublishFlow|>发布</);
assert.match(page, /@saved="selection => \{ editor = false; apply\(selection/);
assert.match(page, /followActiveJob\(\)/, 'reopening the page follows a job still running on the panel');
assert.match(read('modules/tunnels/components/TunnelEditor.vue'), /confirm-text="保存并应用"/);
assert.match(read('modules/tunnels/components/RuleEditor.vue'), /confirm-text="保存并应用"/);
console.log('PASS tunnel apply: refused plan, server-side progress, start and install errors, unconfirmed and closed page, result summary, no publish step on the page');
