<template>
  <div class="space-y-6">
    <ConfirmDialog :model-value="!!retryTarget" @update:model-value="v => { if (!v) retryTarget = null; }" title="重新尝试完整升级" :message="retryTarget ? `确认重新为「${nodeName(retryTarget.nodeId)}」运行终端升级流程？上次失败记录和输出会保留。` : ''" @confirm="retryAgent" />
    <AppDialog :model-value="!!detailTarget" @update:model-value="v => { if (!v) detailTarget = null; }" title="Agent 完整升级详情" :show-confirm="false" max-width="xl">
      <AgentSystemUpdateDetails v-if="activeDetail" :key="activeDetail.taskId + activeDetail.attemptId" :task-id="activeDetail.taskId" :attempt-id="activeDetail.attemptId" :phase="activeDetail.phase" :dispatch-error="activeDetail.dispatchError" :result="activeDetail.result" />
    </AppDialog>
    <ConfirmDialog v-model="clearConfirm" title="清除核心更新任务" message="确认清除此任务？清除不会卸载核心，也不能代替节点结果确认。" @confirm="confirmClear" />
    <ConfirmDialog :model-value="!!recoveryTarget" @update:model-value="v => { if (!v) recoveryTarget = null; }" title="恢复 Agent 更新任务" :message="recoveryTarget ? '确认对服务器「' + nodeName(recoveryTarget.nodeId) + '」的原任务发起恢复？请先核对尝试记录与节点日志；运行中任务的结果尚未确认。' : ''" @confirm="recoverAgent" />
    <AppDialog :model-value="!!attemptTaskId" @update:model-value="v => { if (!v) attemptTaskId = ''; }" title="Agent 更新尝试记录" :show-confirm="false">
      <ErrorState v-if="attemptError" :message="attemptError" @retry="loadAttempts" />
      <LoadingSkeleton v-else-if="attemptLoading" variant="table" :rows="3" :columns="3" />
      <DataTable v-else-if="attempts.length"><template #header><th>次数 / 操作</th><th>状态</th><th>结果</th></template><template #body><tr v-for="a in attempts" :key="a.commandId" :class="attemptMode === 'system' ? 'row-link' : ''" :tabindex="attemptMode === 'system' ? 0 : undefined" @click="openAttempt(a)" @keydown.enter="openAttempt(a)"><td>第 {{ a.generation }} 次 · {{ updateOperationLabel(a.operation) }}{{ a.current ? '（当前）' : '' }}</td><td>{{ mapStatusMeta(a.status, 'agent').label }}</td><td><template v-if="attemptMode === 'system'"><p class="whitespace-pre-wrap break-words">{{ a.systemResult?.error || a.dispatchError || updatePhaseLabel(a.phase) || '—' }}</p></template><template v-else>{{ updateResultLabel(a.result?.code) }}</template></td></tr></template></DataTable>
      <EmptyState v-else title="暂无尝试记录" />
      <Pagination :total="attemptTotal" :current-page="attemptPage" :page-size="20" @update:page="changeAttemptPage" />
    </AppDialog>
    <PageHeader
      title="任务记录"
      parent="系统管理"
    >
      <template #actions>
        <button
          type="button"
          class="ios-btn-secondary inline-flex items-center gap-1.5"
          :disabled="loading"
          @click="loadAll()"
        >
          <svg
            v-if="loading"
            class="w-3.5 h-3.5 animate-spin"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
          >
            <circle cx="12" cy="12" r="10" stroke-width="4" class="opacity-25" />
            <path d="M4 12a8 8 0 018-8" stroke-width="4" class="opacity-75" />
          </svg>
          <svg
            v-else
            class="w-3.5 h-3.5"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="2"
          >
            <path
              d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"
              stroke-linecap="round"
              stroke-linejoin="round"
            />
          </svg>
          <span>刷新记录</span>
        </button>
      </template>
    </PageHeader>

    <div class="flex flex-wrap items-center gap-3">
      <select v-model="filterType" aria-label="任务类型" class="form-input-base !w-36 cursor-pointer">
        <option value="all">全部类型</option>
        <option value="agent">Agent</option>
        <option v-for="(label, component) in componentLabels" :key="component" :value="component">{{ label }}</option>
      </select>
      <select v-model="filterStatus" aria-label="任务状态" class="form-input-base !w-36 cursor-pointer">
        <option value="all">全部状态</option>
        <option value="running">执行中</option>
        <option value="unconfirmed">结果待确认</option>
        <option value="queued">等待节点</option>
        <option value="success">升级成功</option>
        <option value="rolled_back">已回退 / 恢复</option>
        <option value="failed">拒绝 / 失败</option>
        <option value="superseded">已由重装接替</option>
      </select>
      <div class="relative flex-1 min-w-[200px] max-w-md">
        <svg class="w-4 h-4 text-ios-tertiary absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
        </svg>
        <input v-model.trim="searchKeyword" type="text" placeholder="搜索服务器名称或版本…" class="ios-search-input" />
      </div>
    </div>

    <ErrorState v-if="error" :message="error" @retry="loadAll" />
    <LoadingSkeleton v-if="!display.ready && !error" variant="table" :rows="8" :columns="6" row-class="h-[4.125rem]" />
    <EmptyState
      v-else-if="display.ready && !allTasks.length"
      title="暂无任务记录"
      :description="filtering ? '没有匹配当前筛选条件的任务记录。' : '当前尚无 Agent 或代理核心的升级执行历史。'"
    />
    <DataTable v-else-if="display.ready" min-width="min-w-[860px]">
      <template #header>
        <th>任务</th>
        <th>服务器</th>
        <th>状态</th>
        <th class="w-full">结果</th>
        <th>更新时间</th>
        <th class="text-right">操作</th>
      </template>
      <template #body>
        <tr v-for="task in allTasks" :key="task.id">
          <td class="whitespace-nowrap">
            <p class="text-sm text-ios-label">{{ task.typeLabel }}</p>
            <p class="mt-0.5 text-xs font-mono text-ios-tertiary">{{ task.versionLabel }}</p>
          </td>
          <td class="whitespace-nowrap">
            <router-link :to="`/nodes/${task.nodeId}`" class="block max-w-[11rem] truncate font-medium text-ios-blue hover:underline" :title="task.nodeName">{{ task.nodeName }}</router-link>
            <p class="mt-0.5 text-xs text-ios-tertiary">配置版本 #{{ task.revision || '—' }}</p>
          </td>
          <td class="whitespace-nowrap"><StatusBadge :status="task.statusTone" :label="task.statusLabel" /></td>
          <td class="min-w-[11rem] text-xs leading-relaxed">
            <p v-if="task.resultLabel" class="line-clamp-3 break-words text-ios-label" :title="task.resultLabel">{{ task.resultLabel }}</p>
            <p v-if="task.installedVersion" class="text-ios-secondary">已装 <span class="font-mono">{{ task.installedVersion }}</span></p>
            <p v-if="task.resultGuidance" class="text-ios-secondary">{{ task.resultGuidance }}</p>
          </td>
          <td class="whitespace-nowrap text-xs tabular-nums text-ios-tertiary" :title="formatTime(task.updatedAt)">
            <p v-for="part in formatTime(task.updatedAt).split(' ')" :key="part">{{ part }}</p>
          </td>
          <td class="whitespace-nowrap text-right text-xs">
            <div v-if="isOwner" class="inline-flex justify-end gap-3">
              <button v-if="task.mode === 'system' && task.source === 'agent'" type="button" class="py-1 text-ios-blue hover:underline" title="查看执行阶段和完整输出" @click="openSystemDetail(task.id)">详情</button>
              <button v-if="task.source === 'agent'" type="button" class="py-1 text-ios-blue hover:underline" title="查看每次尝试的结果" @click="openAttempts(task.id, task.mode)">尝试记录</button>
              <button v-if="task.mode === 'system' && task.status === 'failed'" type="button" class="py-1 text-ios-blue hover:underline disabled:opacity-40" :disabled="!!busyId" @click="prepareRetry(task.id)">重试</button>
              <button v-if="task.source === 'agent' && task.mode !== 'system' && ['running', 'failed_closed'].includes(task.status)" type="button" class="py-1 text-ios-blue hover:underline disabled:opacity-40" :disabled="!!busyId" @click="prepareRecovery(task.id)">恢复</button>
              <button v-if="task.canClear" type="button" class="py-1 text-ios-secondary hover:text-ios-red disabled:opacity-40" :disabled="busyId === task.id" @click="requestClear(task.id)">{{ busyId === task.id ? '清理中…' : '清除' }}</button>
            </div>
          </td>
        </tr>
      </template>
      <template #footer>
        <Pagination :total="total" :current-page="currentPage" :page-size="pageSize" @update:page="currentPage = $event" />
      </template>
    </DataTable>
  </div>
