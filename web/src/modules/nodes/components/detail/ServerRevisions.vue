<template>
  <section class="panel-card p-5">
    <div class="flex flex-wrap items-center gap-x-4 gap-y-3 min-h-9">
      <h2 class="text-base font-semibold text-ios-label">配置版本</h2>
      <p class="text-sm text-ios-secondary">
        <template v-if="strip.running">运行中 #{{ strip.running }}</template>
        <template v-if="strip.state === 'latest'">，已是最新</template>
        <span v-else-if="strip.state === 'unapplied'" class="text-ios-orange">，最新 #{{ strip.latest }} 未应用</span>
        <template v-if="applied && applied !== strip.running">，最近成功应用 #{{ applied }}</template>
      </p>
      <div v-if="isOwner" class="flex items-center justify-between gap-3 w-full sm:w-auto sm:ml-auto">
        <div class="ios-segmented-container inline-flex">
          <button v-for="option in filters" :key="option.key" type="button" class="ios-segmented-item" :class="filter === option.key ? 'active' : ''" :aria-pressed="filter === option.key" @click="filter = option.key; filterChosen = true">{{ option.label }}</button>
        </div>
        <button v-if="!node.deletedAt" type="button" class="ios-btn-primary" :disabled="busy" @click="publishCurrent">发布配置</button>
      </div>
    </div>
    <p v-if="!isOwner" class="mt-3 text-sm text-ios-secondary">当前权限无法读取配置版本及差异，请联系 Owner。</p>
    <p v-if="error" role="alert" class="mt-3 text-sm text-ios-red">{{ error }}</p>

    <template v-if="isOwner">
      <LoadingSkeleton v-if="pageLoading" variant="timeline" :rows="8" card-class="mt-3.5" />
      <template v-else-if="visible.length">
        <div v-for="month in months" :key="month.label" class="mt-3.5">
          <h3 class="text-[13px] leading-5 font-semibold text-ios-secondary">{{ month.label }}</h3>
          <ol class="mt-1.5 ml-1.5 border-l-2 border-black/[0.08]">
            <!-- The whole row opens the diff; the 差异 button is the keyboard way in. -->
            <li v-for="{ rev, day } in month.items" :key="rev.id" class="relative grid grid-cols-[minmax(0,1fr)_auto] sm:grid-cols-[6rem_minmax(0,1fr)_auto] gap-x-4 pl-6 pr-2 py-2 rounded-r-xl cursor-pointer hover:bg-black/[0.02]" @click="rowClick($event, rev)">
              <span aria-hidden="true" class="absolute -left-[7px] top-3 sm:top-3.5 w-3 h-3 rounded-full border-2" :class="rev.id === strip.running ? 'bg-emerald-500 border-emerald-500' : isAutoRevision(rev) ? 'bg-white border-[#8E8E93]' : 'bg-ios-blue border-ios-blue'"></span>
              <time :datetime="rev.createdAt" :title="formatTime(rev.createdAt)" class="text-[13px] leading-5 sm:leading-6 text-ios-secondary tabular-nums whitespace-nowrap">{{ day }}</time>
              <div class="min-w-0 col-span-2 row-start-2 sm:col-span-1 sm:row-start-1 sm:col-start-2">
                <p class="text-sm leading-6 text-ios-label break-words">
                  <span class="font-semibold tabular-nums mr-3">#{{ rev.id }}</span><span :title="rev.summary">{{ revisionTitle(rev.summary) }}</span>
                  <StatusBadge v-if="rev.id === strip.running" status="running" label="运行中" class="ml-2 align-top" />
                  <template v-if="rev.status !== 'success'">
                    <!-- Only a version newer than the running one still needs someone to act. -->
                    <StatusBadge v-if="rev.id > (strip.running || 0)" :status="rev.status === 'rolled_back' ? 'rollback' : rev.status" :label="outcome(rev)" class="ml-2 align-top" />
                    <span v-else class="ml-2 text-xs text-ios-secondary">{{ outcome(rev) }}</span>
                  </template>
                </p>
                <p class="mt-0.5 min-h-5 text-[13px] leading-5 text-ios-secondary break-words">
                  <template v-if="brief(rev)">{{ brief(rev) }}</template>
                  <template v-else-if="briefErrors.has(briefKey(rev))">改动读取失败：{{ briefErrors.get(briefKey(rev)) }} <button type="button" class="text-ios-blue hover:underline" @click="retryBrief(rev)">重试</button></template>
                  <span v-else aria-hidden="true" class="inline-block align-middle h-2.5 w-40 max-w-full rounded-full bg-black/[0.04] animate-pulse"></span>
                </p>
                <details v-if="rev.failureReason" class="text-[13px] leading-5 text-ios-red">
                  <summary class="cursor-pointer w-fit">查看失败原因</summary>
                  <p class="mt-1 whitespace-pre-line break-words">{{ rev.failureReason }}</p>
                </details>
              </div>
              <div class="flex items-start justify-end gap-4 text-[13px] leading-5 sm:leading-6 whitespace-nowrap">
                <button v-if="!node.deletedAt && rev.status === 'draft'" type="button" class="text-ios-blue hover:underline disabled:opacity-40" :disabled="busy" @click="confirm('deploy', rev.id)">发布</button>
                <button v-if="!node.deletedAt && rev.status === 'success' && rev.id !== applied" type="button" class="text-ios-blue hover:underline disabled:opacity-40" :disabled="busy" @click="confirm('rollback', rev.id)">回滚</button>
                <button type="button" class="text-ios-blue hover:underline" @click="openDiff(rev)">差异</button>
              </div>
            </li>
          </ol>
        </div>
      </template>
      <p v-else-if="initialized" class="mt-3.5 text-sm text-ios-secondary">{{ items.length ? `本页没有${filter === 'auto' ? '自动下发' : '手动发布'}的版本。` : '还没有配置版本。' }}</p>
      <div v-if="!pageLoading && visible.length" class="mt-4 flex flex-wrap gap-x-4 gap-y-1 text-xs text-ios-secondary">
        <span class="inline-flex items-center gap-1.5"><span class="w-2.5 h-2.5 rounded-full bg-ios-blue"></span>手动发布或恢复</span>
        <span class="inline-flex items-center gap-1.5"><span class="w-2.5 h-2.5 rounded-full border-2 border-[#8E8E93]"></span>自动下发</span>
      </div>
      <Pagination v-if="total > pageSize" class="mt-4" :total="total" :page-size="pageSize" :current-page="page" @update:page="loadPage" />
    </template>

    <ConfirmDialog v-model="confirmOpen" :title="action === 'rollback' ? '回滚配置版本' : '发布配置'" :is-danger="action === 'rollback'" :message="action === 'current' ? '按当前已保存的节点、出站、出口组、代理链、分流规则与用户数据生成新版本并发布，服务器确认后生效。' : `确认将服务器 ${node.name} ${action === 'rollback' ? '回滚到' : '发布'}配置 #${target}？`" @confirm="execute" />
    <AppDialog v-model="diffOpen" :title="`配置 #${diffTarget?.id ?? ''} 的差异`" max-width="3xl" @close="clearDiff">
      <div v-if="diffTarget && strip.running && diffTarget.id !== strip.running" class="ios-segmented-container inline-flex mb-4">
        <button v-for="option in diffModes" :key="option.key" type="button" class="ios-segmented-item" :class="diffMode === option.key ? 'active' : ''" :aria-pressed="diffMode === option.key" @click="diffMode = option.key; loadDiff()">{{ option.label }}</button>
      </div>
      <LoadingSkeleton v-if="diffLoading" :rows="6" />
      <ErrorState v-else-if="diffError" :message="diffError" @retry="loadDiff" />
      <ConfigDiffViewer v-else-if="diff" :diff="diff" />
    </AppDialog>
  </section>
