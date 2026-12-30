let csrfToken = '';
let adminScope = 0;
export function advanceRequestScope() { adminScope++; }
export function requestScope() { return adminScope; }
const pendingGets = new Map<string, { result: Promise<unknown>; shared: boolean }>();
// Rises with every write of this session; remembered page data is only valid
// until the next one.
let changes = 0;
export function changeCount() { return changes; }
// Answers kept for opening pages; instantLoad.ts decides when one may be used.
interface ReadStore { recall(path: string): { value: unknown } | undefined; keep(path: string, value: unknown): void; drop(path: string): void }
let readStore: ReadStore | undefined;
export function useReadStore(store: ReadStore) { readStore = store; }
// Speculative downloads wait for these reads.
export function hasPendingReads() { return pendingGets.size > 0; }
function pendingGetKey(path: string, timeoutMs = 15000) {
  return JSON.stringify([adminScope, path, timeoutMs]);
}
export function forgetPendingGet(path: string, timeoutMs?: number) {
  pendingGets.delete(pendingGetKey(path, timeoutMs));
}
export function setCSRFToken(token: string) {
  if (token !== csrfToken) pendingGets.clear();
  csrfToken = token;
}

export class APIError extends Error {
  // details carries the extra fields of the error body, e.g. the blockers of a
  // refused node deletion.
  constructor(public status: number, public code: string, message: string, public details: Record<string, unknown> = {}) { super(message); }
}

// A denied or removed resource must also disappear from retained page data.
export function invalidatesRead(error: unknown): boolean {
  return error instanceof APIError && [401, 403, 404].includes(error.status);
}

