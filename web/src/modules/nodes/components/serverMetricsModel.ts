import { formatBytes as formatByteSize } from '../../../app/bytes';
import { authState } from '../../../app/auth';
import type { NodeMetricPoint } from '../api';
export interface SystemMetricPoint {
  time: number;
  tcp: number | null;
  udp: number | null;
  processes: number | null;
  load: number | null;
  cpu: number | null;
  memory: number | null;
  disk: number | null;
  connections: number | null;
  rxRate: number | null;
  txRate: number | null;
  retransRate?: number | null;
  memoryBytes: number | null;
  swapBytes: number | null;
  diskBytes: number | null;
}
export const formatBytes = (bytes: number | null | undefined, decimals = 1) => formatByteSize(bytes, decimals, undefined, 'TiB');

export function formatRate(bytesPerSec: number | null | undefined, decimals = 1): string {
  return bytesPerSec == null ? '—' : formatByteSize(bytesPerSec, decimals, undefined, 'GiB') + '/s';
}

function timeParts(timestamp: number): Record<string, string> {
  return Object.fromEntries(new Intl.DateTimeFormat('zh-CN', {
    timeZone: authState.timezone, year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23'
  }).formatToParts(new Date(timestamp)).map(part => [part.type, part.value]));
}

export function formatTimeHMS(timestamp: number): string {
  const p = timeParts(timestamp);
  return `${p.hour}:${p.minute}:${p.second}`;
}

export function formatTimeHM(timestamp: number): string {
  const p = timeParts(timestamp);
  return `${p.hour}:${p.minute}`;
}

export function formatTimeMD(timestamp: number): string {
  const p = timeParts(timestamp);
  return `${p.month}/${p.day}`;
}

/** Tooltip title: full local time in the panel timezone. */
export function formatTimeFull(timestamp: number): string {
  const p = timeParts(timestamp);
  return `${p.year}-${p.month}-${p.day} ${p.hour}:${p.minute}:${p.second}`;
}

/** x-axis tick: time only up to a day, date and time beyond. */
export function formatXTick(timestamp: number, spanMs: number): string {
  return spanMs > 86400000 ? `${formatTimeMD(timestamp)} ${formatTimeHM(timestamp)}` : formatTimeHM(timestamp);
}

/** Single metric value with the same units the chart cards use for the live value. */
export function formatMetricValue(key: MetricKey, value: number | null): string {
  if (value === null || !Number.isFinite(value)) return '—';
  if (key === 'rxRate' || key === 'txRate') return formatRate(value);
  if (key === 'memoryBytes' || key === 'swapBytes' || key === 'diskBytes') return formatBytes(value);
  if (key === 'retransRate') return value.toFixed(2) + '%';
  if (key === 'load') return value.toFixed(2);
  if (['cpu', 'memory', 'disk'].includes(key)) return value.toFixed(1) + '%';
  return Number.isInteger(value) ? String(value) : value.toFixed(1);
}

export type AxisUnit = 'percent' | 'bytes' | 'rate' | 'count' | 'load' | 'retrans' | 'ms';
/** Compact y-axis tick label. */
export function formatAxisTick(unit: AxisUnit, value: number): string {
  if (unit === 'percent') return `${value}%`;
  if (unit === 'ms') return `${Number(value.toFixed(2))} ms`;
  if (unit === 'bytes') return formatBytes(value);
  if (unit === 'rate') return formatRate(value);
  if (unit === 'retrans') return `${Number(value.toFixed(2))}%`;
  return String(Number(value.toFixed(2)));
}

/**
 * Chart.js draws on a canvas and cannot use Tailwind classes, so chart colours
 * live here. This is the only place the node chart colours are defined.
 */
export const CHART_COLORS = { tick: '#6E6E73', grid: 'rgba(0, 0, 0, 0.08)', tooltipBg: '#1D1D1F' } as const;

/** Fixed line colours of the 概况 charts, in series order; the 4th and 5th are also dashed. */
export const TREND_LINES: { color: string; dash?: number[] }[] = [
  { color: '#2f6fe0' }, { color: '#e08a00' }, { color: '#0f9d74' }, { color: '#8e44c9', dash: [6, 3] }, { color: '#5b6270', dash: [2, 3] }
];

/** 概况 charts: one unit per chart, so none needs a second axis. The first two stay visible, the rest sit under 更多指标. */
export interface TrendCard { id: string; title: string; unit: AxisUnit; max?: number; series: { key: MetricKey; label: string }[] }
export const trendCards: TrendCard[] = [
  { id: 'usage', title: 'CPU / 内存', unit: 'percent', max: 100, series: [{ key: 'cpu', label: 'CPU' }, { key: 'memory', label: '内存' }] },
  { id: 'network', title: '网络速率', unit: 'rate', series: [{ key: 'rxRate', label: '下载' }, { key: 'txRate', label: '上传' }] }
];
export const moreTrendCards: TrendCard[] = [
  { id: 'disk', title: '硬盘', unit: 'percent', max: 100, series: [{ key: 'disk', label: '硬盘' }] },
  { id: 'load', title: '1 分钟负载', unit: 'load', series: [{ key: 'load', label: '负载' }] },
  { id: 'tcp', title: 'TCP 连接', unit: 'count', series: [{ key: 'tcp', label: 'TCP' }] },
  { id: 'udp', title: 'UDP 套接字', unit: 'count', series: [{ key: 'udp', label: 'UDP' }] },
  { id: 'processes', title: '进程数', unit: 'count', series: [{ key: 'processes', label: '进程数' }] },
  { id: 'retrans', title: 'TCP 重传率', unit: 'retrans', series: [{ key: 'retransRate', label: '重传率' }] }
];

const isMeasured = (value: unknown): value is number => typeof value === 'number' && Number.isFinite(value);
/**
 * Chart.js line data with "缺测处断线": a null y is emitted for unmeasured
 * points and between neighbours more than 1.5 x the sampling step apart.
 */
export function seriesData(points: SystemMetricPoint[], key: MetricKey, intervalSeconds: number): { x: number; y: number | null }[] {
  const limit = intervalSeconds * 1500;
  const out: { x: number; y: number | null }[] = [];
  let previous: number | null = null;
  for (const p of points) {
    const v = p[key];
    if (!isMeasured(v)) { out.push({ x: p.time, y: null }); previous = null; continue; }
    if (previous !== null && p.time - previous > limit) out.push({ x: (previous + p.time) / 2, y: null });
    out.push({ x: p.time, y: v });
    previous = p.time;
  }
  return out;
}

const measured = (value: unknown): number | null => typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : null;
export function metricPoint(p: NodeMetricPoint): SystemMetricPoint {
  return {
    time: Date.parse(p.at),
    cpu: measured(p.cpuPercent),
    memory: measured(p.memoryPercent),
    disk: measured(p.diskPercent),
    connections: measured(p.activeConnections),
    rxRate: measured(p.rxBytesPerSecond),
    txRate: measured(p.txBytesPerSecond),
    tcp: measured(p.tcpConnections),
    udp: measured(p.udpSockets),
    processes: measured(p.processCount),
    load: measured(p.load1),
    retransRate: measured(p.tcpRetransPercent),
    memoryBytes: measured(p.memoryUsedBytes),
    swapBytes: measured(p.swapUsedBytes),
    diskBytes: measured(p.diskUsedBytes)
  };
}
export type MetricKey = Exclude<keyof SystemMetricPoint, 'time'>;
