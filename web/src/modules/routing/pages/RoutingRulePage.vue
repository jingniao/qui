<template>
  <div class="space-y-6">
    <!-- Header -->
    <PageHeader
      :title="title"
      parent="分流控制"
      :description="description"
    >
      <template #actions>
        <button v-if="isOwner && egressGroups.length" type="button" class="ios-btn-secondary" @click="egressGroupsVisible = true">管理出站服务器组</button>
        <button v-if="isOwner" type="button" class="ios-btn-secondary" @click="openEgressGroup(null)">新建出站服务器组</button>
        <router-link to="/routing/rules/new" class="ios-btn-primary inline-flex items-center gap-1.5">
          <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4" />
          </svg>
          <span>创建节点策略</span>
        </router-link>
        <button
          v-if="isOwner"
          type="button"
          @click="openPublish"
          class="ios-btn-secondary"
        >
          发布到节点
        </button>
      </template>
    </PageHeader>

    <!-- Search Bar -->
    <form @submit.prevent="search" class="flex flex-wrap items-center gap-3">
      <div class="relative flex-1 max-w-md">
        <svg class="w-4 h-4 text-ios-tertiary absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
        </svg>
        <input
          v-model="keyword"
          placeholder="搜索策略名称、范围或条件…"
          class="ios-search-input"
        />
        <button
          v-if="keyword"
          type="button"
          @click="keyword = ''; search()"
          class="absolute right-2.5 top-1/2 -translate-y-1/2 text-ios-tertiary hover:text-ios-label p-0.5 rounded-full hover:bg-black/5 transition-colors"
          title="清空"
        >
          <svg class="w-3.5 h-3.5" viewBox="0 0 20 20" fill="currentColor">
            <path fill-rule="evenodd" d="M10 18a8 8 0 100-16 8 8 0 000 16zM8.707 7.293a1 1 0 00-1.414 1.414L8.586 10l-1.293 1.293a1 1 0 101.414 1.414L10 11.414l1.293 1.293a1 1 0 001.414-1.414L11.414 10l1.293-1.293a1 1 0 00-1.414-1.414L10 8.586 8.707 7.293z" clip-ruleodd="evenodd" />
          </svg>
        </button>
      </div>
      <button class="ios-search-btn shrink-0">查询</button>
    </form>

    <!-- Table States -->
    <ErrorState v-if="error" :message="error" @retry="load" />
    <ErrorState v-if="publicationError" :message="publicationError" @retry="refreshPublications" />
    <LoadingSkeleton v-if="loading && !display.ready" variant="table" :rows="6" :columns="6" />
    <EmptyState
      v-else-if="display.ready && !rules.length"
      title="暂无节点策略"
      description="未命中任何自定义策略时，流量将使用各节点入站配置的默认出站路由。"
    />

    <!-- Rules Table -->
    <DataTable v-else-if="display.ready">
      <template #header>
        <th>优先级 / 策略名称</th>
        <th>生效范围 (Scope)</th>
        <th>匹配条件 / 规则集</th>
        <th>服务器动作 (Action)</th>
        <th>发布状态</th>
        <th class="text-right pr-6">操作</th>
      </template>
      <template #body>
        <tr v-for="rule in rules" :key="rule.id" class="hover:bg-black/[0.015] transition-colors">
          <!-- 1. Priority & Name -->
          <td class="p-4">
            <div class="flex items-center gap-2">
              <span class="font-mono tabular-nums text-xs font-bold text-neutral-400">#{{ rule.priority }}</span>
              <router-link :to="`/routing/rules/${rule.id}/edit`" class="text-ios-blue font-semibold hover:underline text-base truncate">
                {{ rule.name }}
              </router-link>
            </div>
            <p v-if="rule.remark" class="text-xs text-neutral-400 mt-0.5 truncate max-w-xs">{{ rule.remark }}</p>
          </td>

          <!-- 2. Scope -->
          <td class="text-xs text-ios-secondary">
            <div class="flex flex-wrap gap-1">
              <span class="text-ios-secondary">
                {{ scopeSummary(rule) }}
              </span>
            </div>
          </td>

          <!-- 3. Match Conditions -->
          <td class="text-xs max-w-72 text-ios-secondary">
            <p class="font-mono text-neutral-800 line-clamp-2 leading-relaxed">{{ matchSummary(rule) }}</p>
            <p v-if="rule.match.time_range" class="text-ios-tertiary mt-1 flex items-center gap-1 font-sans">
              <svg class="w-3.5 h-3.5 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z" />
              </svg>
              <span>{{ rule.match.time_range }} · {{ rule.timezone }}</span>
            </p>
          </td>

          <!-- 4. Action -->
          <td class="text-xs">
            <span class="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full font-semibold" :class="getActionBadgeClass(rule.action.type)">
              <span class="w-1.5 h-1.5 rounded-full" :class="getActionDotClass(rule.action.type)"></span>
              <span>{{ actionNames[rule.action.type] || rule.action.type }}</span>
            </span>
            <p v-if="rule.action.target_id" class="text-xs text-ios-secondary mt-1 font-mono font-medium truncate max-w-[180px]">
              ↳ {{ targetName(rule.action.type, rule.action.target_id) }}
            </p>
          </td>

          <!-- 5. Publishing Status -->
          <td class="text-xs">
            <div v-if="publications[rule.id]" class="flex flex-col items-start gap-1">
              <span
                class="inline-flex items-center gap-1.5"
                :class="publicationLabels[publications[rule.id].status].style"
              >
                <span class="h-1.5 w-1.5 rounded-full bg-current" aria-hidden="true"></span>
                {{ publicationLabels[publications[rule.id].status].text }}
              </span>
              <div v-if="publications[rule.id].status === 'publishing'" class="mt-0.5 flex flex-col gap-1">
                <progress
                  class="h-1.5 w-24 accent-ios-blue"
                  :aria-label="`${rule.name}发布进度`"
                  :value="publications[rule.id].confirmed"
                  :max="publications[rule.id].total"
                />
                <span class="tabular-nums text-ios-secondary">
                  入口已确认 {{ publications[rule.id].confirmed }} / {{ publications[rule.id].total }} 台
                </span>
              </div>
              <ul v-if="publications[rule.id].failures?.length" class="max-w-56 space-y-1 break-words text-ios-red">
                <li
                  v-for="failure in publications[rule.id].failures"
                  :key="`${failure.revision}:${failure.rollback}`"
                >
                  {{ failure.nodeName }} ·
                  <span v-if="failure.rollback && failure.code !== 'rollback_failed'">回滚失败 · </span>
                  {{ failure.code ? revisionResult(failure.code) : '节点未返回具体错误' }}
                  <span class="text-ios-tertiary"> #{{ failure.revision }}</span>
                </li>
              </ul>
            </div>
            <span v-else class="text-ios-tertiary" aria-label="发布状态未读取">—</span>
          </td>

          <!-- 6. Actions -->
          <td class="text-right pr-6 space-x-1.5 whitespace-nowrap">
            <router-link :to="`/routing/rules/${rule.id}/edit`" class="ios-action-btn-primary">
              编辑
            </router-link>
            <button type="button" @click="prompt(rule, 'status')" class="ios-action-btn-secondary">
              {{ rule.enabled ? '停用' : '启用' }}
            </button>
            <button type="button" @click="prompt(rule, 'delete')" class="ios-action-btn-danger">
              删除
            </button>
          </td>
        </tr>
      </template>
      <template #footer>
        <Pagination :total="total" :current-page="page" :page-size="20" @update:page="changePage" />
      </template>
    </DataTable>

    <!-- Confirm Dialog -->
    <ConfirmDialog
      v-model="confirmVisible"
      title="确认策略草稿修改"
      :message="`对策略 ${target?.name || ''} 执行${operation === 'delete' ? '删除' : '启用状态切换'}？修改后需等待或执行 Agent 发布配置才会更新节点运行状态。`"
      @confirm="execute"
    />

    <AppDialog v-if="egressGroupsVisible" v-model="egressGroupsVisible" title="管理出站服务器组">
      <ul class="divide-y divide-black/[0.06]">
        <li v-for="group in egressGroups" :key="group.id" class="flex items-center gap-3 py-2 text-sm">
          <div class="min-w-0 flex-1">
            <p class="break-words font-semibold">{{ group.name }}</p>
            <p class="break-all text-xs text-ios-secondary">
              {{ group.serverIds.length }} 台手选服务器<span v-if="group.namePattern"> · 正则 {{ group.namePattern }}</span>
            </p>
          </div>
          <button type="button" :disabled="egressGroupDeleting" class="ios-action-btn-secondary" @click="openEgressGroup(group)">编辑</button>
          <button type="button" :disabled="egressGroupDeleting" class="ios-action-btn-danger" @click="confirmEgressGroupDeletion(group)">删除</button>
        </li>
      </ul>
      <p v-if="!egressGroups.length" class="text-sm text-ios-secondary">暂无出站服务器组。</p>
    </AppDialog>
    <ServerEgressGroupDialog v-if="egressGroupVisible" :group="editingEgressGroup" @close="closeEgressGroup" @saved="egressGroupSaved" />
    <ConfirmDialog
      v-model="confirmEgressGroupDelete"
      title="删除出站服务器组"
      :message="`删除出站服务器组「${deletingEgressGroup?.name || ''}」？组仍被节点策略引用时无法删除。`"
      @confirm="deleteEgressGroup"
    />

    <!-- Publish to nodes -->
    <AppDialog
      v-model="publishVisible"
      title="发布到节点"
      description="只列出有待发布更改的节点。远端出站目标随关联批次发布。"
      :confirm-text="publishNodes.length && !operationActive(publishJob) ? '开始发布' : ''"
      :loading="publishLoading || !publishNodes.some(item => item.checked)"
      @confirm="runPublish"
    >
      <p v-if="publishChecking" class="text-sm text-ios-tertiary" role="status">正在检查待发布更改…</p>
      <ErrorState v-else-if="publishPreviewError" :message="publishPreviewError" @retry="openPublish" />
      <p v-else-if="!publishJob && !publishNodes.length && !publishUnavailable.length" class="text-sm text-ios-tertiary">没有待发布的更改。</p>
      <div v-if="publishNodes.length" class="space-y-2">
        <label
          v-for="item in publishNodes"
          :key="item.id"
          class="flex items-center gap-2.5 text-sm cursor-pointer"
        >
          <input v-model="item.checked" type="checkbox" :disabled="publishLoading" class="w-4 h-4 shrink-0" />
          <span class="text-ios-label">{{ item.name }}</span>
        </label>
      </div>
      <div v-if="publishUnavailable.length" class="space-y-1 text-sm" role="alert">
        <p class="font-medium text-ios-label">以下节点暂时无法检查</p>
        <p v-for="item in publishUnavailable" :key="item.id" class="text-ios-red">{{ item.name }} · {{ item.error }}</p>
      </div>
      <div v-if="publishJob" class="space-y-1.5 border-t border-black/[0.06] pt-3">
        <p v-for="step in publishJob.steps" :key="step.position" class="text-xs">
          <span class="font-medium text-ios-label">{{ step.nodeName }}</span>
          <span class="ml-2" :class="OPERATION_STEP_TONE[step.status]">{{ publishStepText(step) }}</span>
        </p>
        <p v-if="operationActive(publishJob)" class="text-xs text-ios-tertiary" role="status">{{ OPERATION_BACKGROUND_NOTE }}</p>
        <div v-if="publishJob.status === 'paused'" class="flex flex-wrap gap-2 pt-1">
          <button type="button" class="ios-btn-secondary" :disabled="publishActing" @click="resumePublish(false)">继续</button>
          <button type="button" class="ios-btn-secondary" :disabled="publishActing" @click="resumePublish(true)">跳过这台继续</button>
          <button type="button" class="ios-btn-secondary" :disabled="publishActing" @click="cancelPublish">结束任务</button>
        </div>
        <div v-else-if="publishJob.status === 'running' && publishJob.steps.some(step => step.status === 'queued')" class="pt-1">
          <button type="button" class="ios-btn-secondary" :disabled="publishActing" @click="cancelPublish">停止后续节点</button>
        </div>
      </div>
    </AppDialog>
  </div>
