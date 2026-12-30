import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import ts from 'typescript';
const source = readFileSync(new URL('../src/modules/nodes/components/latencySeries.ts', import.meta.url), 'utf8');
const code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.ESNext } }).outputText;
const api = await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`);
const at = Date.parse('2026-10-28T00:00:00Z');
const point = (offset, change = {}) => ({ at: new Date(at + offset * 1000).toISOString(), avgMs: 20, minMs: 10, maxMs: 30, sent: 3, failed: 0, ...change });
assert.deepEqual(api.segments([], 300, at, at + 86400000), []);
assert.equal(api.segments([point(0), point(300), point(900)], 300, at, at + 86400000).length, 2);
assert.equal(api.segments([point(0), point(450)], 300, at, at + 86400000).length, 1);
assert.equal(api.segments([point(0), point(451)], 300, at, at + 86400000).length, 2);
const failed = point(300, { sent: 3, failed: 3, avgMs: 10 });
assert.equal(api.usable(failed), false);
assert.deepEqual(api.segments([point(0), failed, point(600)], 300, at, at + 86400000).map(part => part.length), [1, 1]);
assert.equal(api.segments([point(0), point(300, { avgMs: null }), point(600)], 300, at, at + 86400000).length, 2);
assert.equal(api.segments([point(-1), point(86401)], 300, at, at + 86400000).length, 0);
assert.deepEqual(api.segments([failed], 300, at, at + 86400000), []);
assert.equal(api.loss(failed), 1);
assert.equal(api.loss({ sent: 0, failed: 0 }), null);
assert.equal(api.loss({ sent: 3, failed: 1 }), 1 / 3);
assert.equal(api.loss({ sent: 3, failed: 8 }), 1);
assert.equal(api.usable(point(0, { avgMs: NaN })), false);
assert.equal(api.usable(point(0, { avgMs: -1 })), false);
console.log('PASS LATENCY gaps: missing intervals, 1.5x boundary, null and fully failed samples break lines; loss and empty series');

// The Agent reports medians only; the chart must plot medianMs when avgMs is null.
const median = { at: new Date(at).toISOString(), medianMs: 42, avgMs: null, minMs: null, maxMs: null, sent: 3, failed: 1 };
assert.equal(api.latencyMs(median), 42);
assert.equal(api.usable(median), true);
assert.equal(api.usable({ ...median, medianMs: null }), false);
console.log('PASS LATENCY median: medianMs is plotted when avg/min/max are null');

// Nearest point / timestamp lookup
const pts = [point(0), point(60), point(120)];
assert.equal(api.nearestPoint(pts, at + 25000), pts[0]);
assert.equal(api.nearestPoint(pts, at + 45000), pts[1]);
assert.equal(api.nearestPoint([], at), null);
console.log('PASS LATENCY nearest point: cursor time resolves to closest sample timestamp');

// Bucket vs raw wording
const rawSample = point(0, { medianMs: 25 });
assert.equal(api.describePointLatency(rawSample, false), '中位 25 ms');
const rawDecimal = point(0, { medianMs: 25.43 });
assert.equal(api.describePointLatency(rawDecimal, false), '中位 25.43 ms');
const bucketSample = point(0, { medianMs: 25, minMs: 10, maxMs: 30 });
assert.equal(api.describePointLatency(bucketSample, true), '平均中位 25 ms（区间 10–30）');
const bucketDecimal = point(0, { medianMs: 25.5, minMs: 10.2, maxMs: 30.8 });
assert.equal(api.describePointLatency(bucketDecimal, true), '平均中位 25.50 ms（区间 10.20–30.80）');
const nullSample = point(0, { medianMs: null, avgMs: null });
assert.equal(api.describePointLatency(nullSample, false), '—');
assert.equal(api.describePointLatency(nullSample, true), '—');
console.log('PASS LATENCY wording: bucket shows interval range and raw shows median');


// Chart model (bundled with esbuild so it can import latencySeries.ts)
const { build } = await import('esbuild');
const bundled = await build({
  entryPoints: [new URL('../src/modules/nodes/components/latencyChartModel.ts', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1')],
  bundle: true, write: false, format: 'esm', platform: 'node'
});
const model = await import(`data:text/javascript;base64,${Buffer.from(bundled.outputFiles[0].text).toString('base64')}`);
const target = { id: 't1', label: '上海电信' };
const series = [point(0, { medianMs: 20, sent: 3, failed: 0 }), point(60, { medianMs: 500, sent: 3, failed: 1 }), point(120, { medianMs: 22 }), point(180, { medianMs: 21, sent: 3, failed: 3 }), point(240, { medianMs: 23 })];
const entry = [{ target, colorIndex: 0, points: series }];

// Chart.js owns the x ticks; the model never emits a fixed tick list.
{
  const ds = model.buildLatencyDatasets(entry, 60, 'latency');
  assert.ok(ds.every(d => d.data.every(p => Number.isFinite(p.x))));
  assert.ok(ds[0].data.length >= 2, 'keeps plotted points');
}
const chartSource = readFileSync(new URL('../src/modules/nodes/components/MetricLineChart.vue', import.meta.url), 'utf8');
const latencySource = readFileSync(new URL('../src/modules/nodes/components/LatencyChart.vue', import.meta.url), 'utf8');
const seriesSource = readFileSync(new URL('../src/modules/nodes/components/latencySeries.ts', import.meta.url), 'utf8');
assert.match(chartSource, /autoSkip: true, maxTicksLimit: 6/);
assert.match(chartSource, /formatXTick/);
for (const forbidden of ['hourTicks', 'timeTicks', 'viewBox', '<svg']) {
  assert.ok(!latencySource.includes(forbidden) && !seriesSource.includes(forbidden), forbidden);
}
assert.match(readFileSync(new URL('../src/modules/nodes/components/detail/TrendChart.vue', import.meta.url), 'utf8'), /defineAsyncComponent\(\(\) => import\('\.\.\/MetricLineChart\.vue'\)\)/);
assert.ok(!/RANGES|selectRange/.test(latencySource), 'no duplicate range buttons');
console.log('PASS LATENCY chart: automatic x ticks, no fixed hour-tick config, Chart.js loaded lazily');

// Loss is a percent; gaps and unusable samples break the line.
const [latency] = model.buildLatencyDatasets(entry, 60, 'latency');
const [lossLine] = model.buildLatencyDatasets(entry, 60, 'loss');
assert.equal(latency.label, '上海电信');
assert.equal(lossLine.label, '上海电信');
const lossData = lossLine.data.map(p => p.y);
assert.equal(lossData[0], 0);
assert.equal(Number(lossData[1].toFixed(2)), 33.33);
assert.equal(lossData[3], 100);
assert.equal(lossLine.format(100), '100%');
const latData = latency.data.map(p => p.y);
assert.equal(latData[1], 500);
assert.equal(latData[3], null); // fully failed sample breaks the latency line
const gapped = model.chartLine([point(0), point(600)], 60, p => 1);
assert.deepEqual(gapped.map(p => p.y), [1, null, 1]);
console.log('PASS LATENCY loss: percent values, line breaks');

console.log('All latency chart self-tests passed');
