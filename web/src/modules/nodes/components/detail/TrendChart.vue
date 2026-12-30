<template>
  <!-- The plot keeps its height while loading and when empty, so nothing moves. -->
  <div class="min-w-0">
    <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 mb-2 min-h-5">
      <h3 class="text-sm font-semibold text-ios-label">{{ title }}</h3>
      <p v-if="hasData" class="flex flex-wrap gap-x-4 gap-y-1 text-xs text-ios-secondary tabular-nums">
        <span v-for="line in legend" :key="line.label" class="inline-flex items-center gap-1.5">
          <svg v-if="legend.length > 1" class="w-3 h-1 shrink-0" viewBox="0 0 12 4" aria-hidden="true"><line x1="0" x2="12" y1="2" y2="2" :stroke="line.color" stroke-width="3" :stroke-dasharray="line.dash?.join(' ')" /></svg>
          <span v-if="legend.length > 1">{{ line.label }}</span>
          <span class="font-semibold text-ios-label">{{ line.value }}</span>
        </span>
      </p>
    </div>
    <div :class="heightClass">
      <MetricLineChart v-if="hasData" :label="title + '历史采样'" :datasets="datasets" :unit="unit" :max="max" :x-min="xMin" :x-max="xMax" :height-class="heightClass" />
      <p v-else class="h-full rounded-xl bg-black/[0.02] flex items-center justify-center px-4 text-center text-xs text-ios-tertiary">{{ emptyText }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue';
import type { ChartDataset } from '../MetricLineChart.vue';
import type { AxisUnit } from '../serverMetricsModel';

// Chart.js stays out of the entry bundle: it loads with the first chart.
const MetricLineChart = defineAsyncComponent(() => import('../MetricLineChart.vue'));

const props = withDefaults(defineProps<{
  title: string;
  datasets: ChartDataset[];
  unit: AxisUnit;
  max?: number;
  xMin: number;
  xMax: number;
  intervalSeconds: number;
  /** Shown in the plot area while there is nothing to draw. */
  emptyText: string;
  heightClass?: string;
}>(), { heightClass: 'h-48' });

const hasData = computed(() => props.datasets.some(d => d.data.some(p => p.y !== null)));
// The value beside a name is its newest sample; "—" once that sample is missing or old.
const legend = computed(() => props.datasets.map(d => {
  const last = d.data[d.data.length - 1];
  const fresh = last && last.y !== null && props.xMax - last.x <= Math.max(props.intervalSeconds * 3, 180) * 1000;
  return { label: d.label, color: d.color, dash: d.dash, value: fresh ? d.format(last.y as number) : '—' };
}));
</script>
