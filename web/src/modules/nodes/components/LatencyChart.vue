<template>
  <!-- Two charts that sit in the grid of the machine metrics. -->
  <TrendChart title="网络延迟" unit="ms" v-bind="trend" :datasets="latencyLines" />
  <TrendChart title="网络丢包" unit="percent" v-bind="trend" :datasets="lossLines" />
  <p v-if="error && hasPoints" role="alert" class="lg:col-span-2 text-sm text-ios-red">延迟读取失败：{{ error }} <button type="button" class="ios-btn-secondary" @click="load">重试</button></p>
  <LatencyTargetDrawer v-if="isOwner" v-model="showDrawer" :node-id="props.nodeId" @saved="load" />
</template>

<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { computed, onUnmounted, ref, watch } from 'vue';
import { nodeAPI, type LatencyResponse } from '../api';
import { APIError } from '../../../app/apiClient';
import { isOwner } from '../../../app/auth';
import { buildLatencyDatasets } from './latencyChartModel';
import LatencyTargetDrawer from './LatencyTargetDrawer.vue';
import TrendChart from './detail/TrendChart.vue';

// The time range is owned by the 监控 segmented control above.
const props = defineProps<{ nodeId: string; hours: number }>();

const showDrawer = ref(false);

const data = ref<LatencyResponse>({ intervalSeconds: 60, sampleSeconds: 60, targets: [], series: [] });
const error = ref('');
const unsupported = ref(false);
const loading = ref(false);

const end = ref(Date.now());
const start = computed(() => end.value - props.hours * 3600000);

const lines = computed(() => data.value.targets.slice(0, 5)
  .map((target, colorIndex) => ({ target, colorIndex, points: data.value.series.find(item => item.targetId === target.id)?.points ?? [] }))
  // A target without samples in the range adds only an empty legend entry.
  .filter(item => item.points.length > 0));
const latencyLines = computed(() => buildLatencyDatasets(lines.value, data.value.intervalSeconds, 'latency'));
const lossLines = computed(() => buildLatencyDatasets(lines.value, data.value.intervalSeconds, 'loss'));
const hasPoints = computed(() => lines.value.length > 0);
const trend = computed(() => ({
  xMin: start.value, xMax: end.value, intervalSeconds: data.value.intervalSeconds,
  emptyText: unsupported.value ? '面板版本不支持定时检测' : error.value ? `读取失败：${error.value}` : loading.value ? '正在读取…' : '尚无定时检测数据'
}));
defineExpose({ openTargets: () => { showDrawer.value = true; } });

let generation = 0;
async function load() {
  const current = ++generation;
  loading.value = true;
  error.value = '';
  const until = Date.now();
  try {
    const res = await nodeAPI.latency(props.nodeId, props.hours);
    if (current !== generation) return;
    data.value = res;
    end.value = until;
    unsupported.value = false;
  } catch (err) {
    if (current !== generation) return;
    if (err instanceof APIError && (err.status === 404 || err.code === 'not_found')) {
      unsupported.value = true;
    } else {
      error.value = (err as Error).message || '读取延迟数据失败';
    }
  } finally {
    if (current === generation) loading.value = false;
  }
}

watch(() => [props.nodeId, props.hours], () => { void instantLoad(load); }, { immediate: true });

function visibilityChanged() { if (document.visibilityState === 'visible' && !loading.value) void load(); }
document.addEventListener('visibilitychange', visibilityChanged);
const timer = setInterval(visibilityChanged, 60000);
onUnmounted(() => { generation++; clearInterval(timer); document.removeEventListener('visibilitychange', visibilityChanged); });
</script>
