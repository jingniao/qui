<template>
  <div class="space-y-3.5 sm:space-y-4">
    <!-- Top 4 Financial KPI Cards (Full Width 4 Columns) -->
    <ServerFinancialCards :node="node" :meta="meta" />

    <p v-if="statusNode && processingNotice(statusNode, props.statusNow ?? props.now)" class="text-xs text-ios-orange">{{ processingNotice(statusNode, props.statusNow ?? props.now) }}</p>
    <!-- 基础信息与系统信息合并卡片 (Full Width 4 Columns) -->
    <section class="panel-card p-3.5 sm:p-4 bg-white space-y-3">
      <!-- Header: Title, Status Badge, Heartbeat & Subscriptions -->
      <div class="flex items-center justify-between border-b border-black/[0.05] pb-2.5 flex-wrap gap-2">
        <div class="flex items-center gap-2">
          <h2 class="text-ios-label text-base font-semibold leading-normal">基础信息</h2>
          <StatusBadge :status="status.tone" :label="status.label" /><RelayCleanupBadge :node="node" />
          <span class="text-xs text-ios-secondary font-mono">
            {{ connections === '—' ? '活跃会话 —' : `${connections} 个活跃会话` }}
          </span>
        </div>

        <div class="flex items-center gap-3 text-xs text-ios-secondary">
          <span class="flex items-center gap-1.5" :title="'心跳报告: ' + (statusNode?.lastHeartbeat ? formatTime(statusNode.lastHeartbeat) : '从晚上报')">
            <span class="w-1.5 h-1.5 rounded-full" :class="status.tone === 'active' ? 'bg-emerald-500 animate-pulse' : 'bg-neutral-300'"></span>
            <span>{{ heartbeatRelative }}</span>
          </span>
          <span class="text-black/[0.15]">|</span>
          <span :class="node.enabled && node.allowSubscription && !node.maintenance ? 'text-ios-blue font-medium' : 'text-neutral-400'">
            {{ !node.enabled ? '已停用' : (node.maintenance ? '维护中' : (node.allowSubscription ? '允许订阅' : '订阅隐藏')) }}
          </span>
          <span class="text-black/[0.15]">|</span>
          <button
            class="text-xs text-ios-blue hover:underline inline-flex items-center gap-0.5 font-medium transition-colors"
            :title="'复制完整服务器 ID: ' + node.id"
            @click="copyId"
          >
            复制 ID
          </button>
        </div>
      </div>

      <!-- Content Grid: 4 Columns Balanced Presentation -->
      <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-2.5">
        <!-- 主机名 -->
        <div class="bg-black/[0.02] border border-black/[0.04] rounded-xl p-2.5 space-y-0.5">
          <div class="text-xs text-ios-secondary font-medium">主机名</div>
          <p class="text-xs sm:text-sm font-semibold text-ios-label font-mono truncate" :title="node.hostname">
            {{ node.hostname || '—' }}
          </p>
        </div>

        <!-- 公网 IP -->
        <div class="bg-black/[0.02] border border-black/[0.04] rounded-xl p-2.5 space-y-0.5">
          <div class="flex items-center justify-between">
            <span class="text-xs text-ios-secondary font-medium">公网 IP</span>
            <button
              v-if="node.publicIp"
              class="text-xs text-ios-blue hover:underline inline-flex items-center gap-0.5 font-medium transition-colors"
              title="复制公网 IP"
              @click="copyIp"
            >
              复制
            </button>
          </div>
          <p class="text-xs sm:text-sm font-semibold text-ios-label font-mono truncate" :title="node.publicIp">
            {{ node.publicIp || '—' }}
          </p>
          <p class="text-xs text-ios-tertiary">{{ publicIpSourceText }}</p>
        </div>

        <!-- 地区 -->
        <div class="bg-black/[0.02] border border-black/[0.04] rounded-xl p-2.5 space-y-0.5">
          <div class="text-xs text-ios-secondary font-medium">地区</div>
          <p class="text-xs sm:text-sm font-semibold text-ios-label truncate" :title="regionTitle">
            {{ regionDisplay }}
          </p>
        </div>

        <!-- 操作系统 -->
        <div class="bg-black/[0.02] border border-black/[0.04] rounded-xl p-2.5 space-y-0.5">
          <div class="text-xs text-ios-secondary font-medium">操作系统</div>
          <p class="text-xs sm:text-sm font-semibold text-ios-label truncate" :title="node.capabilities?.host?.osPrettyName || node.os">
            {{ node.capabilities?.host?.osPrettyName || node.os || '—' }}
          </p>
        </div>

        <!-- 运行时间 (来自系统信息) -->
        <div class="bg-black/[0.02] border border-black/[0.04] rounded-xl p-2.5 space-y-0.5">
          <div class="text-xs text-ios-secondary font-medium">运行时间</div>
          <p class="text-xs sm:text-sm font-semibold text-ios-label font-mono tabular-nums truncate">
            {{ uptimeDisplay }}
          </p>
        </div>

        <!-- 启动时间 (来自系统信息) -->
        <div class="bg-black/[0.02] border border-black/[0.04] rounded-xl p-2.5 space-y-0.5">
          <div class="text-xs text-ios-secondary font-medium">启动时间</div>
          <p class="text-xs sm:text-sm font-semibold text-ios-label font-mono tabular-nums truncate">
            {{ bootTime }}
          </p>
        </div>

        <!-- 服务器端口范围 -->
        <div class="bg-black/[0.02] border border-black/[0.04] rounded-xl p-2.5 space-y-0.5">
          <div class="text-xs text-ios-secondary font-medium">服务器端口范围</div>
          <p class="text-xs sm:text-sm font-semibold text-ios-label font-mono truncate" :title="formatPortRange(meta)">
            {{ formatPortRange(meta) }}
          </p>
        </div>

        <!-- 线路带宽 -->
        <div class="bg-black/[0.02] border border-black/[0.04] rounded-xl p-2.5 space-y-0.5">
          <div class="text-xs text-ios-secondary font-medium">线路带宽</div>
          <p class="text-xs sm:text-sm font-semibold text-ios-label font-mono truncate" :title="meta.bandwidthMbps ? `${meta.bandwidthMbps} Mbps` : '—'">
            {{ meta.bandwidthMbps ? `${meta.bandwidthMbps} Mbps` : '—' }}
          </p>
        </div>

        <!-- 创建时间 -->
        <div class="bg-black/[0.02] border border-black/[0.04] rounded-xl p-2.5 space-y-0.5">
          <div class="text-xs text-ios-secondary font-medium">创建时间</div>
          <p class="text-xs sm:text-sm font-semibold text-ios-label truncate">
            {{ node.createdAt ? formatTime(node.createdAt) : '—' }}
          </p>
        </div>
      </div>

      <!-- 客户端连接地址：订阅与分享链接优先使用它；为空时订阅不会包含本服务器的入站 -->
      <div v-if="!connectAddress(node)" class="bg-ios-orange/10 border border-ios-orange/30 rounded-xl p-2.5 flex flex-wrap items-center justify-between gap-2">
        <span class="text-xs text-ios-orange">未设置连接地址，订阅不会包含该服务器的入站。</span>
        <button v-if="isOwner" type="button" class="text-xs text-ios-blue hover:underline font-medium" @click="$emit('tab', 'settings')">前往节点设置</button>
      </div>
      <div v-else-if="node.connectHost" class="bg-black/[0.02] border border-black/[0.04] rounded-xl p-2.5 flex items-center justify-between gap-2">
        <span class="text-xs text-ios-secondary font-medium shrink-0">客户端连接地址</span>
        <span class="text-xs sm:text-sm font-semibold text-ios-label font-mono truncate" :title="node.connectHost">{{ node.connectHost }}</span>
      </div>

      <!-- 备注说明 -->
      <div v-if="cleanRemark(meta.remark)" class="bg-black/[0.02] border border-black/[0.04] rounded-xl p-2.5 flex items-center justify-between">
        <div class="flex items-center gap-2 min-w-0">
          <span class="text-xs text-ios-secondary font-medium shrink-0">备注说明</span>
          <span class="text-xs sm:text-sm font-medium text-ios-label truncate" :title="cleanRemark(meta.remark)">
            {{ cleanRemark(meta.remark) }}
          </span>
        </div>
      </div>
    </section>

    <!-- 3 System Performance Panels: 硬件信息, 存储信息, 网络信息 (Full Width 3 Columns) -->
    <ServerSystemPanels
      :node="node"
      :metrics="metrics"
      :now="now"
      :node-traffic="nodeTraffic"
      :machine-traffic="machineTraffic"
      :statistics-notice="statisticsNotice"
    />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import type { MachineTrafficSummary, NodeView } from '../../api';
