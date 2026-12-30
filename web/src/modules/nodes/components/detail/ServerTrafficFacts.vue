<template>
  <!-- The "流量" group of the basic information card: billed machine usage, proxy usage and the live rate. -->
  <div class="min-w-0">
    <div class="flex items-baseline justify-between gap-3 mb-1">
      <h2 class="text-sm font-semibold text-ios-secondary shrink-0">流量</h2>
      <span v-if="note" class="text-xs text-right" :class="stale ? 'text-ios-orange' : 'text-ios-tertiary'">{{ note }}</span>
    </div>
    <dl class="divide-y divide-black/[0.05] text-xs tabular-nums">
      <div v-for="fact in facts" :key="fact.label" class="relative flex items-baseline justify-between gap-3 py-2" :title="fact.title">
        <dt class="text-ios-secondary shrink-0">{{ fact.label }}</dt>
        <dd class="min-w-0 text-sm font-medium text-ios-label text-right break-words">{{ fact.value }}</dd>
        <!-- The usage bar lies on the row's own divider, so every column keeps the same row height. -->
        <div v-if="fact.percent !== undefined" class="absolute inset-x-0 -bottom-0.5 h-1 rounded-full bg-[#F2F2F2] overflow-hidden">
          <div class="h-full rounded-full transition-all duration-500" :class="fact.percent >= 90 ? 'bg-ios-red' : fact.percent >= 75 ? 'bg-ios-orange' : 'bg-ios-blue'" :style="{ width: `${fact.percent}%` }"></div>
        </div>
      </div>
    </dl>
    <p v-if="statisticsNotice" role="status" class="text-xs text-ios-secondary break-words">{{ statisticsNotice }}</p>
    <p v-if="nodeTraffic?.historyError" role="status" class="text-xs text-ios-orange break-words">本月代理流量无法精确计算（{{ nodeTraffic.historyError }}）</p>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import { formatBytes } from '../../../../app/bytes';
import type { NodeTraffic } from '../../../../app/statisticsCache';
import type { MachineTrafficSummary } from '../../api';
import { nicRate, type HostMetrics } from '../../metrics';
import { machineBytes, resetLabel, usagePercent, usageTooltip } from '../../machineTrafficModel';

const props = defineProps<{ metrics: HostMetrics; nodeTraffic?: NodeTraffic; machineTraffic?: MachineTrafficSummary | null; statisticsNotice: string }>();

const month = computed(() => props.nodeTraffic?.measured && !props.nodeTraffic.historyError ? props.nodeTraffic : undefined);
const stale = computed(() => props.machineTraffic?.status === 'stale');
// Machine traffic follows the billing day, proxy traffic the calendar month, so the reset names which one it is.
const note = computed(() => {
  const machine = props.machineTraffic, reset = machine ? resetLabel(machine.nextResetAt, machine.timezone || undefined) : '';
  return [reset && `整机 ${reset}`, stale.value && '截至上次采样'].filter(Boolean).join(' · ');
});
/** "a / b", or a single "—" when neither is known. */
function pair(up: string, down: string) { return up === '—' && down === '—' ? '—' : `${up} / ${down}`; }
interface Fact { label: string; value: string; title?: string; percent?: number }
const facts = computed<Fact[]>(() => {
  const summary = props.machineTraffic, current = month.value, allowance = summary?.settings.allowanceBytes;
  const machine = usageTooltip(summary), proxy = '自本月 1 日起，按保留的记录统计', percent = usagePercent(summary);
  const bytes = (value: string | null | undefined) => formatBytes(machineBytes(value) ?? undefined);
  return [
    { label: '本月整机', value: `${bytes(summary?.usedBytes)}${allowance ? ` / ${formatBytes(allowance)}` : ''}${percent === null ? '' : ` · ${percent}%`}`, title: machine, percent: percent ?? undefined },
    { label: '整机上行 / 下行', value: pair(bytes(summary?.txBytes), bytes(summary?.rxBytes)), title: machine },
    { label: '本月代理', value: formatBytes(current ? current.monthUpload + current.monthDownload : undefined), title: proxy },
    { label: '代理上行 / 下行', value: pair(formatBytes(current?.monthUpload), formatBytes(current?.monthDownload)), title: proxy },
    { label: '实时上行 / 下行', value: pair(nicRate(props.metrics, 'transmit'), nicRate(props.metrics, 'receive')) }
  ];
});
</script>
