<template>
  <div class="space-y-3.5">
    <!-- Header Section with Back Button directly to the left of the server name -->
    <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
      <div class="flex items-center gap-2 sm:gap-2.5 min-w-0">
        <router-link
          to="/nodes"
          class="p-1.5 -ml-1.5 rounded-xl text-ios-secondary hover:text-ios-blue hover:bg-ios-blue/10 active:bg-ios-blue/20 transition-all inline-flex items-center justify-center shrink-0"
          title="返回服务器列表"
          aria-label="返回服务器列表"
        >
          <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.2" d="M15 19l-7-7 7-7" />
          </svg>
        </router-link>

        <h1 class="text-ios-label tracking-normal truncate text-xl font-bold leading-snug">
          {{ node?.name || '服务器详情' }}
        </h1>
        <StatusBadge v-if="node" :status="status.tone" :label="status.label" class="shrink-0" /><RelayCleanupBadge v-if="node" :node="node" /><SourceAddressBadge v-if="displayNode" :node="displayNode" :status-key="status.key" />
        <span v-if="stateReset && !['not_needed', 'success'].includes(stateReset.state)" class="rounded-full bg-amber-500/10 text-amber-700 border border-amber-500/20 px-2 py-0.5 text-xs font-semibold shrink-0">旧数据清理：{{ stateResetLabel }}</span>
      </div>
      <div v-if="node && displayNode && !pending" class="flex items-center gap-4 text-xs text-ios-secondary tabular-nums">
        <span :title="'心跳报告: ' + (displayNode.lastHeartbeat ? formatTime(displayNode.lastHeartbeat) : '从未上报')">{{ displayNode.lastHeartbeat ? relativeHeartbeat(displayNode.lastHeartbeat, statusNow) : '—' }}</span>
        <span>{{ !node.enabled ? '已停用' : node.maintenance ? '维护中' : node.allowSubscription ? '允许订阅' : '订阅隐藏' }}</span>
        <button type="button" class="text-ios-blue hover:underline" :title="'复制完整服务器 ID: ' + node.id" @click="copyId">复制 ID</button>
      </div>
    </div>

    <p v-if="runtimeError" role="status" class="rounded-xl bg-ios-orange/10 p-3 text-sm text-ios-orange">{{ runtimeError }}</p>
    <ErrorState v-if="error && awaiting" :message="error" @retry="load" />
    <div v-else-if="!node || awaiting" class="space-y-3.5">
      <div aria-hidden="true" class="h-10 w-72 max-w-full rounded-xl bg-black/[0.03] animate-pulse"></div>
      <LoadingSkeleton v-for="(part, index) in skeleton" :key="index" v-bind="part" />
    </div>
    <p v-else-if="!displayNode" role="status" class="rounded-xl bg-ios-orange/10 p-4 text-sm text-ios-orange">服务器已删除或不存在。</p>
    <template v-else>
      <p v-if="status.key === 'core_error' && displayNode.heartbeat?.spool_status?.failure_code === 'queue_unavailable'" role="status" class="rounded-xl bg-ios-red/10 p-3 text-sm text-ios-red">Agent 无法打开流量队列，代理服务已阻断。请查看 Agent 日志，恢复流量队列后重启 Agent。</p>
      <p v-else-if="status.key === 'core_error'" role="status" class="rounded-xl bg-ios-red/10 p-3 text-sm text-ios-red">{{ node.heartbeat?.core_healthy === false && node.heartbeat.core_error === 'accounting_interrupted' ? '代理已停止，流量消费需要核对；已采集流量继续补传。' : `最后心跳报告核心 ${unhealthyCoreLabel(displayNode) || node.capabilities?.core_name || '代理核心'} 未通过健康检查，请检查该核心的程序与配置发布结果。` }}</p>
      <p v-if="sourceAlert && !sourceAlert.failed" role="status" class="rounded-xl bg-ios-red/10 p-3 text-sm text-ios-red">以下出口地址已不在服务器上，使用它们的流量会失败：{{ sourceAlert.issues.map(describeSourceIssue).join('；') }}。请把地址加回服务器，或改选后重新发布配置。</p>
      <p v-else-if="sourceAlert" role="status" class="rounded-xl bg-ios-orange/10 p-3 text-sm text-ios-orange">Agent 无法检查出口 IP 是否仍在服务器上，请查看该服务器的 Agent 日志。</p>
      <p v-if="hostListIssue" role="status" class="rounded-xl bg-ios-orange/10 p-3 text-sm text-ios-orange">{{ describeHostListAlert(hostListIssue) }}</p>
      <p v-if="error" role="status" class="text-sm text-ios-red">{{ error }}</p>
      <p v-if="warnings.length" role="status" class="text-sm text-ios-orange">{{ warnings.join('；') }}</p>
      <nav class="ios-segmented-container inline-flex overflow-x-auto max-w-full -mt-0.5" aria-label="服务器详情页签">
        <button v-for="tab in tabs" :key="tab.key" class="ios-segmented-item whitespace-nowrap" :class="activeTab === tab.key ? 'active' : ''" :aria-current="activeTab === tab.key ? 'page' : undefined" @click="selectTab(tab.key)">{{ tab.label }}</button>
      </nav>
      <template v-if="pending">
        <ServerSetupGuide v-if="activeTab === 'overview'" :node="node" :command="enrollment?.installCode(node.id)" @install="enrollment?.reissue(node)" />
        <p v-else-if="activeTab !== 'settings'" class="text-sm text-ios-secondary">服务器待登记，完成 Agent 安装并等待首次心跳后可查看此页。</p>
      </template>
      <template v-else>
        <p v-if="offline" class="rounded-xl bg-ios-orange/10 p-4 text-sm text-ios-orange">{{ status.label }} · 最后心跳 {{ formatTime(displayNode.lastHeartbeat) }}</p>
        <ServerOverview v-if="activeTab === 'overview'" :key="node.id" :node="node" :display-node="displayNode" :status-now="statusNow" :meta="meta" :now="now" :node-traffic="nodeTraffic" :machine-traffic="machineTraffic" :statistics-notice="trafficStatus" :latest-revision="latestRevision" @changed="load" @tab="selectTab" />
        <ServerNodes v-else-if="activeTab === 'nodes'" :key="node.id" :refresh="nodeRefresh" :node="node" :unpublished="unpublished" @edit="openEditor" @saved="nodeSaved" @publish="revisionsPanel?.publishCurrent()" />
        <ServerRevisions v-show="activeTab === 'revisions'" :key="node.id" ref="revisionsPanel" :node="node" :refresh="revisionRefresh" :active="activeTab === 'revisions'" :latest-revision="latestRevision" @changed="load" @published="published" />
        <ServerTuning v-if="activeTab === 'tuning' && !node.deletedAt" :key="node.id" :node="node" :is-owner="isOwner" @refresh-node="refreshNode" />
        <NodeEditorDrawer v-if="editorOpen && isOwner" :server-id="node.id" :inbound="editing" origin="server" @close="editorOpen = false" @saved="nodeSaved" />
      </template>
      <ServerSettings v-if="activeTab === 'settings' && isOwner" ref="settingsPanel" :key="node.id" :node="node" :meta="meta" @changed="load" @install="enrollment?.reissue(node)" @delete="deletion?.prompt(node)" />
    </template>
    <ConfirmDialog v-model="discardOpen" title="有未保存的更改" message="离开后将丢失设置中尚未保存的修改，确认离开？" confirm-text="放弃修改并离开" @confirm="discard" />
    <ServerEnrollment v-if="isOwner" ref="enrollment" @changed="load" />
    <ServerDeleteDialog v-if="isOwner" ref="deletion" @changed="deleted" />
  </div>
