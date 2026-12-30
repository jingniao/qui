import type { LatencyPoint } from '../api';
import { latencyMs, loss, usable } from './latencySeries';
import type { ChartDataset } from './MetricLineChart.vue';
import { TREND_LINES } from './serverMetricsModel';

/** One chart line with a break (null) at unusable samples and across gaps over 1.5 x the step. */
export function chartLine(
  points: LatencyPoint[],
  intervalSeconds: number,
  value: (point: LatencyPoint) => number | null
): { x: number; y: number | null }[] {
  const limit = Math.max(1, intervalSeconds) * 1500;
  const out: { x: number; y: number | null }[] = [];
  let previous: number | null = null;
  for (const point of [...points].sort((a, b) => Date.parse(a.at) - Date.parse(b.at))) {
    const at = Date.parse(point.at);
    if (!Number.isFinite(at)) continue;
    const v = value(point);
    if (v === null) { out.push({ x: at, y: null }); previous = null; continue; }
    if (previous !== null && at - previous > limit) out.push({ x: (previous + at) / 2, y: null });
    out.push({ x: at, y: v });
    previous = at;
  }
  return out;
}

export const formatLatencyValue = (v: number) => `${Number.isInteger(v) ? v : v.toFixed(1)} ms`;
export const formatLossValue = (v: number) => `${Number.isInteger(v) ? v : v.toFixed(1)}%`;

/** One line per target: the latency in ms, or the loss as percent of failed probes per sample. */
export function buildLatencyDatasets(
  targets: { target: { id: string; label: string }; colorIndex: number; points: LatencyPoint[] }[],
  intervalSeconds: number,
  kind: 'latency' | 'loss'
): ChartDataset[] {
  const value = kind === 'latency'
    ? (p: LatencyPoint) => (usable(p) ? latencyMs(p) : null)
    : (p: LatencyPoint) => { const l = loss(p); return l === null ? null : l * 100; };
  return targets.map(({ target, colorIndex, points }) => ({
    ...TREND_LINES[colorIndex], label: target.label, fill: targets.length === 1,
    data: chartLine(points, intervalSeconds, value), format: kind === 'latency' ? formatLatencyValue : formatLossValue
  }));
}
