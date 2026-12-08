<template>
  <div class="space-y-6">
    <!-- 6 Trend Metric Cards: CPU, 内存, 磁盘, 网络, 连接, 进程, then the guard card in the same grid -->
    <ServerMetricsGrid :node="node" :now="now" v-model:hours="monitoringHours">
      <!-- Reality SNI guard: only on servers with the Nginx guard installed -->
      <section v-if="guardInstalled" class="panel-card p-4 space-y-3">
        <div>
          <h3 class="text-ios-label text-base font-semibold leading-normal">Reality 握手目标延迟</h3>
          <p class="text-xs text-ios-tertiary mt-0.5">经防偷守卫，每 60 秒测一次</p>
        </div>
        <div v-if="guardTargets.length" class="space-y-1.5">
          <p v-for="item in guardTargets" :key="item.text" class="text-sm font-mono break-all" :class="item.failing ? 'text-ios-red' : 'text-ios-label'">{{ item.text }}</p>
        </div>
        <p v-else class="text-xs text-ios-secondary">暂无数据：守卫只在有开启防偷流量的 Reality 入站时运行，发布后约 1 分钟出现第一次结果。</p>
      </section>
    </ServerMetricsGrid>

    <!-- Latency & Network Quality Chart -->
    <LatencyChart :node-id="node.id" :hours="monitoringHours" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue';
import type { NodeView } from '../../api';
import ServerMetricsGrid from '../ServerMetricsGrid.vue';
import LatencyChart from '../LatencyChart.vue';
import { guardTargetLines, nodeCores } from '../../coreSummary';

// liveNode is the node with the runtime snapshot applied; only it carries the
// guard's latest probes.
const props = defineProps<{ node: NodeView; liveNode: NodeView | null; now: number }>();
const monitoringHours = ref(1);
const guardInstalled = computed(() => nodeCores(props.node).some(core => core.name === 'nginx'));
const guardTargets = computed(() => guardTargetLines(props.liveNode));
</script>