</template>

<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { retainedQuery } from '../../../app/retainedQuery';
import { request, type Page } from '../../../app/apiClient';
import { ref, computed, onMounted, onUnmounted, watch } from 'vue';
import PageHeader from '../../../components/PageHeader.vue';
import DataTable from '../../../components/DataTable.vue';
import StatusBadge from '../../../components/StatusBadge.vue';
import Pagination from '../../../components/Pagination.vue';
import LoadingSkeleton from '../../../components/LoadingSkeleton.vue';
import EmptyState from '../../../components/EmptyState.vue';
import ConfirmDialog from '../../../components/ConfirmDialog.vue';
import AppDialog from '../../../components/AppDialog.vue';
import ErrorState from '../../../components/ErrorState.vue';
import { formatTime, isOwner } from '../../../app/auth';
import { showToast } from '../../../app/api';
import { throttleTrailing } from '../../../app/nodeStatusEvents';
import { agentUpdatesAPI, type AgentUpdateAttempt, type AgentUpdateTask, type AgentSystemUpdateResult } from '../agentUpdatesApi';
import AgentSystemUpdateDetails from '../components/AgentSystemUpdateDetails.vue';
import { coreUpdatesAPI } from '../coreUpdatesApi';
import { updateOperationLabel, updatePhaseLabel, updateResultLabel, updateResultGuidance } from '../updateResultText';