</template>
<script setup lang="ts">
import { computed, ref, shallowReactive, watch, onUnmounted } from 'vue';
import type { NodeView } from '../../api';
import { deploymentAPI, type Revision, type RevisionDiff } from '../../../system/deploymentApi';
import { changeBrief, isAutoRevision, revisionTitle } from '../../../system/revisionText';
import { isOwner, formatTime } from '../../../../app/auth';
import { formatMinuteParts } from '../../../../app/time';
import { showToast } from '../../../../app/api';
import Pagination from '../../../../components/Pagination.vue';
import StatusBadge from '../../../../components/StatusBadge.vue';
import { defaultRevisionFilter, filterRevisions, revisionStrip, revisionResult, type RevisionFilter } from './serverDetailModel';
import ConfirmDialog from '../../../../components/ConfirmDialog.vue';
import AppDialog from '../../../../components/AppDialog.vue';
import ConfigDiffViewer from '../../../../components/ConfigDiffViewer.vue';
import LoadingSkeleton from '../../../../components/LoadingSkeleton.vue';
import ErrorState from '../../../../components/ErrorState.vue';
import { sessionDiffs } from './sessionDiffs';
const props = defineProps<{ node: NodeView; latestRevision?: number; refresh: number; active: boolean }>();
const emit = defineEmits<{ changed: []; published: [] }>();
const pageSize = 20;
const items = ref<Revision[]>([]), page = ref(1), total = ref(0), pageLoading = ref(false);
// The version just before this page's last one, so that one can be compared too; 0 when there is none.
const olderRevision = ref(0);
const filter = ref<RevisionFilter>('all'), filterChosen = ref(false), initialized = ref(false);
const filters: { key: RevisionFilter; label: string }[] = [{ key: 'all', label: '全部' }, { key: 'manual', label: '手动' }, { key: 'auto', label: '自动' }];
const visible = computed(() => filterRevisions(items.value, filter.value));
// The page only reads the newest version on 概况, so this list's own first page counts too.
const newest = ref(0);
const strip = computed(() => revisionStrip(props.node.heartbeat?.current_revision, Math.max(newest.value, props.latestRevision || 0)));
const applied = computed(() => props.node.heartbeat?.successful_revision);
const months = computed(() => {
  const groups: { label: string; items: { rev: Revision; day: string }[] }[] = [];
  for (const rev of visible.value) {
    const { date, time } = formatMinuteParts(rev.createdAt);
    const [year, month, day] = date.split('/');
    const label = date ? `${year} 年 ${Number(month)} 月` : '时间未知';
    if (groups[groups.length - 1]?.label !== label) groups.push({ label, items: [] });
    groups[groups.length - 1].items.push({ rev, day: date ? `${Number(day)} 日 ${time}` : '—' });
  }
  return groups;
});
let pageGeneration = 0;
async function loadPage(next = page.value) {
  if (!isOwner.value || !props.active) return;
  const current = ++pageGeneration; pageLoading.value = !initialized.value || next !== page.value; error.value = '';
  try {
    const [result, older] = await Promise.all([deploymentAPI.nodeRevisions(props.node.id, next, pageSize), deploymentAPI.nodeRevisions(props.node.id, next * pageSize + 1, 1)]);
    if (current !== pageGeneration) return;
    items.value = result.items; page.value = result.page; total.value = result.total; olderRevision.value = older.items[0]?.id ?? 0;
    if (result.page === 1) newest.value = result.items[0]?.id ?? 0;
    if (!initialized.value && !filterChosen.value) filter.value = defaultRevisionFilter(result.items);
    initialized.value = true;
  }
  catch (e) { if (current === pageGeneration) error.value = (e as Error).message; }
  finally { if (current === pageGeneration) pageLoading.value = false; }
}