</template>

<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { readTogether } from '../../../app/readTogether';
import { APIError } from '../../../app/apiClient';
import { retainedQuery, removePageItem } from '../../../app/retainedQuery';
import { ref, onMounted, onUnmounted } from 'vue';
import { policyAPI, serverEgressGroupAPI, input, actionNames, type PolicyPublication, type PolicyRecord, type ServerEgressGroup, type ServiceSet } from '../api';
import { proxyAPI, type Outbound, type OutboundGroup, type ProxyChain, choices } from '../../proxy/api';
import { nodeAPI, type NodeView } from '../../nodes/api';
import { deploymentAPI, type NodePublishCandidate, type NodePublishPreviewFailure } from '../../system/deploymentApi';
import { followOperationJob, operationActive, operationJobsAPI, operationStepText, OPERATION_BACKGROUND_NOTE, OPERATION_STEP_TONE, type OperationJob, type OperationStep } from '../../system/operationJobs';
import { revisionResult } from '../../system/revisionResult';
import { showToast } from '../../../app/api';
import { isOwner } from '../../../app/auth';
import PageHeader from '../../../components/PageHeader.vue';
import DataTable from '../../../components/DataTable.vue';
import Pagination from '../../../components/Pagination.vue';
import ConfirmDialog from '../../../components/ConfirmDialog.vue';
import AppDialog from '../../../components/AppDialog.vue';
import ServerEgressGroupDialog from '../components/ServerEgressGroupDialog.vue';
import ErrorState from '../../../components/ErrorState.vue';
import EmptyState from '../../../components/EmptyState.vue';
import LoadingSkeleton from '../../../components/LoadingSkeleton.vue';