interface UnifiedTask {
  id: string;
  source: 'agent' | 'core';
  typeLabel: string;
  versionLabel: string;
  nodeId: string;
  nodeName: string;
  revision: number;
  status: string;
  statusLabel: string;
  statusTone: 'green' | 'yellow' | 'red' | 'gray' | 'blue';
  resultLabel: string;
  resultGuidance: string;
  installedVersion?: string;
  updatedAt: string;
  canClear: boolean;
  mode?: 'system' | 'worker';
}

const loading = ref(false);
const error = ref('');
const busyId = ref('');
interface TaskRecord {
  id: string; source: 'agent' | 'core'; component: string; nodeId: string; nodeName: string;
  revision: number; targetVersion: string; status: string; updatedAt: string;
  result?: AgentUpdateTask['result']; recovery?: AgentUpdateTask;
  mode?: 'system' | 'worker'; phase?: string; dispatchError?: string; systemResult?: AgentSystemUpdateResult; systemUpdate?: AgentUpdateTask;
}
const records = ref<TaskRecord[]>([]);
const total = ref(0);

const componentLabels: Record<string, string> = { xray: 'Xray', 'sing-box': 'sing-box', gost: 'GOST', nginx: 'Nginx' };
const filterType = ref('all');
const filterStatus = ref<'all' | 'running' | 'unconfirmed' | 'queued' | 'success' | 'rolled_back' | 'failed' | 'superseded'>('all');
const searchKeyword = ref('');
const filtering = computed(() => filterType.value !== 'all' || filterStatus.value !== 'all' || !!searchKeyword.value);

const currentPage = ref(1);
const pageSize = 20;

