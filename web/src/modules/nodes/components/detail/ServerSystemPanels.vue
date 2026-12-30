<template>
  <!-- Current state: usage bars, then the plain readings on one wrapping line. -->
  <section class="panel-card p-4 sm:p-5">
    <div class="grid grid-cols-1 sm:grid-cols-2 2xl:grid-cols-4 gap-x-9 gap-y-4">
      <UsageMeter label="CPU" :percent="cpuPercent" :detail="cpuCores" :warn-at="65" :danger-at="85" />
      <UsageMeter label="内存" :percent="memoryPercent" :detail="memoryDisplay" />
      <UsageMeter label="内存交换" :percent="swapPercent" :detail="swapDisplay" />
      <UsageMeter label="硬盘" :percent="diskPercent" :detail="diskDisplay" />
    </div>
    <dl class="mt-4 border-t border-black/[0.05] pt-3.5 flex flex-wrap gap-x-8 gap-y-2 text-xs tabular-nums">
      <div v-for="fact in facts" :key="fact.label" class="flex items-baseline gap-2">
        <dt class="text-ios-secondary">{{ fact.label }}</dt>
        <dd class="font-semibold text-ios-label">{{ fact.value }}</dd>
      </div>
    </dl>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import type { NodeView } from '../../api';
import { storageDisplay, observed, uint64 } from '../hostObservationModel';
import UsageMeter from './UsageMeter.vue';

const props = defineProps<{
  node: NodeView;
  /** Active proxy sessions, "—" when not measured. */
  connections: string;
}>();

const host = computed(() => props.node.capabilities?.host);
const heartbeat = computed(() => props.node.heartbeat);

function reportedPercent(value: unknown): number | null {
  return typeof value === 'number' && Number.isFinite(value) ? Math.max(0, Math.min(100, value)) : null;
}

const cpuPercent = computed(() => reportedPercent(heartbeat.value?.cpu_percent));
const cpuCores = computed(() => host.value?.cpuCores ? `${host.value.cpuCores} 核` : '—');
const memoryPercent = computed(() => reportedPercent(heartbeat.value?.memory_percent));
const diskPercent = computed(() => reportedPercent(heartbeat.value?.disk_percent));
// The Agent reports swap in bytes only.
const swapPercent = computed(() => {
  const used = uint64(heartbeat.value?.swapUsedBytes), total = uint64(host.value?.swapTotalBytes);
  return used === null || !total ? null : reportedPercent(used / total * 100);
});
const memoryDisplay = computed(() => storageDisplay(heartbeat.value?.memoryUsedBytes, host.value?.memoryTotalBytes));
const swapDisplay = computed(() => storageDisplay(heartbeat.value?.swapUsedBytes, host.value?.swapTotalBytes));
const diskDisplay = computed(() => storageDisplay(heartbeat.value?.diskUsedBytes, host.value?.diskTotalBytes));

const facts = computed<{ label: string; value: string }[]>(() => {
  const h = heartbeat.value;
  return [
    { label: '负载 1 / 5 / 15', value: [h?.load1, h?.load5, h?.load15].map(observed).join(' / ') },
    { label: '进程数', value: observed(h?.processCount) },
    { label: 'TCP / UDP', value: [h?.tcpConnections, h?.udpSockets].map(observed).join(' / ') },
    { label: '活跃会话', value: props.connections }
  ];
});
</script>