withDefaults(
  defineProps<{
    title?: string;
    description?: string;
  }>(),
  {
    title: '节点策略',
    description: '管理服务器端的分流规则和访问控制，支持指定服务器或服务器组出站。'
  }
);

const outboundGroups = ref<OutboundGroup[]>([]);
const chains = ref<ProxyChain[]>([]);
const rules = ref<PolicyRecord[]>([]);
const services = ref<ServiceSet[]>([]);
const outbounds = ref<Outbound[]>([]);
const servers = ref<NodeView[]>([]);
const egressGroups = ref<ServerEgressGroup[]>([]);
const total = ref(0);
const page = ref(1);
const keyword = ref('');
const error = ref('');
const loading = ref(false);
const target = ref<PolicyRecord | null>(null);
const operation = ref('');
const confirmVisible = ref(false);
const publications = ref<Record<string, PolicyPublication>>({});
const publicationError = ref('');
const publicationLabels = {
  pending: { text: '待发布', style: 'whitespace-nowrap rounded-full px-2.5 py-0.5 font-medium bg-orange-50 text-orange-700' },
  publishing: { text: '发布中', style: 'text-ios-secondary' },
  published: { text: '已发布', style: 'text-ios-secondary' },
  disabled: { text: '未启用', style: 'text-ios-secondary' },
  failed: { text: '发布失败', style: 'whitespace-nowrap rounded-full px-2.5 py-0.5 font-medium bg-red-50 text-ios-red' }
};

