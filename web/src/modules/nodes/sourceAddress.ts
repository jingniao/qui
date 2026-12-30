import type { NodeView, SourceAddressIssue } from './api';

// Display statuses whose last heartbeat is current enough to trust its source check.
const live = new Set(['online', 'degraded', 'core_error', 'error', 'applying', 'rollback']);

export interface SourceAddressAlert { failed: boolean; issues: SourceAddressIssue[]; }

/**
 * The Agent's report of configured outbound sources missing on the host, only
 * while the node is connected (statusKey from serverStatus). Null when there is
 * nothing to show, including Agents that do not report the check.
 */
export function sourceAddressAlert(node: NodeView, statusKey: string): SourceAddressAlert | null {
  const status = node.heartbeat?.source_address_status;
  if (!status || !live.has(statusKey)) return null;
  if (status.error) return { failed: true, issues: [] };
  return status.missing?.length ? { failed: false, issues: status.missing } : null;
}

export interface HostListAlert { pending: string[]; failed: string[]; }

/**
 * Server list domains the Agent has not resolved yet (pending) or failed to
 * refresh (failed), only while the node is connected. Null when every domain
 * resolved or the node has no server list.
 */
export function hostListAlert(node: NodeView, statusKey: string): HostListAlert | null {
  const status = node.heartbeat?.host_list_status;
  if (!status || !live.has(statusKey)) return null;
  const pending = status.pending || [], failed = status.failed || [];
  return pending.length || failed.length ? { pending, failed } : null;
}

export function describeHostListAlert(alert: HostListAlert): string {
  const parts: string[] = [];
  if (alert.pending.length) parts.push(`${alert.pending.length} 个域名等待解析（${alert.pending.join('、')}）`);
  if (alert.failed.length) parts.push(`${alert.failed.length} 个域名解析失败，暂用上次结果（${alert.failed.join('、')}）`);
  return `整台服务器名单：${parts.join('；')}`;
}

export function describeSourceIssue(issue: SourceAddressIssue): string {
  const where = [issue.address, issue.interface ? `网卡 ${issue.interface}` : ''].filter(Boolean).join(' / ');
  switch (issue.kind) {
    case 'host_source': return `整台服务器出口 ${issue.address?.includes(':') ? 'IPv6' : 'IPv4'} ${where}`;
    case 'core_source': return `代理流量出口 ${where}`;
    case 'inbound_egress': return `代理节点出口 IP ${where}`;
    case 'outbound_source': return `出站源绑定 ${where}`;
  }
}