const messages: Record<string, string> = {
  'domain must be a hostname without path or URL': '域名必须为主机名，不能包含路径或 URL',
  'wildcard not allowed here': '此处不允许使用通配符',
  'invalid domain': '域名无效',
  'domain too long': '域名过长',
  'invalid domain label': '域名标签无效',
  'invalid domain character': '域名包含无效字符',
  'keyword must be between 1 and 253 bytes': '关键字长度须在 1～253 字节之间',
  'keyword must be lowercase': '关键字必须为小写',
  'keyword contains invalid characters': '关键字包含无效字符',
  'invalid port': '端口无效',
  'invalid port range': '端口范围无效',
  'time window must be HH:MM-HH:MM': '生效时间格式必须为 HH:MM-HH:MM',
  'invalid hour': '小时无效',
  'invalid minute': '分钟无效',
  'time window must have different start and end': '生效时间的开始与结束不能相同',
  'network must be all, tcp or udp': '网络必须为 all、tcp 或 udp',
  'invalid policy timezone': '策略时区无效',
  'invalid policy identity or priority': '策略标识或优先级无效',
  'policy scope exceeds limit': '策略生效范围超出数量限制',
  'invalid or duplicate policy scope': '策略生效范围无效或重复',
  'policy matcher limit exceeded': '策略匹配条件超出数量限制',
  'invalid IP/CIDR': 'IP 或 CIDR 无效',
  'invalid policy action': '策略动作无效',
  'policy target required': '请选择策略目标',
  'invalid policy failover': '策略容灾方式无效',
  'backup target required': '请选择备用目标',
  invalid_credentials: '用户名或密码错误，或账号已被禁用。',
  unauthorized: '登录已过期，请重新登录。',
  forbidden: '当前账号没有执行此操作的权限。',
  csrf_failed: '会话校验失败，请刷新页面后重试。',
  group_grant_ineligible: '仅订阅入口或混合用途的节点组可以新增用户授权。',
  rate_limited: '登录尝试次数过多，请在 15 分钟后重试。',
  owner_protected: 'Owner 账号受保护，不能禁用、删除或由其他账号重置。',
  conflict: '系统已初始化，或该用户名已经存在。',
  password_changed: '密码已被其他请求修改，请使用新密码重新登录。',
  not_found: '目标记录不存在。',
  internal_error: '服务暂时无法完成操作，请稍后重试。',
  user_inactive: '用户或设备已禁用、到期，或流量额度已用完。',
  subscription_unavailable: '订阅已失效或当前用户、设备不可用。',
  node_delete_not_allowed: '节点已登记，不能按取消登记处理。',
  node_in_use: '节点已被入站、出站、代理链、分流规则或发布记录引用，请先移除这些配置。',
  inbound_delete_blocked: '入站仍被配置引用，请先处理下列项目。',
  stale_scheme: '方案已被修改，请刷新后重试',
  node_delete_blocked: '节点仍被配置引用或有进行中的发布，请先处理下列项目。',
  node_recovery_blocked: '节点存在未完成任务，请先处理下列项目。',
  node_not_enrolled: '节点尚未登记或已禁用，不能签发恢复码。',
  node_deleted: '节点已删除，不能修改。',
  unmanaged_user_credentials: '配置版本不能直接携带用户凭据，请在入站或用户接入中配置',
  node_offline: '服务器当前离线或心跳过期，请等待其重新上线后重试。',
  node_unavailable: '服务器当前不可用，请稍后重试。',
  node_target_limit: '每台服务器最多关联 5 个延迟检测目标。',
  unknown_target: '所选延迟检测目标不存在或已被删除。',
  core_in_use: '该核心仍被入站使用，请先在草稿和已发布配置中移除这些入站。',
  core_pending: '该核心正在添加或移除中，请等待 Agent 上报新的能力后再操作。',
  no_user_core: '这台服务器没有用户内核，请先在内核管理添加 Xray 或 sing-box。',
  user_core_in_use: '用户内核仍有依赖对象，请先删除或改派这些对象。',
  fallback_incompatible: '这台机器保留了旧版 Agent 回退镜像，暂时不能移除最后一个用户内核。',
  agent_version_unsupported: '无用户内核节点不能升级或回退到低于 1.9.0 的 Agent。',
  last_core: '不能移除最后一个已启用的核心。',
  revision_mismatch: '服务器当前确认的配置版本已变化，请刷新后重试。',
  core_unavailable: '该核心未在服务器上上报为启用，不能执行此操作。',
  core_update_conflict: '该服务器此核心已有进行中的更新任务，或版本、地址与摘要与现有任务冲突。',
  restart_conflict: '该核心状态不允许重启，请刷新后重试。',
  health_unavailable: '服务器未上报健康检查能力，或状态不允许发起检查。',
  tuning_busy: '该服务器已有等待确认的调优请求，请等待回执后再提交。',
  tuning_unsupported: '该 Agent 未声明服务器调优能力（需升级到支持调优的版本）。',
  invalid_tuning: '调优请求包含白名单以外的键或超出允许范围的取值。',
  tunnel_in_use: '该隧道仍被方案引用，请先移除这些引用。',
  object_owned: '该对象已由其他隧道认领，不能在此处接管。'
};

// Known backend text shares the API translation table; preserve unknown messages.
export function translateAPIMessage(message: string): string {
  return Object.prototype.hasOwnProperty.call(messages, message) ? messages[message]! : message;
}

export async function request<T>(path: string, method = 'GET', body?: unknown, options: { timeoutMs?: number; readOnly?: boolean; fresh?: boolean } = {}): Promise<T> {
  // A calculation sent as POST changes nothing.
  if (options.readOnly) return performRequest<T>(path, method, body, options);
  if (method !== 'GET' || body !== undefined) {
    pendingGets.clear(); changes++;
    try { return await performRequest<T>(path, method, body, options); }
    finally { pendingGets.clear(); changes++; }
  }
  const known = options.fresh ? undefined : readStore?.recall(path);
  if (known) return known.value as T;
  const key = pendingGetKey(path, options.timeoutMs);
  let pending = pendingGets.get(key);
  if (!pending) {
    const scope = adminScope, before = changes;
    const result = performRequest<T>(path, method, body, options).then(value => {
      if (scope === adminScope && before === changes) readStore?.keep(path, value);
      return value;
    }, error => {
      if (invalidatesRead(error)) readStore?.drop(path);
      throw error;
    }).finally(() => {
      if (pendingGets.get(key) === pending) pendingGets.delete(key);
    });
    pending = { result, shared: false };
    pendingGets.set(key, pending);
  } else {
    pending.shared = true;
  }
  // The transport removes itself before consumers resume. A sole reader
  // already owns the parsed JSON, so large list responses need no deep copy.
  const value = await pending.result as T;
  return pending.shared ? structuredClone(value) : value;
}