function targetName(type: string, id: string) {
  if (type === 'ServerEgress') return servers.value.find(server => server.id === id)?.name || id;
  if (type === 'ServerEgressGroup') return egressGroups.value.find(group => group.id === id)?.name || id;
  return (
    outbounds.value.find(item => item.id === id)?.name ||
    outboundGroups.value.find(item => item.id === id)?.name ||
    chains.value.find(item => item.id === id)?.name ||
    id
  );
}

function scopeSummary(rule: PolicyRecord) {
  // v1.1 has no device scope: a user has one access identity, so the device count
  // that used to appear here no longer exists.
  const parts = [
    [rule.scope.user_ids?.length, '用户'],
    [rule.scope.node_ids?.length, '节点'],
    [rule.scope.group_ids?.length, '节点分组']
  ]
    .filter(item => item[0])
    .map(item => item[0] + ' ' + item[1]);
  return parts.join(' · ') || '全部用户与节点';
}

function matchSummary(rule: PolicyRecord) {
  const addresses = [
    ...(rule.match.domains || []),
    ...(rule.match.suffixes || []).map(value => '.' + value),
    ...(rule.match.cidrs || []),
    ...(rule.match.service_ids || []).map(id => services.value.find(service => service.id === id)?.name || id)
  ];
  return (
    (addresses.slice(0, 3).join('、') || '全部目标地址') +
    (addresses.length > 3 ? ` 等共 ${addresses.length} 项` : '') +
    ' · ' +
    (rule.match.network === 'all' ? 'TCP+UDP' : rule.match.network?.toUpperCase() || 'TCP') +
    (rule.match.ports?.length ? ' · 端口 ' + rule.match.ports.join(',') : '')
  );
}

