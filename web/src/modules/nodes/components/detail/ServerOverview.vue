<template>
  <div class="space-y-3.5 sm:space-y-4">
    <p v-if="statusNode && processingNotice(statusNode, props.statusNow ?? props.now)" class="text-xs text-ios-orange">{{ processingNotice(statusNode, props.statusNow ?? props.now) }}</p>
    <!-- 客户端连接地址：订阅与分享链接优先使用它；为空时订阅不会包含本服务器的入站 -->
    <div v-if="!connectAddress(node)" class="bg-ios-orange/10 border border-ios-orange/30 rounded-xl p-2.5 flex flex-wrap items-center justify-between gap-2">
      <span class="text-xs text-ios-orange">未设置连接地址，订阅不会包含该服务器的入站。</span>
      <button v-if="isOwner" type="button" class="text-xs text-ios-blue hover:underline font-medium" @click="$emit('tab', 'settings')">前往节点设置</button>
    </div>

    <section class="panel-card p-4 sm:p-5">
      <div class="grid grid-cols-1 md:grid-cols-2 2xl:grid-cols-4 gap-x-9 gap-y-5">
        <div v-for="group in groups" :key="group.title" class="min-w-0">
          <div class="flex items-center gap-2 mb-1">
            <h2 class="text-sm font-semibold text-ios-secondary">{{ group.title }}</h2>
            <RelayCleanupBadge v-if="group.title === '服务器'" :node="node" />
          </div>
          <dl class="divide-y divide-black/[0.05] text-xs tabular-nums">
            <div v-for="fact in group.facts" :key="fact.label" class="flex items-baseline justify-between gap-3 py-2">
              <dt class="text-ios-secondary shrink-0">{{ fact.label }}</dt>
              <dd class="min-w-0 text-sm font-medium text-ios-label text-right break-words" :title="fact.title">
                {{ fact.value || '—' }}
                <button v-if="fact.copy" type="button" class="ml-1.5 text-xs font-normal text-ios-blue hover:underline" title="复制公网 IP" @click="copyIp">复制</button>
              </dd>
            </div>
          </dl>
        </div>
        <ServerTrafficFacts :metrics="metrics" :node-traffic="nodeTraffic" :machine-traffic="machineTraffic" :statistics-notice="statisticsNotice" />
        <ServerFinancialCards :meta="meta" />
      </div>
      <dl v-if="cleanRemark(meta.remark)" class="mt-3 border-t border-black/[0.05] pt-3 text-xs">
        <dt class="text-ios-secondary">备注说明</dt>
        <dd class="text-sm font-medium text-ios-label break-words">{{ cleanRemark(meta.remark) }}</dd>
      </dl>
    </section>

    <ServerSystemPanels
      :node="node"
      :connections="connections"
    />

    <ServerTrends :node="node" :live-node="statusNode" />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import type { MachineTrafficSummary, NodeView } from '../../api';
import type { NodeTraffic } from '../../../../app/statisticsCache';
import { type NodeMeta, resolveCountryInfo, countrySourceLabel, cleanRemark, formatPortRange } from '../../nodeMeta';
import { hostMetrics, uptime } from '../../metrics';
import { formatTime } from '../../../../app/auth';
import { processingNotice } from '../serverListModel';
import RelayCleanupBadge from '../RelayCleanupBadge.vue';
import ServerFinancialCards from './ServerFinancialCards.vue';
import ServerSystemPanels from './ServerSystemPanels.vue';
import ServerTrafficFacts from './ServerTrafficFacts.vue';
import ServerTrends from './ServerTrends.vue';
import { isOwner } from '../../../../app/auth';
import { showToast } from '../../../../app/api';
import { connectAddress } from '../../nodeAddress';

const props = defineProps<{
  node: NodeView;
  displayNode?: NodeView | null;
  statusNow?: number;
  meta: NodeMeta;
  now: number;
  nodeTraffic?: NodeTraffic;
  machineTraffic?: MachineTrafficSummary | null;
  statisticsNotice: string;
  latestRevision?: number;
}>();

const countryInfo = computed(() => resolveCountryInfo({
  region: props.meta?.region, countryCode: props.node.countryCode, name: props.node.name, hostname: props.node.hostname,
}));

// The Owner's own wording wins over the derived country name.
const regionDisplay = computed(() => {
  const adminRegion = props.meta?.region?.trim();
  const info = countryInfo.value;
  if (adminRegion) return info.source === 'admin_region' ? `${info.flag} ${adminRegion}` : adminRegion;
  return info.source === 'fallback' ? '—' : `${info.flag} ${info.name}`;
});

const regionTitle = computed(() => {
  const info = countryInfo.value;
  const unmatchedAdminText = !!props.meta?.region?.trim() && info.source !== 'admin_region';
  if (unmatchedAdminText || info.source === 'fallback') return regionDisplay.value;
  return `${regionDisplay.value}（${countrySourceLabel(info.source)}）`;
});

const metrics = computed(() => hostMetrics(props.node, props.now));

const uptimeDisplay = computed(() => {
  return uptime(metrics.value.host_uptime_seconds);
});

const connections = computed(() => {
  const h = Object.keys(metrics.value).length ? props.node.heartbeat : undefined;
  const at = (h?.active_connections_observed_at?.seconds ?? 0) * 1000;
  return h?.active_connections_measured && h.active_connections_scope === 'proxy_user_sessions_v1' && props.node.enabled && h.core_healthy === true && props.now - at >= -5000 && props.now - at < 45000 ? String(h.active_connections ?? 0) : '—';
});

const statusNode = computed(() => props.displayNode === undefined ? props.node : props.displayNode);
// Where the stored public address came from, so "no address yet" and "the Owner
// pinned this one" do not read the same (§11.1).
const publicIpSourceText = computed(() => {
  if (props.node.publicIpSource === 'manual') return '手动设置';
  if (props.node.publicIpSource === 'auto') return '自动探测';
  return '未探测到';
});

interface Fact { label: string; value?: string; title?: string; copy?: boolean }
// Unknown values stay visible as "—"; the optional connect address and line
// bandwidth are left out when unset.
const groups = computed<{ title: string; facts: Fact[] }[]>(() => {
  const { node, meta } = props, host = node.capabilities?.host;
  const os = host?.osPrettyName || node.os;
  return [
    { title: '服务器', facts: [
      { label: '公网 IP', value: node.publicIp, title: publicIpSourceText.value, copy: !!node.publicIp },
      ...(node.connectHost ? [{ label: '客户端连接地址', value: node.connectHost }] : []),
      { label: '地区', value: regionDisplay.value, title: regionTitle.value },
      { label: '主机名', value: node.hostname },
      { label: '端口范围', value: formatPortRange(meta) },
      ...(meta.bandwidthMbps ? [{ label: '线路带宽', value: `${meta.bandwidthMbps} Mbps` }] : []),
      { label: '创建时间', value: node.createdAt ? formatTime(node.createdAt) : '' }
    ] },
    { title: '系统与硬件', facts: [
      { label: '操作系统', value: os?.replace(' GNU/Linux', ''), title: os },
      { label: '内核', value: host?.kernelVersion },
      { label: 'CPU 型号', value: host?.cpuModel },
      { label: '架构', value: host?.architecture },
      { label: '运行时间', value: uptimeDisplay.value }
    ] }
  ];
});

defineEmits<{ changed: []; tab: [value: string] }>();

async function copyIp() {
  if (!props.node.publicIp) return;
  try {
    await navigator.clipboard.writeText(props.node.publicIp);
    showToast('已复制公网 IP');
  } catch {
    showToast('复制失败', 'error');
  }
}
</script>