import type { NodeTraffic } from '../../../../app/statisticsCache';
import { type NodeMeta, resolveCountryInfo, countrySourceLabel, cleanRemark, formatPortRange } from '../../nodeMeta';
import { hostMetrics, uptime } from '../../metrics';
import { formatTime } from '../../../../app/auth';
import { serverStatus, relativeHeartbeat, processingNotice } from '../serverListModel';
import type { NodeGroup } from '../../groupsApi';
import StatusBadge from '../../../../components/StatusBadge.vue';
import RelayCleanupBadge from '../RelayCleanupBadge.vue';
import ServerFinancialCards from './ServerFinancialCards.vue';
import ServerSystemPanels from './ServerSystemPanels.vue';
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
  groups?: NodeGroup[];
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

const heartbeatRelative = computed(() => {
  if (statusNode.value?.lastHeartbeat) {
    return relativeHeartbeat(statusNode.value.lastHeartbeat, props.statusNow ?? props.now);
  }
  return '—';
});

const metrics = computed(() => hostMetrics(props.node, props.now));

const uptimeDisplay = computed(() => {
  return uptime(metrics.value.host_uptime_seconds);
});

const bootTime = computed(() => {
  const s = metrics.value.host_uptime_seconds;
  if (s === undefined || !Number.isFinite(s) || s <= 0) return '—';
  const bootDate = new Date(props.now - s * 1000);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${bootDate.getFullYear()}-${pad(bootDate.getMonth() + 1)}-${pad(bootDate.getDate())} ${pad(bootDate.getHours())}:${pad(bootDate.getMinutes())}:${pad(bootDate.getSeconds())}`;
});

const connections = computed(() => {
  const h = Object.keys(metrics.value).length ? props.node.heartbeat : undefined;
  const at = (h?.active_connections_observed_at?.seconds ?? 0) * 1000;
  return h?.active_connections_measured && h.active_connections_scope === 'proxy_user_sessions_v1' && props.node.enabled && h.core_healthy === true && props.now - at >= -5000 && props.now - at < 45000 ? String(h.active_connections ?? 0) : '—';
});

const statusNode = computed(() => props.displayNode === undefined ? props.node : props.displayNode);
const status = computed(() => statusNode.value ? serverStatus(statusNode.value, props.statusNow ?? props.now) : { key: 'deleted', tone: 'disabled', label: '已删除' });
// Where the stored public address came from, so "no address yet" and "the Owner
// pinned this one" do not read the same (§11.1).
const publicIpSourceText = computed(() => {
  if (props.node.publicIpSource === 'manual') return '手动设置';
  if (props.node.publicIpSource === 'auto') return '自动探测';
  return '未探测到';
});

defineEmits<{ changed: []; tab: [value: string] }>();

async function copyId() {
  try {
    await navigator.clipboard.writeText(props.node.id);
    showToast('已复制服务器 ID');
  } catch {
    showToast('复制失败，请手动复制 ID', 'error');
  }
}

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