function getActionBadgeClass(type: string): string {
  switch (type) {
    case 'Direct':
      return 'text-ios-secondary';
    case 'Block':
      return 'text-ios-secondary';
    case 'Outbound':
    case 'ServerEgress':
      return 'text-ios-secondary';
    case 'OutboundGroup':
    case 'ServerEgressGroup':
      return 'text-ios-secondary';
    case 'ProxyChain':
      return 'bg-amber-50 text-amber-700';
    default:
      return 'bg-neutral-100 text-neutral-800';
  }
}

function getActionDotClass(type: string): string {
  switch (type) {
    case 'Direct':
      return 'bg-emerald-500';
    case 'Block':
      return 'bg-red-500';
    case 'Outbound':
    case 'ServerEgress':
      return 'bg-ios-blue';
    case 'OutboundGroup':
    case 'ServerEgressGroup':
      return 'bg-purple-500';
    case 'ProxyChain':
      return 'bg-amber-500';
    default:
      return 'bg-neutral-600';
  }
}

let generation = 0;
const display = retainedQuery(() => { rules.value = []; total.value = 0; }, {
  name: 'routing-rules',
  read: () => ({
    rows: rules.value, count: total.value, services: services.value, outbounds: outbounds.value, outboundGroups: outboundGroups.value,
    chains: chains.value, servers: servers.value, egressGroups: egressGroups.value, publications: publications.value
  }),
  show: saved => {
    rules.value = saved.rows; total.value = saved.count; services.value = saved.services; outbounds.value = saved.outbounds;
    outboundGroups.value = saved.outboundGroups; chains.value = saved.chains; servers.value = saved.servers;
    egressGroups.value = saved.egressGroups; publications.value = saved.publications;
  }
});
async function load() {
  display.begin(page.value, keyword.value);
  const current = ++generation;
  loading.value = true; error.value = '';
  try {
    const [result, sets, outs, gs, cs, serverChoices, egress] = await readTogether([
      policyAPI.list(page.value, keyword.value),
      policyAPI.services(1, 100, 'routing'),
      proxyAPI.outbounds('', 1, 100),
      choices((p, s) => proxyAPI.groups('', p, s)),
      choices((p, s) => proxyAPI.chains('', p, s)),
      choices((p, size) => nodeAPI.choices(p, '', size)),
      serverEgressGroupAPI.list()
    ]);
    if (current !== generation) return;
    display.ready = true; rules.value = result.items;
    total.value = result.total;
    services.value = sets.items;
    outbounds.value = outs.items;
    outboundGroups.value = gs;
    chains.value = cs;
    servers.value = serverChoices;
    egressGroups.value = egress;
    error.value = '';
    void refreshPublications();
  } catch (e) {
    if (current === generation) { display.reject(e); error.value = (e as Error).message; }
  } finally {
    if (current === generation) loading.value = false;
  }
}

function search() {
  page.value = 1;
  load();
}

function changePage(value: number) {
  page.value = value;
  load();
}

function prompt(rule: PolicyRecord, action: string) {
  target.value = rule;
  operation.value = action;
  confirmVisible.value = true;
}

