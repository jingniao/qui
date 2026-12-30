import type { NodeTuningInput, NodeTuning } from '../../api';

export interface TuningField {
  key: string;
  label: string;
  help: string;
  choices?: string[];
  min?: number;
  max?: number;
  /** The value is a byte count. */
  bytes?: boolean;
  /** Names for the values of a small enumeration. */
  labels?: Record<string, string>;
}

export type KeyStatus = 'panel' | 'external' | 'default' | 'drift' | 'unavailable';

export const tuningFields: TuningField[] = [
  {
    key: 'net.ipv4.tcp_congestion_control',
    label: '拥塞控制',
    choices: ['bbr', 'cubic', 'reno', 'htcp', 'hybla', 'bbr2', 'bbr3'],
    help: 'BBR 在长距离、有丢包的线路上吞吐更稳定。'
  },
  {
    key: 'net.core.default_qdisc',
    label: '排队算法',
    choices: ['fq', 'fq_codel', 'cake', 'pfifo_fast'],
    help: 'fq 能为 BBR 提供精确的发送节奏。'
  },
  {
    key: 'net.ipv4.tcp_slow_start_after_idle',
    label: '空闲后慢启动',
    min: 0,
    max: 1,
    help: '关闭后，长连接空闲一阵再传输不用重新提速。',
    labels: { '0': '关闭', '1': '开启' }
  },
  {
    key: 'net.ipv4.tcp_notsent_lowat',
    label: '未发送缓冲阈值',
    min: 16384,
    max: 16777216,
    help: '减少发送端排队堆积，降低交互延迟。',
    bytes: true
  },
  {
    key: 'net.ipv4.tcp_rmem',
    label: 'TCP 接收缓冲上限',
    min: 4194304,
    max: 268435456,
    help: '长距离大带宽线路需要足够缓冲。',
    bytes: true
  },
  {
    key: 'net.ipv4.tcp_wmem',
    label: 'TCP 发送缓冲上限',
    min: 4194304,
    max: 268435456,
    help: '决定单连接在长延迟线路上的发送窗口。',
    bytes: true
  },
  {
    key: 'net.core.rmem_max',
    label: '全局接收缓冲上限',
    min: 212992,
    max: 268435456,
    help: 'Hysteria2、TUIC 等 UDP 传输需要足够上限。',
    bytes: true
  },
  {
    key: 'net.core.wmem_max',
    label: '全局发送缓冲上限',
    min: 212992,
    max: 268435456,
    help: 'Hysteria2、TUIC 等 UDP 传输需要足够上限。',
    bytes: true
  },
  {
    key: 'net.ipv4.tcp_mtu_probing',
    label: 'MTU 探测',
    min: 0,
    max: 2,
    help: '中转线路上自动避开大包被丢弃的问题。',
    labels: { '0': '关闭', '1': '遇到问题时探测', '2': '始终探测' }
  },
  {
    key: 'fs.file-max',
    label: '文件句柄上限',
    min: 65536,
    max: 16777216,
    help: '系统最多能打开的文件数，高并发时要够用。'
  },
  {
    key: 'net.core.somaxconn',
    label: '连接队列',
    min: 128,
    max: 65535,
    help: '突发新建连接较多时防止被拒绝。'
  },
  {
    key: 'net.ipv4.tcp_max_syn_backlog',
    label: '半连接队列',
    min: 128,
    max: 262144,
    help: '突发握手较多时防止超时或丢弃。'
  },
  {
    key: 'net.ipv4.tcp_fastopen',
    label: 'TCP Fast Open',
    min: 0,
    max: 3,
    help: '核心目前没有启用，通常保持默认。',
    labels: { '0': '关闭', '1': '仅客户端', '2': '仅服务端', '3': '两端都开' }
  },
  {
    key: 'net.ipv4.tcp_ecn',
    label: '拥塞通知 ECN',
    min: 0,
    max: 2,
    help: '建议保持默认，主动启用可能被沿途旧设备丢包。',
    labels: { '0': '关闭', '1': '主动启用', '2': '仅响应对方' }
  },
  {
    key: 'net.ipv4.tcp_tw_reuse',
    label: 'TIME_WAIT 重用',
    min: 0,
    max: 2,
    help: '缓解出向端口耗尽。',
    labels: { '0': '关闭', '1': '开启', '2': '仅本机回环' }
  },
  {
    key: 'net.core.rmem_default',
    label: '默认接收缓冲',
    min: 212992,
    max: 268435456,
    help: '没有单独设置缓冲的套接字使用此大小。',
    bytes: true
  },
  {
    key: 'net.core.wmem_default',
    label: '默认发送缓冲',
    min: 212992,
    max: 268435456,
    help: '没有单独设置缓冲的套接字使用此大小。',
    bytes: true
  },
  {
    key: 'net.ipv4.udp_rmem_min',
    label: 'UDP 接收保底',
    min: 4096,
    max: 1048576,
    help: '内存紧张时 UDP 仍能保留的缓冲。',
    bytes: true
  },
  {
    key: 'net.ipv4.udp_wmem_min',
    label: 'UDP 发送保底',
    min: 4096,
    max: 1048576,
    help: '内存紧张时 UDP 仍能保留的缓冲。',
    bytes: true
  }
];

