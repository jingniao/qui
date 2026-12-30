<template>
  <section class="panel-card p-4 space-y-3">
    <div>
      <h3 class="text-ios-label text-base font-semibold leading-normal">Reality 握手目标延迟</h3>
      <p class="text-xs text-ios-tertiary mt-0.5">经防偷守卫，每 60 秒测一次</p>
    </div>
    <div v-if="targets.length" class="space-y-1.5">
      <p v-for="item in targets" :key="item.text" class="text-sm font-mono break-all" :class="item.failing ? 'text-ios-red' : 'text-ios-label'">{{ item.text }}</p>
    </div>
    <p v-else class="text-xs text-ios-secondary">暂无数据：守卫只在有开启防偷流量的 Reality 入站时运行，发布后约 1 分钟出现第一次结果。</p>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import type { NodeView } from '../../api';
import { guardTargetLines } from '../../coreSummary';

// Only the node with the runtime snapshot applied carries the guard's latest probes.
const props = defineProps<{ liveNode: NodeView | null }>();
const targets = computed(() => guardTargetLines(props.liveNode));
</script>
