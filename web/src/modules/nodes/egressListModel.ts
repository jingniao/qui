import type { EgressList, EgressMode } from './api';
import type { ServiceSet } from '../routing/api';
import { ipv4, ipv6 } from './networkValidation';

export const EGRESS_MODE_OPTIONS: { value: EgressMode; label: string }[] = [
  { value: '', label: '所有流量都用这个 IP' },
  { value: 'only_listed', label: '只有名单里的用这个 IP' },
  { value: 'except_listed', label: '除了名单里的，都用这个 IP' }
];

export function egressModeLabel(mode: EgressMode): string {
  return EGRESS_MODE_OPTIONS.find(option => option.value === mode)?.label ?? mode;
}

export const HOST_LIST_HINT = '域名按定时解析结果匹配，CDN 网站可能有漏判；只匹配该域名本身，不含子域名';

/** A server list may reference any enabled egress list rule set without external sources. */
export function hostListEligible(set: ServiceSet): boolean {
  return set.purpose === 'egress_list' && set.enabled && !set.sources.length;
}

/**
 * The entries a server list leaves out of a rule set, e.g. "5 条域名后缀";
 * '' when every entry applies. The server list matches by address, so it only
 * uses exact domains and IP/CIDR entries.
 */
export function hostListIgnoredEntries(set: ServiceSet): string {
  const wildcards = set.domains.filter(domain => domain.includes('*')).length;
  return [
    set.suffixes.length ? `${set.suffixes.length} 条域名后缀` : '',
    set.keywords?.length ? `${set.keywords.length} 条关键词` : '',
    wildcards ? `${wildcards} 条通配域名` : ''
  ].filter(Boolean).join('、');
}

export function emptyEgressList(): EgressList {
  return { domains: [], suffixes: [], keywords: [], cidrs: [], serviceIds: [] };
}

function ipOrCidr(value: string): boolean {
  const [address, prefix, extra] = value.split('/');
  if (extra !== undefined) return false;
  if (prefix !== undefined && !/^\d{1,3}$/.test(prefix)) return false;
  if (ipv4(address)) return prefix === undefined || Number(prefix) <= 32;
  if (ipv6(address)) return prefix === undefined || Number(prefix) <= 128;
  return false;
}

/**
 * One entry per line: `suffix:` marks a domain suffix, `keyword:` a domain
 * keyword, an IP address or CIDR is an IP entry, anything else an exact domain.
 * The server list accepts only exact domains and IP/CIDR entries.
 */
export function parseEgressListText(text: string, host: boolean, serviceIds: string[] = []): EgressList {
  const list = emptyEgressList();
  for (const raw of text.split('\n')) {
    const line = raw.trim();
    if (!line) continue;
    const lower = line.toLowerCase();
    if (lower.startsWith('suffix:') || lower.startsWith('keyword:')) {
      if (host) throw new Error('整台服务器名单只能写域名和 IP/CIDR');
      const value = line.slice(line.indexOf(':') + 1).trim();
      if (!value) throw new Error(`名单条目「${line}」缺少内容`);
      (lower.startsWith('suffix:') ? list.suffixes : list.keywords).push(value);
    } else if (ipOrCidr(line)) {
      list.cidrs.push(line);
    } else {
      list.domains.push(line);
    }
  }
  list.serviceIds = [...serviceIds];
  return list;
}

export function formatEgressListText(list: EgressList | undefined): string {
  if (!list) return '';
  return [
    ...list.domains,
    ...list.suffixes.map(value => `suffix:${value}`),
    ...list.keywords.map(value => `keyword:${value}`),
    ...list.cidrs
  ].join('\n');
}
