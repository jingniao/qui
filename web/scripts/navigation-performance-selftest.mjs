import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import ts from 'typescript';
const read = path => readFileSync(new URL('../src/' + path, import.meta.url), 'utf8');
const code = ts.transpileModule(read('app/apiClient.ts'), { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ESNext } }).outputText;
const { request, setCSRFToken } = await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`);
const pagination = ts.transpileModule(read('app/pagination.ts'), { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ESNext } }).outputText;
const { allPages } = await import(`data:text/javascript;base64,${Buffer.from(pagination).toString('base64')}`);
let inflight = 0, peak = 0;
const result = await allPages(async page => {
  peak = Math.max(peak, ++inflight);
  await new Promise(resolve => setTimeout(resolve, 9 - page));
  inflight--;
  return { items: [page], total: 8 };
});
assert.equal(peak, 3);
assert.deepEqual(result.items, [1, 2, 3, 4, 5, 6, 7, 8]);
await assert.rejects(allPages(async () => ({ items: [], total: 1 })), /分页读取不完整/);
const originalFetch = globalThis.fetch;
const calls = [];
globalThis.fetch = (url, options) => new Promise((resolve, reject) => calls.push({ url, options, resolve, reject }));
const finish = (index, value = { items: [{ name: 'original' }] }) => calls[index].resolve(new Response(JSON.stringify(value)));
try {
  const a = request('/same'), b = request('/same');
  assert.equal(calls.length, 1, 'concurrent identical GET must use one transport');
  finish(0); const [one, two] = await Promise.all([a, b]);
  one.items[0].name = 'edited'; assert.equal(two.items[0].name, 'original', 'callers must not share mutable data');
  const c = request('/same'); assert.equal(calls.length, 2, 'completed responses must not be cached'); finish(1); await c;
  const old = request('/same'); const write = request('/change', 'POST', {}); const fresh = request('/same');
  assert.equal(calls.length, 5, 'writes must invalidate pending reads');
  finish(2); finish(3); finish(4); await Promise.all([old, write, fresh]);
  const before = request('/same'); setCSRFToken('new-session'); const after = request('/same');
  assert.equal(calls.length, 7, 'session changes must isolate pending reads'); finish(5); finish(6); await Promise.all([before, after]);
  const short = request('/same', 'GET', undefined, { timeoutMs: 100 });
  const long = request('/same', 'GET', undefined, { timeoutMs: 200 });
  assert.equal(calls.length, 9); finish(7); finish(8); await Promise.all([short, long]);
  const failed = request('/fail'), failedAgain = request('/fail');
  const failures = Promise.allSettled([failed, failedAgain]); calls[9].reject(new Error('offline'));
  assert.ok((await failures).every(result => result.status === 'rejected'));
  assert.ok((await failures).every(result => /offline/.test(result.reason.message)), 'network failures preserve the original reason');
  const retry = request('/fail'); assert.equal(calls.length, 11); finish(10); await retry;
  const saving = request('/change', 'POST', {});
  const duringWrite = request('/same');
  finish(11); await saving;
  const afterWrite = request('/same');
  assert.equal(calls.length, 14, 'write completion must invalidate reads started during the write');
  finish(12); finish(13); await Promise.all([duringWrite, afterWrite]);
  for (const [response, patterns] of [
    [Response.json({ error: { code: 'exchange_rates_unavailable', message: '汇率服务未返回有效的 USD 汇率' } }, { status: 502 }), [/汇率服务未返回有效的 USD 汇率/]],
    [new Response('<html><head><title>502 Bad Gateway</title></head><body>proxy error</body></html>', { status: 502, headers: { 'Content-Type': 'text/html' } }), [/dashboard\/exchange-rates/, /HTTP 502/, /HTML/, /502 Bad Gateway/]],
    [new Response('upstream connection reset', { status: 502 }), [/HTTP 502/, /upstream connection reset/]],
    [new Response('', { status: 503 }), [/HTTP 503/, /响应正文为空/]],
    [new Response('{broken', { status: 502, headers: { 'Content-Type': 'application/json' } }), [/HTTP 502/, /JSON/, /broken/]],
    [Response.json({}, { status: 502 }), [/HTTP 502/, /未提供错误详情/]]
  ]) {
    const index = calls.length;
    const result = request('/dashboard/exchange-rates');
    calls[index].resolve(response);
    await assert.rejects(result, error => {
      assert.equal(error.status, response.status);
      for (const pattern of patterns) assert.match(error.message, pattern);
      return true;
    });
  }
} finally { globalThis.fetch = originalFetch; }
console.log('PASS navigation GET: concurrency, isolated values, no cache, mutation/session boundaries, timeout and failure cleanup');
const access = read('modules/access/pages/AccessRecordPage.vue');
assert.match(access, /const current = \+\+generation/);
assert.match(access, /readTogether\([\s\S]*accessAPI\.summary/);
assert.doesNotMatch(access, /if\(loading.value\)return/);
const portal = read('portal/PortalPage.vue');
assert.match(portal, /@range="selectRange"/);
assert.match(portal, /defineAsyncComponent/);
assert.match(read('modules/system/pages/TaskRecordPage.vue'), /document\.hidden/);
assert.match(read('modules/dashboard/pages/DashboardPage.vue'), /visibilitychange/);
assert.match(read('components/RowMenu.vue'), /removeEventListener\(name, listener, true\)[\s\S]*onBeforeUnmount\(close\)/);
console.log('PASS navigation pages: stale response guards, parallel access reads, isolated traffic refresh, hidden refresh and listener cleanup');
assert.match(read('modules/users/components/UserPanel.vue'), /refreshUserStatus/);
assert.match(read('modules/users/pages/UserListPage.vue'), /current !== generation/);
assert.match(read('modules/system/components/PanelUpdatePanel.vue'), /disposed/);
assert.match(read('modules/proxy/components/relay/CanvasStatusCard.vue'), /visibilitychange/);
assert.match(read('components/NotificationBell.vue'), /current !== generation/);
console.log('PASS background refresh: user drafts preserved, list ordering, update disposal, canvas visibility and notification ordering');