const clearConfirm = ref(false), clearTargetId = ref('');
const recoveryTarget = ref<AgentUpdateTask | null>(null);
const retryTarget = ref<AgentUpdateTask | null>(null);
const detailTarget = ref<{ taskId: string; attemptId: string; phase?: string; dispatchError?: string; result?: AgentSystemUpdateResult } | null>(null);
const activeDetail = computed(() => {
  const selected = detailTarget.value;
  if (!selected) return null;
  const task = records.value.find(t => t.id === selected.taskId);
  return task?.systemUpdate?.commandId === selected.attemptId ? { ...selected, phase: task.phase, dispatchError: task.dispatchError, result: task.systemResult } : selected;
});
const attemptMode = ref<'system' | 'worker'>('worker');
const attemptTaskId = ref(''), attemptPage = ref(1), attemptTotal = ref(0), attemptError = ref(''), attemptLoading = ref(false);
const attempts = ref<AgentUpdateAttempt[]>([]);
let attemptGeneration = 0;
function requestClear(id: string) { if (isOwner.value) { clearTargetId.value = id; clearConfirm.value = true; } }
function confirmClear() { void clearCoreTask(clearTargetId.value); }
function prepareRecovery(id: string) { recoveryTarget.value = records.value.find(t => t.id === id)?.recovery || null; }
async function recoverAgent() {
  const target = recoveryTarget.value; recoveryTarget.value = null;
  if (!target || !isOwner.value || busyId.value) return;
  busyId.value = target.id;
  try { await agentUpdatesAPI.recover(target); showToast('恢复请求已受理，等待 Agent 确认'); await loadAll(); }
  catch (e) { showToast((e as Error).message, 'error'); }
  finally { busyId.value = ''; }
}
function prepareRetry(id: string) { retryTarget.value = records.value.find(t => t.id === id)?.systemUpdate || null; }
async function retryAgent() {
  const target = retryTarget.value; retryTarget.value = null;
  if (!target || !isOwner.value || busyId.value) return;
  busyId.value = target.id;
  try { await agentUpdatesAPI.retry(target); showToast('已创建新的完整升级尝试'); await loadAll(); }
  catch (e) { showToast((e as Error).message, 'error'); }
  finally { busyId.value = ''; }
}
function showSystemDetail(taskId: string, attemptId: string, phase?: string, result?: AgentSystemUpdateResult, dispatchError?: string) { detailTarget.value = { taskId, attemptId, phase, result, dispatchError }; }
function openAttempt(a: (typeof attempts.value)[number]) {
  if (attemptMode.value === 'system') showSystemDetail(attemptTaskId.value, a.commandId, a.phase, a.systemResult, a.dispatchError);
}
function openSystemDetail(id: string) {
  const task = records.value.find(t => t.id === id);
  if (task?.systemUpdate) showSystemDetail(id, task.systemUpdate.commandId, task.phase, task.systemResult, task.dispatchError);
}
function openAttempts(id: string, mode?: 'system' | 'worker') { attemptMode.value = mode || 'worker'; attemptTaskId.value = id; attemptPage.value = 1; void loadAttempts(); }
function changeAttemptPage(page: number) { attemptPage.value = page; void loadAttempts(); }
async function loadAttempts() {
  const token = ++attemptGeneration;
  attemptLoading.value = true; attemptError.value = '';
  try {
    const result = await agentUpdatesAPI.attempts(attemptTaskId.value, attemptPage.value);
    if (token === attemptGeneration) { attempts.value = result.items; attemptTotal.value = result.total; }
  } catch (e) { if (token === attemptGeneration) attemptError.value = (e as Error).message; }
  finally { if (token === attemptGeneration) attemptLoading.value = false; }
}
let generation = 0;

function nodeName(id: string): string {
  return records.value.find(task => task.nodeId === id)?.nodeName || id;
}

function mapStatusMeta(status: string, source: 'agent' | 'core'): {
  label: string;
  tone: 'green' | 'yellow' | 'red' | 'gray' | 'blue';
} {
  switch (status) {
    case 'success':
      return { label: '升级成功', tone: 'green' };
    case 'running':
      return { label: '下发中，待确认', tone: 'blue' };
    case 'unconfirmed':
      return { label: '结果待确认', tone: 'yellow' };
    case 'failed':
      return { label: '升级失败', tone: 'red' };
    case 'queued':
      return { label: '等待节点', tone: 'yellow' };
    case 'rolled_back':
      return { label: source === 'agent' ? '已恢复原 Agent' : '已回退上一核心', tone: 'yellow' };
    case 'rejected':
      return { label: '节点拒绝', tone: 'red' };
    case 'failed_closed':
      return { label: '未确认已关闭', tone: 'red' };
    case 'cleared':
      return { label: '已清除', tone: 'gray' };
    case 'superseded':
      return { label: '已由重装接替', tone: 'gray' };
    default:
      return { label: status, tone: 'gray' };
  }
}