// What each version changed against the one before it. Saved versions never
// change, so a comparison is read once per session; a few at a time, newest first.
const previousDiffs = sessionDiffs(), briefErrors = shallowReactive(new Map<string, string>());
const reading = new Set<string>();
let disposed = false;
function previousOf(rev: Revision) { const index = items.value.findIndex(item => item.id === rev.id); return items.value[index + 1]?.id ?? olderRevision.value; }
function briefKey(rev: Revision) { return `${rev.id}/${previousOf(rev)}`; }
function brief(rev: Revision) {
  if (!previousOf(rev)) return '首个版本';
  const found = previousDiffs.get(briefKey(rev));
  return found && changeBrief(found.changes);
}
function readBriefs() {
  while (!disposed && props.active && reading.size < 4) {
    const rev = visible.value.find(item => previousOf(item) && ![previousDiffs, briefErrors, reading].some(known => known.has(briefKey(item))));
    if (!rev) return;
    const key = briefKey(rev);
    reading.add(key);
    deploymentAPI.diff(rev.id, previousOf(rev))
      .then(result => { previousDiffs.set(key, result); }, e => { briefErrors.set(key, (e as Error).message); })
      .finally(() => { reading.delete(key); readBriefs(); });
  }
}
function retryBrief(rev: Revision) { briefErrors.delete(briefKey(rev)); readBriefs(); }

