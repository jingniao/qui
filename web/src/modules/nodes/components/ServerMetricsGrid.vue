<template>
  <div class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-ios-label text-base font-semibold leading-normal">监控</h2>
      <div class="flex items-center gap-4">
        <slot name="actions" />
        <div class="ios-segmented-container flex">
          <button v-for="range in ranges" :key="range" type="button" class="ios-segmented-item" :class="{ active: displayedHours === range }" @click="emit('update:hours', range)">{{ range === 168 ? '7D' : range + 'H' }}</button>
        </div>
      </div>
    </div>
    <p v-if="error" role="alert" class="text-sm text-ios-red">{{ error }} <button class="ios-btn-secondary" @click="load(true)">重试</button></p>
    <section class="panel-card p-4 sm:p-5 grid grid-cols-1 lg:grid-cols-2 gap-x-8 gap-y-6">
      <TrendChart v-for="chart in trends" :key="chart.id" v-bind="chart" />
      <!-- Latency and loss, in the same card. -->
      <slot />
    </section>
    <details class="panel-card" @toggle="moreOpen = ($event.target as HTMLDetailsElement).open">
      <summary class="px-4 sm:px-5 py-3.5 text-sm font-semibold text-ios-label cursor-pointer select-none">更多指标</summary>
      <div v-if="moreOpen" class="px-4 sm:px-5 pb-5 pt-1 grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-x-8 gap-y-6">
        <TrendChart v-for="chart in moreTrends" :key="chart.id" v-bind="chart" height-class="h-36" />
      </div>
    </details>
  </div>
</template>
<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { invalidatesRead } from '../../../app/apiClient';
import { computed, ref, watch, onMounted, onUnmounted } from 'vue';
import { nodeAPI, type NodeView } from '../api';
import { beginMetricsLoad, failMetricsLoad } from './metricsRefreshPolicy';
import { metricPoint, formatMetricValue, seriesData, trendCards, moreTrendCards, TREND_LINES, type TrendCard, type SystemMetricPoint } from './serverMetricsModel';
import TrendChart from './detail/TrendChart.vue';
const props = defineProps<{ node: NodeView; hours: number }>();
const emit = defineEmits<{ 'update:hours': [hours: number] }>();
const ranges = [1, 6, 12, 24, 168];
const points = ref<SystemMetricPoint[]>([]), intervalSeconds = ref(60), loading = ref(false), error = ref('');
const end = ref(Date.now());
const measuredNode = ref(''), displayedHours = ref(props.hours);
const start = computed(() => end.value - displayedHours.value * 3600000);
let generation = 0, disposed = false;
// Keep the displayed window and its points together until the new read succeeds.
let inFlight = false;
async function load(foreground = false) {
  if (!foreground && (inFlight || document.visibilityState !== 'visible')) return;
  inFlight = true;
  const ticket = ++generation, id = props.node.id, hours = props.hours;
  if (measuredNode.value !== id) {
    points.value = []; measuredNode.value = ''; displayedHours.value = hours;
  }
  const begun = beginMetricsLoad({ points: points.value, loading: loading.value, error: error.value }, !measuredNode.value);
  loading.value = begun.loading; error.value = begun.error;
  const until = Date.now();
  try {
    const response = await nodeAPI.metrics(id, hours);
    if (disposed || ticket !== generation) return;
    measuredNode.value = id; displayedHours.value = hours;
    end.value = until; intervalSeconds.value = response.intervalSeconds;
    points.value = response.points.map(metricPoint).filter(p => Number.isFinite(p.time)).sort((a,b) => a.time-b.time);
  } catch (e) {
    if (disposed || ticket !== generation) return;
    if (invalidatesRead(e)) { points.value = []; measuredNode.value = ''; }
    const failed = failMetricsLoad({ points: points.value, loading: loading.value, error: error.value }, '历史指标读取失败：' + (e as Error).message);
    error.value = failed.error;
  } finally { if (!disposed && ticket === generation) { loading.value = false; inFlight = false; } }
}
// History is sampled once a minute, so heartbeat events must not trigger reads; only the timer does.
watch([() => props.node.id, () => props.hours], () => { void instantLoad(() => load(true)); }, { immediate: true });
function visibilityChanged() { if (document.visibilityState === 'visible') void load(false); }
let timer: ReturnType<typeof setInterval>;
onMounted(() => { document.addEventListener('visibilitychange', visibilityChanged); timer = setInterval(() => { void load(false); }, 60000); });
onUnmounted(() => { disposed = true; generation++; clearInterval(timer); document.removeEventListener('visibilitychange', visibilityChanged); });
const moreOpen = ref(false);
function trend(card: TrendCard) {
  const datasets = card.series.map((sr, index) => ({ label: sr.label, color: TREND_LINES[index].color, fill: card.series.length === 1,
    data: seriesData(points.value, sr.key, intervalSeconds.value), format: (v: number) => formatMetricValue(sr.key, v) }));
  return { id: card.id, title: card.title, unit: card.unit, max: card.max, datasets, xMin: start.value, xMax: end.value, intervalSeconds: intervalSeconds.value,
    emptyText: measuredNode.value ? '该时间范围内没有数据' : error.value ? '读取失败' : '正在读取…' };
}
const trends = computed(() => trendCards.map(trend));
const moreTrends = computed(() => moreOpen.value ? moreTrendCards.map(trend) : []);
</script>