function tuningValue(key: string, value?: string): string | undefined {
  if (value !== undefined && (key === 'net.ipv4.tcp_rmem' || key === 'net.ipv4.tcp_wmem')) {
    return value.trim().split(/\s+/).at(-1);
  }
  return value;
}

/** A value as people read it: named choices, sizes in KiB / MiB, and only the maximum of tcp_rmem / tcp_wmem. */
export function tuningValueText(field: TuningField, raw?: string): string {
  const value = tuningValue(field.key, raw)?.trim();
  if (!value) return '—';
  if (field.labels?.[value]) return field.labels[value];
  if (!field.bytes || !/^-?\d+$/.test(value)) return value;
  const bytes = Number(value);
  if (bytes < 0 || bytes >= 4294967295) return '不限制';
  if (bytes >= 1024 * 1024) return `${Number((bytes / 1024 / 1024).toFixed(2))} MiB`;
  return bytes >= 1024 ? `${Number((bytes / 1024).toFixed(1))} KiB` : `${bytes} B`;
}

/** An entered number outside the allowed range. Empty means "do not set" and is fine. */
export function outOfRange(field: TuningField, raw: string): boolean {
  const value = raw.trim();
  if (!value || field.choices) return false;
  return !/^\d+$/.test(value) || Number(value) < field.min! || Number(value) > field.max!;
}

export function keyStatus(key: string, t: any, host: any): KeyStatus {
  const probe = host?.tuningProbeStatus || host?.tuning_probe_status;
  if (probe && probe !== 'ready') return 'unavailable';
  const keys = host?.tuningKeys || host?.tuning_keys;
  if (probe && !Array.isArray(keys)) return 'unavailable';
  if (Array.isArray(keys)) {
    const k = keys.find((x: any) => x.key === key);
    if ((!k && probe) || (k && (!k.present || !k.writable))) return 'unavailable';
  }
  const current = tuningValue(key, t?.current?.[key]);
  const desired = tuningValue(key, t?.desired?.[key]);
  if (desired !== undefined && desired !== '') {
    return current === desired ? 'panel' : 'drift';
  }
  const sources = host?.sysctlSources || host?.sysctl_sources;
  if (Array.isArray(sources)) {
    const src = sources.find((s: any) => s.key === key);
    if (src && src.file !== '99-proxy-tuning.conf' && src.value !== undefined && current === tuningValue(key, src.value)) {
      return 'external';
    }
  }
  return 'default';
}

