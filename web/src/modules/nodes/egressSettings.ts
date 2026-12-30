import type { EgressMode } from './api';
import { emptyEgressList, parseEgressListText } from './egressListModel';
import { ipv4, ipv6 } from './networkValidation';

/** The outbound network of one server as its settings page edits it: lists are text plus rule set IDs. */
export interface NetworkSnapshot {
  outboundSourceIp: string; outboundInterface: string; hostSourceIpv4: string; hostSourceIpv6: string;
  outboundSourceMode: EgressMode; outboundListText: string; outboundServiceIds: string[];
  hostSourceMode: EgressMode; hostListText: string; hostServiceIds: string[];
}

export type EgressTarget = 'core' | 'host';

/** What each half is called and which fields it owns. */
export const EGRESS_TARGETS = {
  core: {
    name: '代理流量', note: '用户经这台服务器上网的流量',
    ips: [{ key: 'outboundSourceIp', label: '出口 IP' }],
    mode: 'outboundSourceMode', text: 'outboundListText', ids: 'outboundServiceIds',
    placeholder: '每行一条：netflix.com\nsuffix:openai.com\nkeyword:google\n8.8.8.8/32'
  },
  host: {
    name: '整台服务器', note: '这台机器的所有连接，代理流量单独指定的除外',
    ips: [{ key: 'hostSourceIpv4', label: '出口 IPv4' }, { key: 'hostSourceIpv6', label: '出口 IPv6' }],
    mode: 'hostSourceMode', text: 'hostListText', ids: 'hostServiceIds',
    placeholder: '每行一条：example.com\n1.1.1.0/24'
  }
} as const;

export const interfacePattern = /^[A-Za-z0-9_.:-]{1,15}$/;

/** A list mode only exists while its IP does. */
export function egressModeOf(value: NetworkSnapshot, target: EgressTarget): EgressMode {
  const spec = EGRESS_TARGETS[target];
  return spec.ips.some(ip => value[ip.key]) ? value[spec.mode] : '';
}

function targetList(value: NetworkSnapshot, target: EgressTarget) {
  const { name, text, ids } = EGRESS_TARGETS[target];
  if (!egressModeOf(value, target)) return emptyEgressList();
  const list = parseEgressListText(value[text], target === 'host', value[ids]);
  if (!Object.values(list).some(entries => entries.length)) throw new Error(`${name}的名单至少填写一条或选择一个规则集`);
  return list;
}

/** Throws the first reason this half cannot be saved. */
export function checkEgress(value: NetworkSnapshot, target: EgressTarget) {
  if (target === 'core') {
    if (value.outboundSourceIp && !ipv4(value.outboundSourceIp) && !ipv6(value.outboundSourceIp)) {
      throw new Error('代理流量出口 IP 需要有效 IPv4 或 IPv6 地址');
    }
    if (value.outboundInterface && !interfacePattern.test(value.outboundInterface)) {
      throw new Error('代理流量网卡名需为 1～15 个字母、数字或 _ . : -');
    }
  } else {
    if (value.hostSourceIpv4 && !ipv4(value.hostSourceIpv4)) throw new Error('整台服务器出口 IPv4 格式无效');
    if (value.hostSourceIpv6 && !ipv6(value.hostSourceIpv6)) throw new Error('整台服务器出口 IPv6 格式无效');
  }
  targetList(value, target);
}

/** The API shape. Clearing an IP sends the all-traffic mode with an empty list, which the panel requires. */
export function networkBody(value: NetworkSnapshot) {
  checkEgress(value, 'core');
  checkEgress(value, 'host');
  return {
    outboundSourceIp: value.outboundSourceIp,
    outboundInterface: value.outboundInterface,
    hostSourceIpv4: value.hostSourceIpv4,
    hostSourceIpv6: value.hostSourceIpv6,
    outboundSourceMode: egressModeOf(value, 'core'),
    outboundSourceList: targetList(value, 'core'),
    hostSourceMode: egressModeOf(value, 'host'),
    hostSourceList: targetList(value, 'host')
  };
}