async function performRequest<T>(path: string, method: string, body: unknown, options: { timeoutMs?: number }): Promise<T> {
  const scope = adminScope;
  const headers: Record<string, string> = { Accept: 'application/json' };
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  if (!['GET', 'HEAD'].includes(method) && csrfToken) headers['X-CSRF-Token'] = csrfToken;
  let response: Response;
  try {
    response = await fetch('/api/v1' + path, { method, headers, credentials: 'same-origin',
      body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(options.timeoutMs ?? 15000) });
  } catch (error) { throw new APIError(0, 'unavailable', `无法连接中央服务（${path}）：${(error as Error).message}`); }
  if (!response.ok) {
    if (response.status === 401 && scope === adminScope && !path.startsWith('/auth/')) window.dispatchEvent(new Event('auth-expired'));
    const context = `请求 ${path} 失败（HTTP ${response.status}${response.statusText ? ' ' + response.statusText : ''}）`;
    const body = await response.text().catch(error => {
      throw new APIError(response.status, 'request_failed', `${context}：读取错误响应失败：${error.message}`);
    });
    const contentType = response.headers.get('Content-Type') || '';
    if (contentType.includes('text/html') || /^\s*(?:<!doctype html|<html\b)/i.test(body)) {
      const title = body.match(/<title[^>]*>([^<]*)<\/title>/i)?.[1]?.trim();
      throw new APIError(response.status, 'request_failed', `${context}：服务器或代理返回 HTML 错误页${title ? '：' + title : '，未提供接口错误详情'}`);
    }
    let data;
    try { data = JSON.parse(body); }
    catch (error) {
      const reason = body.trim() || '响应正文为空，未提供错误详情';
      throw new APIError(response.status, 'request_failed', `${context}：${contentType.includes('json') ? '错误响应 JSON 解析失败：' + (error as Error).message + '；响应正文：' : ''}${reason}`);
    }
    const code = data?.error?.code || 'request_failed';
    throw new APIError(response.status, code, messages[code] || (data?.error?.message ? translateAPIMessage(data.error.message) : `${context}：未提供错误详情；响应正文：${body}`), data?.error || {});
  }
  return response.status === 204 ? undefined as T : response.json();
}

// Multipart uploads retain cookie/CSRF rules and let the browser set the boundary.
export async function upload<T>(path: string, body: FormData, timeoutMs = 310000): Promise<T> {
  pendingGets.clear(); changes++;
  try { return await performUpload<T>(path, body, timeoutMs); }
  finally { pendingGets.clear(); changes++; }
}

async function performUpload<T>(path: string, body: FormData, timeoutMs: number): Promise<T> {
  const scope = adminScope;
  const headers: Record<string, string> = { Accept: 'application/json' };
  if (csrfToken) headers['X-CSRF-Token'] = csrfToken;
  let response: Response;
  try { response = await fetch('/api/v1' + path, { method: 'POST', headers, credentials: 'same-origin', body, signal: AbortSignal.timeout(timeoutMs) }); }
  catch { throw new APIError(0, 'unavailable', '上传未完成，请检查连接并刷新备份列表确认结果。'); }
  if (!response.ok) {
    const data = await response.json().catch(() => ({})); const code = data.error?.code || 'request_failed';
    if (response.status === 401 && scope === adminScope) window.dispatchEvent(new Event('auth-expired'));
    throw new APIError(response.status, code, messages[code] || translateAPIMessage(data.error?.message || '上传失败'));
  }
  return response.json();
}

export interface Page<T> { items: T[]; total: number; page: number; pageSize: number; }