async function execute() {
  if (!target.value) return;
  try {
    if (operation.value === 'delete') {
      const id = target.value.id;
      await policyAPI.delete(id);
      removePageItem(rules, total, page, id, 20);
    } else {
      await policyAPI.save(target.value.id, { ...input(target.value), enabled: !target.value.enabled });
    }
    showToast('策略草稿已更新');
    await load();
  } catch (e) {
    showToast((e as Error).message, 'error');
  }
}

// ----------------- Publish to nodes -----------------
interface PublishChoice extends NodePublishCandidate { checked: boolean; }

const egressGroupVisible = ref(false);
const egressGroupsVisible = ref(false);
const editingEgressGroup = ref<ServerEgressGroup | null>(null);
const deletingEgressGroup = ref<ServerEgressGroup | null>(null);
const confirmEgressGroupDelete = ref(false);
const egressGroupDeleting = ref(false);

function openEgressGroup(group: ServerEgressGroup | null) {
  editingEgressGroup.value = group;
  egressGroupsVisible.value = false;
  egressGroupVisible.value = true;
}

function closeEgressGroup() {
  egressGroupVisible.value = false;
  if (editingEgressGroup.value) egressGroupsVisible.value = true;
}

async function egressGroupSaved(group: ServerEgressGroup) {
  showToast(editingEgressGroup.value ? '出站服务器组已更新' : '已创建出站服务器组');
  egressGroups.value = [...egressGroups.value.filter(item => item.id !== group.id), group];
  closeEgressGroup();
  await load();
}

function confirmEgressGroupDeletion(group: ServerEgressGroup) {
  deletingEgressGroup.value = group;
  confirmEgressGroupDelete.value = true;
}

async function deleteEgressGroup() {
  const group = deletingEgressGroup.value;
  if (!group) return;
  egressGroupDeleting.value = true;
  try {
    await serverEgressGroupAPI.delete(group.id);
    egressGroups.value = egressGroups.value.filter(item => item.id !== group.id);
    showToast('已删除出站服务器组');
    await load();
  } catch (e) {
    showToast((e as Error).message, 'error');
  } finally {
    deletingEgressGroup.value = null;
    egressGroupDeleting.value = false;
  }
}

const publishVisible = ref(false);
const publishLoading = ref(false);
const publishChecking = ref(false);
const publishPreviewError = ref('');
const publishNodes = ref<PublishChoice[]>([]);
const publishUnavailable = ref<NodePublishPreviewFailure[]>([]);
const publishJob = ref<OperationJob | null>(null);
const publishActing = ref(false);
let mounted = true;
let publicationGeneration = 0;
let publicationTimer: ReturnType<typeof setTimeout> | undefined;

async function refreshPublications() {
  clearTimeout(publicationTimer);
  const current = ++publicationGeneration;
  const ids = rules.value.map(rule => rule.id);
  if (!ids.length) {
    publications.value = {};
    publicationError.value = '';
    return;
  }
  try {
    const { items } = await policyAPI.publications(ids);
    if (!mounted || current !== publicationGeneration) return;
    publications.value = Object.fromEntries(items.map(item => [item.policyId, item]));
    publicationError.value = '';
  } catch (e) {
    if (!mounted || current !== publicationGeneration) return;
    publicationError.value = `读取节点策略发布状态失败：${(e as Error).message}`;
  } finally {
    if (mounted && current === publicationGeneration &&
        (publishLoading.value || Object.values(publications.value).some(item => item.status === 'publishing'))) {
      publicationTimer = setTimeout(refreshPublications, 3000);
    }
  }
}

async function openPublish() {
  publishVisible.value = true;
  if (publishChecking.value || publishLoading.value) return;
  publishChecking.value = true;
  publishPreviewError.value = '';
  publishJob.value = null;
  publishNodes.value = [];
  publishUnavailable.value = [];
  try {
    // A publication started earlier keeps running on the panel; show it again.
    const current = await operationJobsAPI.current('node_publish');
    if (!mounted) return;
    if (operationActive(current)) {
      publishChecking.value = false;
      await followPublishJob(current!);
      return;
    }
    const preview = await deploymentAPI.nodePublishPreview();
    if (mounted) {
      publishNodes.value = preview.items.map(item => ({ ...item, checked: true }));
      publishUnavailable.value = preview.unavailable;
    }
  } catch (e) {
    if (mounted) publishPreviewError.value = (e as Error).message;
  } finally {
    publishChecking.value = false;
  }
}

