import type { LatencyPoint } from '../api';

export function loss(point: Pick<LatencyPoint, 'sent' | 'failed'>): number | null {
  return point.sent > 0 ? Math.max(0, Math.min(1, point.failed / point.sent)) : null;
}
// The Agent reports the median connect time of each sample; avgMs is only a
// fallback for a panel that fills it.
export function latencyMs(point: LatencyPoint): number | null {
  const value = point.medianMs ?? point.avgMs;
  return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : null;
}
export function usable(point: LatencyPoint): boolean {
  return point.sent > point.failed && latencyMs(point) !== null;
}
export function segments(points: LatencyPoint[], intervalSeconds: number, start: number, end: number): LatencyPoint[][] {
  const result: LatencyPoint[][] = [];
  let current: LatencyPoint[] = [];
  let previous = -Infinity;
  for (const point of [...points].sort((a, b) => Date.parse(a.at) - Date.parse(b.at))) {
    const at = Date.parse(point.at);
    if (!Number.isFinite(at) || at < start || at > end) continue;
    if (!usable(point) || at - previous > Math.max(1, intervalSeconds) * 1500) {
      if (current.length) result.push(current);
      current = [];
    }
    if (usable(point)) current.push(point);
    previous = at;
  }
  if (current.length) result.push(current);
  return result;
}

export function nearestPoint(points: LatencyPoint[], targetMs: number): LatencyPoint | null {
  if (!points.length || !Number.isFinite(targetMs)) return null;
  let closest = points[0];
  let minDiff = Math.abs(Date.parse(points[0].at) - targetMs);
  for (let i = 1; i < points.length; i++) {
    const at = Date.parse(points[i].at);
    if (!Number.isFinite(at)) continue;
    const diff = Math.abs(at - targetMs);
    if (diff < minDiff) {
      minDiff = diff;
      closest = points[i];
    }
  }
  return closest;
}

export function describePointLatency(point: LatencyPoint, isBucket: boolean): string {
  const value = latencyMs(point);
  if (value === null) return '—';
  const msText = `${Number.isInteger(value) ? value : value.toFixed(2)} ms`;
  if (isBucket && point.minMs != null && point.maxMs != null) {
    const minText = Number.isInteger(point.minMs) ? String(point.minMs) : point.minMs.toFixed(2);
    const maxText = Number.isInteger(point.maxMs) ? String(point.maxMs) : point.maxMs.toFixed(2);
    return `平均中位 ${msText}（区间 ${minText}–${maxText}）`;
  }
  return `中位 ${msText}`;
}
