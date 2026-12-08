export interface PendingCleanupNode { nodeId: string; name: string; reason: string; }
export interface DeletionResult { pendingNodes: PendingCleanupNode[]; }
export interface DeletionPreview {
  schemes: { id: string; name: string }[];
  tunnels: { id: string; name: string }[];
  rules: { id: string; name: string }[];
  inbounds: { id: string; name: string; nodeName: string }[];
  // Only a server deletion fills these: configuration that loses its purpose
  // with the server is removed, and what still works without it is rewritten.
  outbounds?: { id: string; name: string; nodeName: string }[];
  outboundGroups?: { id: string; name: string; nodeName: string }[];
  proxyChains?: { id: string; name: string }[];
  policies?: { id: string; name: string }[];
  serverEgressGroups?: { id: string; name: string }[];
  changes?: DeletionChange[];
  blockers: { kind: string; id: string; name: string }[];
}
export interface DeletionChange { kind: string; id: string; name: string; change: string; }
const onServer = (items: { id: string; name: string; nodeName: string }[] | undefined) => (items ?? []).map(item => ({ ...item, name: `${item.nodeName} · ${item.name}` }));
export function deletionGroups(preview: DeletionPreview) {
  return [
    { label: '中转方案', items: preview.schemes },
    { label: '隧道', items: preview.tunnels },
    { label: '隧道规则', items: preview.rules },
    { label: '入站', items: onServer(preview.inbounds) },
    { label: '出站', items: onServer(preview.outbounds) },
    { label: '出口组', items: onServer(preview.outboundGroups) },
    { label: '代理链', items: preview.proxyChains ?? [] },
    { label: '分流规则', items: preview.policies ?? [] },
    { label: '服务器出站组', items: preview.serverEgressGroups ?? [] },
  ].filter(group => group.items.length);
}
export function pendingCleanupMessage(pendingNodes: PendingCleanupNode[] | undefined): string {
  return pendingNodes?.length ? `；以下节点离线或应用失败，将在恢复后自动清理：${pendingNodes.map(node => node.name).join('、')}` : '';
}