const confirmOpen = ref(false), busy = ref(false), error = ref(''), action = ref<'current' | 'deploy' | 'rollback'>('current'), target = ref(0);
const statusLabels: Record<string, string> = { draft: '草稿', pending: '待服务器确认', failed: '失败', rollback: '已回滚', rolled_back: '已回滚' };
function outcome(rev: Revision) {
  const label = statusLabels[rev.status] || rev.status;
  return rev.resultCode && rev.resultCode !== 'success' ? `${label}：${revisionResult(rev.resultCode)}` : label;
}
function confirm(kind: typeof action.value, revision = 0) { if (!isOwner.value || busy.value) return; action.value = kind; target.value = revision; confirmOpen.value = true; }
function publishCurrent() { confirm('current'); }
async function execute() {
  if (!isOwner.value || busy.value) return;
  busy.value = true; error.value = '';
  try {
    if (action.value === 'current') await deploymentAPI.publishNode(props.node.id, '手动发布当前配置');
    else if (action.value === 'rollback') await deploymentAPI.rollbackNode(props.node.id, target.value);
    else await deploymentAPI.deployRevision(target.value);
    showToast('请求已提交，等待服务器确认'); emit('published'); emit('changed'); void loadPage(1);
  } catch (e) { error.value = (e as Error).message; showToast(error.value, 'error'); emit('changed'); }
  finally { busy.value = false; }
}

type DiffMode = 'previous' | 'running';
const diffOpen = ref(false), diffLoading = ref(false), diffError = ref(''), diff = ref<RevisionDiff | null>(null), diffTarget = ref<Revision | null>(null), diffMode = ref<DiffMode>('previous');
const diffModes = computed<{ key: DiffMode; label: string }[]>(() => [{ key: 'previous', label: '这一版改了什么' }, { key: 'running', label: `与运行中 #${strip.value.running} 比较` }]);
let generation = 0;
function clearDiff() { generation++; diff.value = null; diffLoading.value = false; }
function openDiff(rev: Revision) { clearDiff(); diffTarget.value = rev; diffMode.value = 'previous'; diffOpen.value = true; void loadDiff(); }
function rowClick(event: MouseEvent, rev: Revision) {
  if ((event.target as Element).closest('button, details') || window.getSelection()?.toString()) return;
  openDiff(rev);
}
async function loadDiff() {
  const rev = diffTarget.value;
  if (!rev) return;
  const current = ++generation, previous = diffMode.value === 'previous';
  diffError.value = ''; diff.value = (previous && previousDiffs.get(briefKey(rev))) || null; diffLoading.value = !diff.value;
  if (diff.value) return;
  try { const result = await deploymentAPI.diff(rev.id, previous ? previousOf(rev) : strip.value.running); if (current === generation && diffOpen.value) diff.value = result; }
  catch (e) { if (current === generation) diffError.value = (e as Error).message; }
  finally { if (current === generation) diffLoading.value = false; }
}
// The running version changes when the server confirms or rolls back, which also changes the list.
watch([() => props.refresh, () => props.active, () => props.node.heartbeat?.current_revision], () => { if (props.active) void loadPage(); }, { immediate: true });
watch([visible, () => props.active], readBriefs);
onUnmounted(() => { disposed = true; pageGeneration++; clearDiff(); });
defineExpose({ publishCurrent });
</script>
