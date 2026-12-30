<template>
  <div class="space-y-1.5 text-xs tabular-nums">
    <div class="flex items-baseline justify-between gap-3">
      <span class="text-ios-secondary shrink-0">{{ label }}</span>
      <span class="min-w-0 text-sm font-medium text-ios-label text-right break-words">{{ value }}</span>
    </div>
    <div class="h-1.5 w-full bg-black/[0.05] rounded-full overflow-hidden">
      <div v-if="percent !== null" class="h-full rounded-full transition-all duration-500" :class="color" :style="{ width: `${percent}%` }"></div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue';

// percent is null when the server has not reported it; a measured zero is 0.
const props = withDefaults(defineProps<{ label: string; percent: number | null; detail: string; warnAt?: number; dangerAt?: number }>(), { warnAt: 75, dangerAt: 90 });

/** "508 MiB / 963 MiB · 52.8%", leaving out whatever is not reported. */
const value = computed(() => [props.detail, props.percent === null ? '—' : `${props.percent.toFixed(1)}%`].filter(part => part !== '—').join(' · ') || '—');
const color = computed(() => {
  if (props.percent === null || props.percent < props.warnAt) return 'bg-ios-blue';
  return props.percent >= props.dangerAt ? 'bg-ios-red' : 'bg-ios-orange';
});
</script>
