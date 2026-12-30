<template>
  <span
    :class="[
      'inline-flex items-center gap-1.5 min-h-[24px] text-xs leading-normal tracking-normal select-none shrink-0 whitespace-nowrap transition-colors',
      classes[tone]
    ]"
  >
    <span :class="['w-1.5 h-1.5 rounded-full shrink-0', dots[tone]]"></span>
    <span class="inline-block">{{ label || displayLabel }}</span>
  </span>
</template>
<script setup lang="ts">
import { computed } from 'vue';
const props = withDefaults(defineProps<{ status: string; label?: string; kind?: 'generic' | 'node' }>(), { label: '', kind: 'generic' });
const nodeLabels: Record<string, string> = { pending: '待登记', online: '在线', degraded: '降级', reconnecting: '连接中断，等待恢复', maintenance: '维护中', offline: '离线', applying: '应用配置中', rollback: '回滚中', disabled: '已禁用', deleted: '已删除', error: '异常', core_error: '核心异常' };
const genericLabels: Record<string, string> = { online: '在线', offline: '离线', active: '正常启用', disabled: '已禁用', maintenance: '维护中', expired: '已到期', quota_exceeded: '额度已用尽', healthy: '网络健康', warning: '异常波动', unhealthy: '节点故障', draft: '草稿', pending: '待发布', deploying: '发布中', success: '发布成功', partial: '部分成功', failed: '发布失败', rollback: '已回滚', up_to_date: '最新版本', 'up-to-date': '最新版本', running: '运行中', stopped: '已停止' };
const displayLabel = computed(() => (props.kind === 'node' ? nodeLabels : genericLabels)[props.status.toLowerCase()] || props.status);
type Tone = 'green' | 'yellow' | 'red' | 'gray' | 'blue';
const tone = computed<Tone>(() => {
  const status = props.status.toLowerCase();
  if (['green', 'yellow', 'red', 'gray', 'blue'].includes(status)) return status as Tone;
  if (props.kind === 'node') return ({ online: 'green', degraded: 'yellow', reconnecting: 'yellow', maintenance: 'yellow', error: 'red', core_error: 'red', applying: 'blue', rollback: 'yellow' } as Record<string, Tone>)[status] || 'gray';
  if (['online', 'active', 'healthy', 'success', 'up_to_date', 'up-to-date', 'running'].includes(status)) return 'green';
  if (['warning', 'maintenance', 'partial', 'pending', 'rollback'].includes(status)) return 'yellow';
  if (['deploying', 'applying', 'updating', 'reloading'].includes(status)) return 'blue';
  if (['expired', 'quota_exceeded', 'unhealthy', 'failed', 'error'].includes(status)) return 'red';
  return 'gray';
});
// Only states that need someone to act get a filled pill. Normal, idle and
// in-progress states stay plain text with a dot.
const pill = 'px-2.5 rounded-full border font-medium';
const classes: Record<Tone, string> = {
  green: 'text-ios-secondary',
  yellow: `${pill} bg-amber-50 text-amber-700 border-amber-200`,
  red: `${pill} bg-red-50 text-red-600 border-red-200`,
  gray: 'text-ios-secondary',
  blue: 'text-ios-secondary'
};
const dots: Record<Tone, string> = {
  green: 'bg-emerald-500',
  yellow: 'bg-amber-500',
  red: 'bg-rose-500',
  gray: 'bg-[#8E8E93]',
  blue: 'bg-blue-500'
};
</script>