export function algorithmOptions(kind: 'cc' | 'qdisc', host: any, current?: string, install = false): { value: string; label: string }[] {
  const avail = kind === 'cc'
    ? (host?.congestionAvailable ?? host?.congestion_available)
    : (host?.qdiscAvailable ?? host?.qdisc_available);
  const load = kind === 'cc'
    ? (host?.congestionLoadable ?? host?.congestion_loadable)
    : (host?.qdiscLoadable ?? host?.qdisc_loadable);
  const fallback = tuningFields.find(f => f.key === (kind === 'cc' ? 'net.ipv4.tcp_congestion_control' : 'net.core.default_qdisc'))!.choices!;
  const result: { value: string; label: string }[] = [];
  const seen = new Set<string>();
  const estimated = avail === undefined && load === undefined && !host?.tuningProbeStatus && !host?.tuning_probe_status;
  for (const v of avail ?? (estimated ? fallback : [])) {
    if (!seen.has(v)) {
      seen.add(v);
      result.push({ value: v, label: estimated ? `${v}（旧 Agent 未确认）` : v });
    }
  }
  for (const v of load ?? []) {
    if (!seen.has(v)) {
      seen.add(v);
      result.push({ value: v, label: `${v}（可加载）` });
    }
  }
  if (current && !seen.has(current)) {
    result.unshift({ value: current, label: current });
  }
  const target = kind === 'cc' ? 'bbr' : 'fq';
  if (install && (host?.tuningModuleInstallSupported || host?.tuning_module_install_supported) && !seen.has(target) && current !== target) {
    result.push({value: target, label: target + '（按需补装）'});
  }
  return result;
}

export function adoptExternal(draft: Record<string, string>, t: any, host: any): Record<string, string> {
  const result = { ...draft };
  const sources = host?.sysctlSources || host?.sysctl_sources || [];
  for (const s of sources) {
    if (keyStatus(s.key, {}, host) !== 'unavailable' && s.file !== '99-proxy-tuning.conf' && s.value !== undefined && tuningValue(s.key, t?.current?.[s.key]) === tuningValue(s.key, s.value)) {
      const field = tuningFields.find(f => f.key === s.key);
      const value = tuningValue(s.key, s.value)!;
      const choices = field && valueChoices(field, host);
      if (field && (!choices || choices.includes(value))) result[s.key] = value;
    }
  }
  return result;
}

export function applyAdvice(draft: Record<string, string>, items: { key: string; value: string }[], available?: Set<string>, host?: any, install = false): Record<string, string> {
  return applyPreset(draft, { settings: Object.fromEntries(items.map(item => [item.key, item.value])) }, available, host, install);
}

function valueChoices(field: TuningField, host: any, install = false): string[] | undefined {
  if (field.key === 'net.ipv4.tcp_congestion_control' || field.key === 'net.core.default_qdisc') {
    return algorithmOptions(field.key === 'net.ipv4.tcp_congestion_control' ? 'cc' : 'qdisc', host, undefined, install).map(option => option.value);
  }
  return field.choices;
}

export function tuningStatus(status: string): string {
  return ({ pending: '等待 Agent 执行', applied: '已应用', cleared: '已清除', failed: '执行失败', unconfirmed: '结果未确认' } as Record<string, string>)[status] || '未知状态';
}

/** Complete draft for every whitelisted key: an empty value selects the "不设置" option. */
export function tuningDraft(settings: Record<string, string> = {}): Record<string, string> {
  const draft: Record<string, string> = {};
  for (const field of tuningFields) {
    const value = settings[field.key];
    draft[field.key] = typeof value === 'string' ? value : '';
  }
  return draft;
}

export function tuningRequest(nodeId: string, draft: Record<string, string>, clear = false, available?: Set<string>, host?: any, install = false): NodeTuningInput {
  if (clear) return { settings: {}, clear: true, confirmNodeId: nodeId };
  const settings: Record<string, string> = {};
  for (const [key, raw] of Object.entries(draft)) {
    if (available && !available.has(key)) continue;
    const value = raw.trim();
    if (!value) continue;
    const field = tuningFields.find(f => f.key === key);
    if (!field) throw new Error('非白名单参数：' + key);
    const choices = valueChoices(field, host, install);
    if (choices ? !choices.includes(value) : !/^\d+$/.test(value) || !Number.isSafeInteger(Number(value)) || Number(value) < field.min! || Number(value) > field.max!) throw new Error('参数超出允许范围：' + key);
    settings[key] = value;
  }
  if (!Object.keys(settings).length) throw new Error('请填写至少一个参数；恢复原值请使用清除调优');
  const hasTarget = settings['net.ipv4.tcp_congestion_control'] === 'bbr' || settings['net.core.default_qdisc'] === 'fq';
  return { settings, clear: false, confirmNodeId: nodeId, ...(install && hasTarget && (host?.tuningModuleInstallSupported || host?.tuning_module_install_supported) ? {installMissingModules:true} : {}) };
}