// publishStepText names a node's outcome; a node's own result code reads
// like the configuration history does.
function publishStepText(step: OperationStep): string {
  if (step.revision && step.resultCode && step.status !== 'success') return `配置 #${step.revision}：${revisionResult(step.resultCode)}`;
  return operationStepText(step);
}

// The panel publishes one node at a time in the background. Closing the dialog
// or the page only stops following; reopening shows the same job.
async function runPublish() {
  if (publishLoading.value) return;
  const selected = publishNodes.value.filter(item => item.checked);
  if (!selected.length) {
    showToast('请至少选择一个节点', 'error');
    return;
  }
  publishLoading.value = true;
  try {
    const job = await operationJobsAPI.nodePublish(selected.map(item => item.id), '发布节点策略');
    publishNodes.value = [];
    publishUnavailable.value = [];
    await followPublishJob(job);
  } catch (e) {
    if (e instanceof APIError && e.code === 'operation_job_active') {
      showToast('另一次发布仍在进行，已显示它的进度', 'error');
      const current = await operationJobsAPI.current('node_publish').catch(() => undefined);
      if (current && mounted) await followPublishJob(current);
    } else {
      showToast((e as Error).message, 'error');
    }
  } finally {
    publishLoading.value = false;
    if (mounted) void refreshPublications();
  }
}

async function followPublishJob(job: OperationJob) {
  publishLoading.value = true;
  void refreshPublications();
  try {
    const finished = await followOperationJob(job, current => { publishJob.value = current; }, () => mounted && publishVisible.value);
    if (finished) summarizePublishJob(finished);
  } catch (e) {
    if (mounted) showToast(`无法读取发布进度：${(e as Error).message}`, 'error');
  } finally {
    publishLoading.value = false;
    if (mounted) void refreshPublications();
  }
}

function summarizePublishJob(job: OperationJob) {
  const total = job.steps.length;
  const succeeded = job.steps.filter(step => step.status === 'success').length;
  const unchanged = job.steps.filter(step => step.status === 'unchanged').length;
  const remaining = job.steps.filter(step => step.status === 'not_submitted').length;
  if (job.status === 'paused') {
    showToast(remaining ? `发布已暂停，后续 ${remaining} 个节点未提交。请先确认当前发布结果` : '发布结果未确认，请查看配置记录', 'error');
  } else if (job.status === 'canceled') {
    showToast(`已停止，已确认生效 ${succeeded} 个节点`, 'error');
  } else if (unchanged === total) {
    showToast('没有待发布的更改');
  } else {
    const summary = unchanged ? `，${unchanged} 个节点无变化` : '';
    showToast(`已确认生效 ${succeeded} 个节点${summary}`, succeeded + unchanged === total ? 'success' : 'error');
  }
}

async function resumePublish(skipCurrent: boolean) {
  const job = publishJob.value;
  if (!job || publishActing.value) return;
  publishActing.value = true;
  try {
    const resumed = await operationJobsAPI.resume(job.id, skipCurrent);
    publishActing.value = false;
    await followPublishJob(resumed);
  } catch (e) {
    showToast((e as Error).message, 'error');
  } finally {
    publishActing.value = false;
  }
}

async function cancelPublish() {
  const job = publishJob.value;
  if (!job || publishActing.value) return;
  publishActing.value = true;
  try {
    publishJob.value = await operationJobsAPI.cancel(job.id);
  } catch (e) {
    showToast((e as Error).message, 'error');
  } finally {
    publishActing.value = false;
  }
}

onMounted(() => {
  window.addEventListener('proxy-deployment-status', refreshPublications);
  window.addEventListener('proxy-node-runtime-open', refreshPublications);
  void instantLoad(load);
});
onUnmounted(() => {
  mounted = false;
  clearTimeout(publicationTimer);
  window.removeEventListener('proxy-deployment-status', refreshPublications);
  window.removeEventListener('proxy-node-runtime-open', refreshPublications);
});
</script>
