<template>
  <div class="space-y-3.5 sm:space-y-4">
    <ServerMetricsGrid :node="node" v-model:hours="hours">
      <template #actions>
        <button v-if="isOwner" type="button" class="text-xs text-ios-blue hover:underline" @click="latency?.openTargets()">检测目标</button>
      </template>
      <LatencyChart ref="latency" :node-id="node.id" :hours="hours" />
    </ServerMetricsGrid>
    <!-- Reality SNI guard: only on servers with the Nginx guard installed -->
    <RealityGuardCard v-if="guardInstalled" :live-node="liveNode" class="sm:p-5" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue';
import type { NodeView } from '../../api';
import { isOwner } from '../../../../app/auth';
import { nodeCores } from '../../coreSummary';
import ServerMetricsGrid from '../ServerMetricsGrid.vue';
import LatencyChart from '../LatencyChart.vue';
import RealityGuardCard from './RealityGuardCard.vue';

const props = defineProps<{ node: NodeView; liveNode: NodeView | null }>();
const hours = ref(6);
const latency = ref<InstanceType<typeof LatencyChart>>();
const guardInstalled = computed(() => nodeCores(props.node).some(core => core.name === 'nginx'));
</script>
