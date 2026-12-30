<template>
  <div class="min-w-0" :title="tooltip">
    <div class="flex items-center justify-between text-xs mb-1">
      <span class="text-neutral-400 font-medium">流量</span>
      <span class="font-bold text-neutral-800 font-mono tabular-nums">{{ percent === null ? '—' : `${percent}%` }}</span>
    </div>
    <div class="h-1 w-full bg-black/[0.05] rounded-full overflow-hidden" :title="unlimited ? '未设置流量额度' : tooltip">
      <div
        v-if="percent !== null || (unlimited && usedBytes !== null)"
        class="h-full rounded-full transition-all duration-300"
        :class="percent !== null && percent >= 90 ? 'bg-ios-red' : percent !== null && percent >= 75 ? 'bg-ios-orange' : 'bg-ios-green'"
        :style="{ width: `${unlimited ? 100 : percent}%` }"
      ></div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import type { MachineTrafficSummary } from '../api';
import { machineBytes, usagePercent, usageTooltip } from '../machineTrafficModel';

// Machine (whole-server) traffic of the current billing period. The value is
// unknown ("—") without measurements; a measured zero shows "0 B".
const props = defineProps<{ summary?: MachineTrafficSummary | null }>();

const usedBytes = computed(() => machineBytes(props.summary?.usedBytes));
const allowanceBytes = computed(() => props.summary?.settings.allowanceBytes ?? null);
const unlimited = computed(() => !!props.summary && allowanceBytes.value === null);
const percent = computed(() => usagePercent(props.summary));
const tooltip = computed(() => usageTooltip(props.summary));
</script>