</template>
<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { invalidatesRead } from '../../../app/apiClient';
import { computed, ref, watch, onMounted, onUnmounted } from 'vue';
import { useRoute, useRouter, onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router';
import { nodeAPI, type NodeView, type StateResetStatus } from '../api';
import { getNodeMeta, loadNodeMeta } from '../nodeMeta';
import { forgetInventory, recallNode, updateRemembered } from '../nodeSnapshots';
import { useNodeRuntime } from '../useNodeRuntime';
import { deploymentAPI, type Revision } from '../../system/deploymentApi';
import { isOwner } from '../../../app/auth';
import { showToast } from '../../../app/api';
import { nodeStatusMatches } from '../../../app/nodeStatusEvents';
import { useStatistics } from '../../../app/useStatistics';
import ErrorState from '../../../components/ErrorState.vue';
import LoadingSkeleton from '../../../components/LoadingSkeleton.vue';
import StatusBadge from '../../../components/StatusBadge.vue';
import RelayCleanupBadge from '../components/RelayCleanupBadge.vue';
import SourceAddressBadge from '../components/SourceAddressBadge.vue';
import ConfirmDialog from '../../../components/ConfirmDialog.vue';
import { relativeHeartbeat, serverStatus } from '../components/serverListModel';
import { describeHostListAlert, describeSourceIssue, hostListAlert, sourceAddressAlert } from '../sourceAddress';
import { unhealthyCoreLabel } from '../coreSummary';
import { detailState } from '../components/detail/serverDetailModel';
import ServerSetupGuide from '../components/detail/ServerSetupGuide.vue';
import NodeEditorDrawer from '../../proxy/components/node-editor/NodeEditorDrawer.vue';
import type { Inbound } from '../../proxy/api';
import { formatTime } from '../../../app/auth';
import ServerOverview from '../components/detail/ServerOverview.vue';
import ServerNodes from '../components/detail/ServerNodes.vue';
import ServerRevisions from '../components/detail/ServerRevisions.vue';
import ServerTuning from '../components/detail/ServerTuning.vue';
import ServerSettings from '../components/detail/ServerSettings.vue';
import ServerEnrollment from '../components/ServerEnrollment.vue';
import ServerDeleteDialog from '../components/ServerDeleteDialog.vue';

const route = useRoute(), router = useRouter();
// Opened from the list, the server it displayed is shown until load() replaces it.
const remembered = recallNode(String(route.params.id || ''));
const node = ref<NodeView | null>(remembered ?? null), confirmed = ref(!remembered);
watch(node, value => { confirmed.value = true; if (value) updateRemembered(value); });
const error = ref(''), loading = ref(false), warnings = ref<string[]>([]);
const stateReset = ref<StateResetStatus | null>(null);
const stateResetLabel = computed(() => ({ pending: '待执行', queued: '排队中', running: '清理中', success: '已完成', failed: '失败', blocked: '受阻' } as Record<string, string>)[stateReset.value?.state || ''] || stateReset.value?.state || '');
const revisions = ref<Revision[]>([]), now = ref(Date.now());
const runtime = useNodeRuntime({ onInventoryChanged: () => { void refreshNode(true); } });
const { statusNow, error: runtimeError } = runtime;
const displayNode = computed(() => node.value ? runtime.project(node.value) : null);
const status = computed(() => !node.value ? { key: 'loading', tone: 'offline', label: '读取中' } : !displayNode.value ? { key: 'deleted', tone: 'disabled', label: '已删除' } : serverStatus(displayNode.value, statusNow.value));
const sourceAlert = computed(() => displayNode.value ? sourceAddressAlert(displayNode.value, status.value.key) : null);
const hostListIssue = computed(() => displayNode.value ? hostListAlert(displayNode.value, status.value.key) : null);
const pending = computed(() => displayNode.value && detailState(displayNode.value) === 'pending');
const offline = computed(() => ['offline', 'reconnecting', 'disabled', 'deleted'].includes(status.value.key));
const editorOpen = ref(false), editing = ref<Inbound | null>(null), unpublished = ref(false), nodeRefresh = ref(0), revisionRefresh = ref(0);

function openEditor(item: Inbound | null) {
  if (!isOwner.value || node.value?.deletedAt) return;
  editing.value = item;
  editorOpen.value = true;
}

function nodeSaved() {
  unpublished.value = true;
  nodeRefresh.value++;
  void load();
}

function published() {
  unpublished.value = false;
}

async function copyId() {
  if (!node.value) return;
  try {
    await navigator.clipboard.writeText(node.value.id);
    showToast('已复制服务器 ID');
  } catch {
    showToast('复制失败，请手动复制 ID', 'error');
  }
}

const discardOpen = ref(false);
let resolveDiscard: ((value: boolean) => void) | undefined;

async function canLeave() {
  if (!settingsPanel.value?.hasUnsaved) return true;
  if (resolveDiscard) return false;
  discardOpen.value = true;
  return new Promise<boolean>(resolve => {
    resolveDiscard = resolve;
  });
}

function discard() {
  resolveDiscard?.(true);
  resolveDiscard = undefined;
}

function cancelDiscard() {
  resolveDiscard?.(false);
  resolveDiscard = undefined;
}

watch(discardOpen, value => {
  if (!value) cancelDiscard();
});

onBeforeRouteLeave(canLeave);
onBeforeRouteUpdate((to, from) => {
  if (route.name !== 'NodeDetail') return true;
  return to.params.id !== from.params.id || to.query.tab !== from.query.tab ? canLeave() : true;
});

const meta = computed(() => node.value ? getNodeMeta(node.value.id) : {});
const latestRevision = computed(() => revisions.value.length ? Math.max(...revisions.value.map(rev => rev.id)) : undefined);
const tabs = computed(() => [
  { key: 'overview', label: '概况' },
  { key: 'nodes', label: '节点' },
  { key: 'revisions', label: '配置版本' },
  { key: 'tuning', label: '调优' },
  ...(isOwner.value ? [{ key: 'settings', label: '设置' }] : [])
]);

// Any other name, such as the former monitoring tab, opens 概况.
const aliases: Record<string, string> = { config: 'revisions' };
const activeTab = computed(() => {
  const raw = typeof route.query.tab === 'string' ? route.query.tab : '';
  const key = aliases[raw] || raw;
  return tabs.value.some(tab => tab.key === key) ? key : 'overview';
});
// Only 概况 may show remembered data; the other tabs edit what the panel has now.
const awaiting = computed(() => !node.value || (!confirmed.value && activeTab.value !== 'overview'));
// The first load shows the shape of the tab that is about to open.
const skeleton = computed(() => {
  switch (activeTab.value) {
    case 'nodes': return [{ variant: 'table' as const, rows: 5, columns: 6 }];
    case 'revisions': return [{ variant: 'timeline' as const, rows: 8, cardClass: 'panel-card p-5 pt-[113px] sm:pt-[70px]' }];
    case 'tuning': return ['h-[324px] sm:h-[308px] xl:h-[188px]', 'h-[54px]', 'h-[54px]'].map(cardClass => ({ variant: 'cards' as const, rows: 1, gridClass: '', cardClass }));
    case 'settings': return [
      {
        variant: 'cards' as const, rows: 3,
        gridClass: '!gap-4 md:grid-cols-2 xl:grid-cols-3 [&>:nth-child(3)]:h-[344px] md:[&>:nth-child(3)]:col-span-2 md:[&>:nth-child(3)]:h-[352px] xl:[&>:nth-child(3)]:col-span-1 xl:[&>:nth-child(3)]:h-[576px]',
        cardClass: 'h-[552px] md:h-[576px]'
      },
      { variant: 'cards' as const, rows: 1, gridClass: 'pt-0.5', cardClass: 'h-[77px] sm:h-[49px]' }
    ];
    default: return [
      { variant: 'cards' as const, rows: 1, gridClass: '', cardClass: 'h-[934px] md:h-[498px] xl:h-[478px] 2xl:h-[250px]' },
      { variant: 'cards' as const, rows: 1, gridClass: '', cardClass: 'h-[281px] sm:h-[169px] 2xl:h-[121px]' },
      // The padding stands for the 监控 heading row.
      { variant: 'cards' as const, rows: 1, gridClass: 'pt-[50px]', cardClass: 'h-[986px] lg:h-[510px]' }
    ];
  }
});
const { data: statistics, notice: statisticsNotice } = useStatistics(() => {
  const current = node.value;
  if (route.name === 'NodeDetail' && current && current.id === route.params.id && !current.deletedAt && !pending.value && activeTab.value === 'overview') {
    return current.id;
  }
  return undefined;
});
const nodeTraffic = computed(() => statistics.value?.nodeTraffic[0]);
const machineTraffic = computed(() => statistics.value?.machineTraffic[0]);
const trafficStatus = computed(() => [statisticsNotice.value, statistics.value?.machineError && `整机流量读取失败（${statistics.value.machineError}）`].filter(Boolean).join('；'));

function selectTab(tab: string) {
  if (route.name !== 'NodeDetail' || tab === activeTab.value) return;
  void router.replace({ query: { ...route.query, tab } });
}

const settingsPanel = ref<InstanceType<typeof ServerSettings>>();
const revisionsPanel = ref<InstanceType<typeof ServerRevisions>>();
const enrollment = ref<InstanceType<typeof ServerEnrollment>>();
const deletion = ref<InstanceType<typeof ServerDeleteDialog>>();

function deleted() {
  forgetInventory();
  void router.push('/nodes');
}

let generation = 0, timer: ReturnType<typeof setInterval> | undefined;

// Share reads between SSE/full loads and the lightweight heartbeat refresh.
const nodeRequests = new Map<string, Promise<NodeView>>();
function readNode(id: string): Promise<NodeView> {
  const pending = nodeRequests.get(id);
  if (pending) return pending;
  const promise = nodeAPI.get(id).finally(() => nodeRequests.delete(id));
  nodeRequests.set(id, promise);
  return promise;
}
let refreshing = false, mounted = false, refreshAgain = false;
let refreshTimer: ReturnType<typeof setInterval> | undefined;
async function refreshNode(queue = false) {
  if (!mounted || document.visibilityState !== 'visible' || route.name !== 'NodeDetail') return;
  if (loading.value || refreshing) { if (queue) refreshAgain = true; return; }
  refreshAgain = false;
  const id = String(route.params.id || ''), current = generation;
  refreshing = true;
  try {
    const server = await readNode(id);
    if (!mounted || current !== generation || route.params.id !== id) return;
    // ServerSettings owns an edit copy and only initializes it when node.id changes.
    node.value = server;
    now.value = Date.now();
    error.value = '';
  } catch (e) {
    if (mounted && current === generation) { if (invalidatesRead(e)) node.value = null; error.value = (e as Error).message; }
  } finally {
    refreshing = false;
    if (refreshAgain) void refreshNode();
  }
}
function visibilityChanged() {
  if (document.visibilityState === 'visible') { void refreshNode(); void loadSupplements(); }
}

async function load() {
  if (loading.value) return;
  if (route.name !== 'NodeDetail') return;
  supplementGeneration++; supplementReading = false;
  const id = String(route.params.id || ''), current = ++generation;
  loading.value = true;
  error.value = '';
  try {
    const server = await readNode(id);
    if (!mounted || current !== generation) return;
    node.value = server;
    void loadSupplements();
  } catch (e) {
    if (current === generation) { if (invalidatesRead(e)) node.value = null; error.value = (e as Error).message; }
  } finally {
    if (current === generation) {
      loading.value = false;
      if (refreshAgain) void refreshNode();
    }
  }
}

let supplementGeneration = 0, supplementReading = false;
async function loadSupplements() {
  if (supplementReading || !node.value || document.visibilityState !== 'visible' || !['overview', 'settings'].includes(activeTab.value)) return;
  supplementReading = true;
  const id = node.value.id, current = generation, ticket = ++supplementGeneration, startedTab = activeTab.value;
  try {
    if (activeTab.value === 'settings') {
      try { await loadNodeMeta(id); } catch (e) { if (current === generation) warnings.value = [(e as Error).message]; }
      return;
    }
    const notices: string[] = [];
    const optional = async <T,>(label: string, promise: Promise<T>, fallback: T): Promise<T> => {
      try {
        return await promise;
      } catch (e) {
        notices.push(`${label}：${(e as Error).message}`);
        return fallback;
      }
    };
    const [revisionResult, , resetResult] = await Promise.all([
      isOwner.value ? optional('版本读取失败', deploymentAPI.nodeRevisions(id, 1, 20).then(result => result.items), revisions.value) : Promise.resolve([]),
      optional('元数据读取失败', loadNodeMeta(id), null),
      isOwner.value ? optional('旧数据清理状态读取失败', nodeAPI.stateResetStatus(id), { state: 'not_needed', discardedUsage: 'unknown' } as StateResetStatus) : Promise.resolve(null)
    ]);
    if (current !== generation || ticket !== supplementGeneration) return;
    revisions.value = revisionResult;
    stateReset.value = resetResult;
    revisionRefresh.value++;
    warnings.value = notices;
  } finally {
    if (ticket === supplementGeneration) {
      supplementReading = false;
      if (current === generation && startedTab !== activeTab.value) void loadSupplements();
    }
  }
}

watch(activeTab, () => { void loadSupplements(); });

// Only this node's status events (or the empty "all nodes" event) refresh the page.
function nodeStatusChanged(event: Event) {
  if (nodeStatusMatches(event, String(route.params.id || ''))) void refreshNode(true);
}

watch(() => route.params.id, () => {
  if (route.name !== 'NodeDetail') return;
  generation++;
  supplementGeneration++; supplementReading = false;
  loading.value = false;
  editorOpen.value = false;
  unpublished.value = false;
  node.value = null;
  revisions.value = [];
  warnings.value = [];
  void load();
});

onMounted(() => {
  mounted = true;
  void instantLoad(load);
  refreshTimer = setInterval(visibilityChanged, 60000);
  document.addEventListener('visibilitychange', visibilityChanged);
  timer = setInterval(() => {
    now.value = Date.now();
  }, 5000);
  window.addEventListener('proxy-node-status', nodeStatusChanged);
});

onUnmounted(() => {
  mounted = false;
  if (refreshTimer) clearInterval(refreshTimer);
  document.removeEventListener('visibilitychange', visibilityChanged);
  cancelDiscard();
  generation++;
  if (timer) clearInterval(timer);
  window.removeEventListener('proxy-node-status', nodeStatusChanged);
});
</script>