export interface TuningPreset {
  name: string;
  /** Which servers it suits. */
  summary: string;
  /** What it does to the buffers, the part the presets differ in. */
  buffers: string;
  settings: Record<string, string>;
}

export const tuningPresets: TuningPreset[] = [
  {
    name: '通用代理',
    summary: '只开 BBR 和低延迟项',
    buffers: '缓冲用初始值',
    settings: {
      'net.ipv4.tcp_congestion_control': 'bbr',
      'net.core.default_qdisc': 'fq',
      'net.ipv4.tcp_slow_start_after_idle': '0',
      'net.ipv4.tcp_notsent_lowat': '131072'
    }
  },
  {
    name: '高带宽长距离',
    summary: '跨洋或大带宽线路',
    buffers: '缓冲 32 MiB',
    settings: {
      'net.ipv4.tcp_congestion_control': 'bbr',
      'net.core.default_qdisc': 'fq',
      'net.ipv4.tcp_slow_start_after_idle': '0',
      'net.ipv4.tcp_notsent_lowat': '131072',
      'net.ipv4.tcp_rmem': '33554432',
      'net.ipv4.tcp_wmem': '33554432',
      'net.core.rmem_max': '33554432',
      'net.core.wmem_max': '33554432'
    }
  },
  {
    name: 'QUIC/Hysteria2',
    summary: '以 UDP 类协议为主',
    buffers: '全局缓冲 8 MiB',
    settings: {
      'net.ipv4.tcp_congestion_control': 'bbr',
      'net.core.default_qdisc': 'fq',
      'net.ipv4.tcp_slow_start_after_idle': '0',
      'net.ipv4.tcp_notsent_lowat': '131072',
      'net.core.rmem_max': '8388608',
      'net.core.wmem_max': '8388608'
    }
  },
  {
    name: '小内存 VPS',
    summary: '内存较小的机器',
    buffers: '缓冲 8 MiB',
    settings: {
      'net.ipv4.tcp_congestion_control': 'bbr',
      'net.core.default_qdisc': 'fq',
      'net.ipv4.tcp_slow_start_after_idle': '0',
      'net.ipv4.tcp_notsent_lowat': '131072',
      'net.ipv4.tcp_rmem': '8388608',
      'net.ipv4.tcp_wmem': '8388608',
      'net.core.rmem_max': '8388608',
      'net.core.wmem_max': '8388608'
    }
  }
];

/** Merge a preset into the draft; keys the preset does not name keep their draft value. */
export function applyPreset(draft: Record<string, string>, preset: { settings: Record<string, string> }, available?: Set<string>, host?: any, install = false): Record<string, string> {
  const result: Record<string, string> = { ...draft };
  for (const [key, value] of Object.entries(preset.settings)) {
    const field = tuningFields.find(f => f.key === key);
    const choices = field && valueChoices(field, host, install);
    if ((!available || available.has(key)) && (!choices || choices.includes(value))) {
      result[key] = value;
    }
  }
  return result;
}

/** Keys that are desired now but empty in the draft: submitting restores their initial value. */
export function revertedKeys(desired: Record<string, string>, draft: Record<string, string>): string[] {
  const result: string[] = [];
  for (const [key, val] of Object.entries(desired)) {
    if (val && !draft[key]) {
      result.push(key);
    }
  }
  return result;
}

/** A preset replaces the whole draft; keys it does not name go back to their initial value. */
export function presetDraft(preset: TuningPreset, available?: Set<string>, host?: any, install = false): Record<string, string> {
  return { ...tuningDraft(), ...applyPreset({}, preset, available, host, install) };
}

export function sameSettings(a: Record<string, string>, b: Record<string, string>): boolean {
  return tuningFields.every(({ key }) => (a[key] || '') === (b[key] || ''));
}
