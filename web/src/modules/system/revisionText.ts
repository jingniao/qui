import type { Revision, RevisionChange } from './deploymentApi';

// Shared by the version timeline and the diff dialog, in the order a summary lists them.
const categoryLabels: Record<string, string> = {
  policies: '分流规则', outbounds: '出站', outbound_groups: '出口组', proxy_chains: '代理链',
  inbounds: '入站', users: '用户', credentials: '凭据', logging: '记录设置', network: '出站网络'
};
const categoryOrder = Object.keys(categoryLabels);
export function categoryLabel(category: string): string { return categoryLabels[category] || category; }

const kindLabels: Record<string, string> = { added: '新增', removed: '移除', modified: '修改' };
export function kindLabel(kind: string): string { return kindLabels[kind] || kind; }

/** 修改入站、新增用户 2: the changed objects, not the changed fields. */
export function changeBrief(changes: Pick<RevisionChange, 'category' | 'id' | 'kind'>[]): string {
  const objects = new Map(changes.map(change => [`${change.category}/${change.id}`, change]));
  const rank = (category: string) => { const index = categoryOrder.indexOf(category); return index < 0 ? categoryOrder.length : index; };
  const counts = new Map<string, number>();
  for (const change of [...objects.values()].sort((a, b) => rank(a.category) - rank(b.category) || a.kind.localeCompare(b.kind))) {
    const label = kindLabel(change.kind) + categoryLabel(change.category);
    counts.set(label, (counts.get(label) || 0) + 1);
  }
  return [...counts].map(([label, count]) => count > 1 ? `${label} ${count}` : label).join('、') || '配置没有变化';
}

export function isAutoRevision(revision: Pick<Revision, 'summary'>): boolean { return revision.summary.startsWith('auto:'); }

const autoSummaries: Record<string, string> = {
  'baseline before upgrade': '升级前的基线版本', 'relay cleanup': '清理中转配置',
  'post-deploy reconcile': '发布后同步用户', 'post-rollback reconcile': '回滚后同步用户', 'startup reconcile': '面板启动后同步用户'
};
const userReasons: Record<string, string> = {
  'node group updated': '的节点分组更新', 'node group deleted': '的节点分组删除', 'credentials reset': '重置凭据',
  updated: '更新', renewed: '续期', deleted: '删除', disabled: '停用', reactivated: '恢复访问', expired: '到期', quota_exceeded: '额度用尽'
};
const userPattern = new RegExp(`^user (.+?) (${Object.keys(userReasons).join('|')})$`);

/** The panel writes automatic summaries in English; anything unknown is shown as written. */
export function revisionTitle(summary: string): string {
  if (!summary.startsWith('auto:')) return summary.replace(/^(身份恢复：重新下发 )r(\d+)$/, '$1#$2');
  const parts: string[] = [], users = new Map<string, string[]>();
  for (const part of summary.slice(5).trim().split('; ')) {
    const user = userPattern.exec(part), certificate = /^certificate (.+) renewed$/.exec(part);
    if (user) users.set(user[2], [...(users.get(user[2]) || []), user[1]]);
    else parts.push(certificate ? `证书 ${certificate[1]} 续期` : autoSummaries[part] || part);
  }
  for (const [reason, names] of users) parts.push(`用户 ${names.join('、')} ${userReasons[reason]}`);
  return parts.join('；');
}