const display = retainedQuery(() => { records.value = []; total.value = 0; }, {
  name: 'tasks', read: () => ({ rows: records.value, count: total.value }), show: saved => { records.value = saved.rows; total.value = saved.count; }
});
function beginQuery() { display.begin(currentPage.value, filterType.value, filterStatus.value, searchKeyword.value); }
let refreshing = false, disposed = false;
let refreshAgain = false;
async function loadAll(silent = false) {
  if (disposed) return;
  beginQuery();
  if (refreshing) { refreshAgain = true; return; }
  refreshing = true;
  const cur = ++generation;
  if (!silent) loading.value = true;
  error.value = '';

  try {
    const params = new URLSearchParams({ page: String(currentPage.value), pageSize: String(pageSize), type: filterType.value, status: filterStatus.value, keyword: searchKeyword.value });
    const result = await request<Page<TaskRecord>>('/task-records?' + params);
    if (cur !== generation) return;
    total.value = result.total;
    const lastPage = Math.max(1, Math.ceil(result.total / pageSize));
    if (currentPage.value > lastPage) { currentPage.value = lastPage; return; }
    display.ready = true; records.value = result.items;
  } catch (e) {
    if (cur === generation) {
      display.reject(e);
      error.value = (e as Error).message || '读取任务记录失败';
    }
  } finally {
    refreshing = false;
    if (cur === generation) {
      loading.value = false;
    }
    if (refreshAgain && !document.hidden) { refreshAgain = false; void loadAll(); }
  }
}

function systemResultLabel(t: TaskRecord): string {
  const failure = t.systemResult?.error || t.dispatchError;
  if (failure || !t.phase) return failure || '';
  return `${['failed', 'superseded'].includes(t.status) ? '停在' : '当前步骤'}：${updatePhaseLabel(t.phase)}`;
}
const allTasks = computed<UnifiedTask[]>(() => records.value.map(t => {
  const meta = mapStatusMeta(t.status, t.source), system = t.mode === 'system';
  const installedVersion = system ? t.systemResult?.installedVersion.version : t.result?.installed_version;
  const label = componentLabels[t.component] || t.component;
  return { ...t, installedVersion, statusLabel: meta.label, statusTone: meta.tone,
    typeLabel: t.source === 'agent' ? (system ? 'Agent 完整升级' : 'Agent 探针') : label,
    // The panel prefixes core versions with the component, which the type already names.
    versionLabel: t.source === 'core' && t.targetVersion.startsWith(t.component + ' ') ? t.targetVersion.slice(t.component.length + 1) : t.targetVersion,
    // The status and the installed version already tell a success.
    resultLabel: t.status === 'success' && installedVersion ? '' : system ? systemResultLabel(t) : updateResultLabel(t.result?.code),
    resultGuidance: t.status === 'superseded' ? '旧更新记录已保留，不再下发给重装后的 Agent；此状态不代表远端更新已取消。' : system ? [t.systemResult?.serviceError, t.systemResult?.logError, t.systemResult?.persistenceError].filter(Boolean).join('；') : updateResultGuidance(t.result?.code),
    canClear: t.source === 'core' && !['cleared', 'superseded'].includes(t.status) };
}));
let filterTimer: ReturnType<typeof setTimeout> | undefined;
watch([filterType, filterStatus, searchKeyword], () => {
  generation++; beginQuery(); error.value = '';
  clearTimeout(filterTimer);
  filterTimer = setTimeout(() => { if (currentPage.value !== 1) currentPage.value = 1; else void loadAll(); }, 250);
});
watch(currentPage, () => { generation++; void loadAll(); });

async function clearCoreTask(id: string) {
  if (busyId.value || !isOwner.value) return;
  busyId.value = id;
  try {
    await coreUpdatesAPI.clear(id);
    showToast('任务记录已清除');
    await loadAll();
  } catch (e) {
    showToast((e as Error).message, 'error');
  } finally {
    busyId.value = '';
  }
}

const reloadOnNodeStatus = throttleTrailing(() => { if (!document.hidden) void loadAll(true); }, 5000);
function visibilityChanged() { if (!document.hidden) reloadOnNodeStatus(); }
onMounted(() => {
  void instantLoad(loadAll);
  window.addEventListener('proxy-node-status', reloadOnNodeStatus);
  document.addEventListener('visibilitychange', visibilityChanged);
});

onUnmounted(() => {
  disposed = true;
  generation++; attemptGeneration++;
  clearTimeout(filterTimer);
  reloadOnNodeStatus.cancel();
  window.removeEventListener('proxy-node-status', reloadOnNodeStatus);
  document.removeEventListener('visibilitychange', visibilityChanged);
});
</script>
