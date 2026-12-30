<template>
  <!-- The height of the loaded page, so nothing moves when the state arrives. -->
  <div v-if="!state && !readError" aria-hidden="true" class="space-y-4 animate-pulse">
    <div class="panel-card xl:h-[188px]" :class="node.tuningAdviceCount ? 'h-[420px] sm:h-[428px]' : 'h-[324px] sm:h-[308px]'"></div>
    <div class="panel-card h-[54px]"></div>
    <div class="panel-card h-[54px]"></div>
  </div>
  <div v-else class="space-y-4">
    <!-- 1. State and scenes -->
    <section class="panel-card p-4 sm:p-5">
      <div class="flex flex-wrap items-center gap-x-4 gap-y-1">
        <h2 class="text-ios-label text-base font-semibold leading-normal">调优</h2>
        <p v-if="state" class="text-[13px]" :class="driftFields.length ? 'text-amber-700' : 'text-ios-secondary'">{{ summary }}</p>
        <button v-if="canEdit && desiredCount" type="button" class="ml-auto text-[13px] text-ios-red hover:underline" @click="confirm(true)">清除调优</button>
      </div>

      <p v-if="state?.supported && !probeStatus" class="mt-2 text-[13px] text-ios-secondary">旧 Agent 只能估算权限，升级本机 Agent 与 helper 后可准确探测。</p>
      <p v-if="probeStatus && probeStatus !== 'ready'" class="mt-2 text-[13px] text-amber-700">权限尚未就绪，请检查并更新本机调优 helper。{{ probeStatus }}</p>
      <div v-if="showFeedback" class="mt-2 flex flex-wrap items-baseline gap-x-4 gap-y-1 text-[13px]" :class="feedbackClass">
        <p role="status" class="min-w-0 break-words">{{ operationFeedback }}</p>
        <button type="button" class="text-ios-blue hover:underline" :disabled="loading" @click="manualRefresh">刷新状态</button>
      </div>
      <p v-if="error" role="alert" class="mt-2 text-[13px] text-ios-red">{{ error }}</p>
      <p v-if="adviceError" role="alert" class="mt-2 text-[13px] text-ios-red">{{ adviceError }}</p>

      <template v-if="state?.supported">
        <div class="mt-3.5 grid grid-cols-2 gap-3" :class="adviceSlot ? 'xl:grid-cols-5' : 'xl:grid-cols-4'">
          <button v-if="adviceItems.length" type="button" class="scene" :class="{ 'scene-active': adviceChosen }" :aria-pressed="adviceChosen" :disabled="!canEdit" @click="chooseAdvice">
            <span class="scene-name">按本机建议</span>
            <span class="scene-note">在现有设置上调整</span>
            <span class="scene-value">{{ adviceItems.length }} 项建议</span>
          </button>
          <div v-else-if="adviceSlot" aria-hidden="true" class="scene animate-pulse"></div>
          <button v-for="scene in scenes" :key="scene.preset.name" type="button" class="scene" :class="{ 'scene-active': scene.chosen }" :aria-pressed="scene.chosen" :disabled="!canEdit" @click="chooseScene(scene.settings)">
            <span class="flex items-baseline justify-between gap-2"><span class="scene-name">{{ scene.preset.name }}</span><span v-if="scene.inUse" class="shrink-0 text-xs text-ios-secondary">使用中</span></span>
            <span class="scene-note">{{ scene.preset.summary }}</span>
            <span class="scene-value">{{ scene.preset.buffers }}</span>
          </button>
        </div>
        <p v-if="skippedLabels.length" class="mt-3 text-[13px] text-ios-secondary">这台机器不能设置{{ skippedLabels.join('、') }}，选场景时会跳过。</p>
        <label v-if="canEdit && moduleUseful" class="mt-3 flex items-center gap-2 text-[13px] text-ios-label">
          <input type="checkbox" v-model="installModules" />
          本次允许按需补装 Ubuntu 当前内核的 BBR / fq 模块
        </label>
        <p v-if="!owner" class="mt-3 text-[13px] text-ios-secondary">当前账号只能查看，不能修改。</p>
      </template>
      <p v-else-if="state" class="mt-2 text-[13px] text-ios-secondary">这台服务器的 Agent 不支持调优，更新 Agent 后可用。</p>
    </section>

    <template v-if="state?.supported">
      <!-- 2. What applying would change -->
      <section v-if="canEdit && (changes.length || reapplyReason)" class="panel-card p-4 sm:p-5">
        <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
          <h3 class="text-ios-label text-base font-semibold leading-normal">{{ changes.length ? `应用后会改变 ${changes.length} 项` : reapplyReason }}</h3>
          <div class="ml-auto flex items-center gap-4">
            <button v-if="changes.length" type="button" class="text-[13px] text-ios-blue hover:underline" @click="discardDraft">放弃改动</button>
            <button type="button" class="ios-btn-primary" :disabled="!canApply" @click="confirm(false)">{{ changes.length ? '应用' : '重新应用' }}</button>
          </div>
        </div>
        <ul v-if="changes.length" class="mt-3 grid gap-x-10 lg:grid-cols-2">
          <li v-for="change in changes" :key="change.field.key" class="border-t border-black/[0.05] py-2 text-sm">
            <div class="flex flex-wrap justify-between gap-x-4">
              <span class="text-ios-label">{{ change.field.label }}</span>
              <span class="ml-auto text-ios-secondary tabular-nums">{{ change.from }} → <strong class="font-semibold text-ios-label">{{ change.to }}</strong></span>
            </div>
            <div v-if="change.advice" class="mt-0.5 flex items-baseline justify-between gap-4 text-xs text-ios-secondary">
              <span>{{ change.advice.reason }}</span>
              <button type="button" class="shrink-0 hover:text-ios-label hover:underline" @click="rejectAdvice(change.advice)">不采纳</button>
            </div>
          </li>
        </ul>
        <ul v-else-if="driftFields.length" class="mt-2 space-y-1 text-[13px] text-ios-secondary">
          <li v-for="field in driftFields" :key="field.key">{{ field.label }}现在是 {{ currentText(field) }}，应为 {{ tuningValueText(field, state.desired[field.key]) }}</li>
        </ul>
      </section>

      <!-- 3. Single parameters -->
      <details class="panel-card">
        <summary class="cursor-pointer px-4 py-4 text-sm font-medium text-ios-label sm:px-5">逐项微调（{{ tuningFields.length }} 项）</summary>
        <div class="px-4 pb-4 sm:px-5">
          <div v-if="externalFields.length && canEdit" class="mb-2 flex flex-wrap items-baseline gap-x-4 gap-y-1 text-[13px] text-ios-secondary">
            <span>{{ externalFields.map(field => field.label).join('、') }}由服务器上的其他配置文件设置。</span>
            <button type="button" class="text-ios-blue hover:underline" @click="adoptExternalToDraft">纳入面板管理</button>
          </div>
          <div class="grid gap-x-10 lg:grid-cols-2">
            <div v-for="field in tuningFields" :key="field.key" class="flex items-center justify-between gap-4 border-t border-black/[0.05] py-2.5">
              <div class="min-w-0">
                <p class="text-sm font-medium text-ios-label">{{ field.label }}</p>
                <p class="text-xs text-ios-secondary">{{ field.help }}</p>
                <p class="font-mono text-xs text-ios-tertiary break-all">{{ field.key }}</p>
              </div>
              <div class="w-36 shrink-0 text-xs sm:w-44">
                <p v-if="!isKeyAvailable(field.key)" class="break-words text-ios-secondary">{{ unavailableReason(field.key) }}</p>
                <select v-else-if="field.choices || field.labels" v-model="draft[field.key]" class="form-input-base" :class="{ 'field-edited': edited(field) }" :aria-label="field.label" :disabled="!canEdit">
                  <option value="">不设置</option>
                  <option v-for="opt in fieldOptions(field)" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
                </select>
                <div v-else class="relative">
                  <input v-model="draft[field.key]" type="text" inputmode="numeric" placeholder="不设置" :aria-label="field.label" :aria-invalid="outOfRange(field, draft[field.key] || '')" class="form-input-base" :class="{ 'field-edited': edited(field), 'sm:pr-20': field.bytes }" :disabled="!canEdit" />
                  <span v-if="field.bytes && draft[field.key] && !outOfRange(field, draft[field.key])" class="pointer-events-none absolute inset-y-0 right-3 hidden items-center text-ios-secondary sm:flex">{{ tuningValueText(field, draft[field.key]) }}</span>
                </div>
                <p v-if="outOfRange(field, draft[field.key] || '')" class="mt-1 text-ios-red">范围 {{ field.min }} – {{ field.max }}</p>
                <p v-else class="mt-1 pl-1" :class="driftFields.includes(field) ? 'text-amber-700' : 'text-ios-secondary'">{{ fieldNote(field) }}</p>
              </div>
            </div>
          </div>
        </div>
      </details>

      <!-- 4. Last run and environment -->
      <details class="panel-card">
        <summary class="cursor-pointer px-4 py-4 text-sm font-medium text-ios-secondary sm:px-5">执行记录与运行环境</summary>
        <div class="grid gap-x-10 px-4 pb-4 text-[13px] sm:px-5 lg:grid-cols-2">
          <dl>
            <div class="record">
              <dt>最近执行</dt>
              <dd>{{ receiptText }}</dd>
            </div>
            <div v-for="(item, index) in failedKeys" :key="index" class="record">
              <dt>{{ item.key ? fieldLabel(item.key) : '全局错误' }}</dt>
              <dd class="text-ios-red">{{ item.error || '未应用' }}</dd>
            </div>
            <div v-if="state.requestId" class="record">
              <dt>请求编号</dt>
              <dd class="font-mono text-xs">{{ state.requestId }}</dd>
            </div>
            <div v-if="state.result?.installedModulePackages?.length" class="record">
              <dt>已配置的模块包</dt>
              <dd>{{ state.result.installedModulePackages.join('、') }}</dd>
            </div>
            <div class="record">
              <dt>心跳上报</dt>
              <dd>{{ time(node.lastHeartbeat) }}<button type="button" class="ml-3 text-ios-blue hover:underline" :disabled="loading" @click="manualRefresh">刷新状态</button></dd>
            </div>
          </dl>
          <dl>
            <div class="record">
              <dt>虚拟化环境</dt>
              <dd>{{ virtualization }}</dd>
            </div>
            <div class="record">
              <dt>进程文件句柄（软 / 硬）</dt>
              <dd>
                <span v-for="limit in fdLimits" :key="limit.name" class="block">{{ limit.name }}：{{ limit.soft }} / {{ limit.hard }}</span>
                <span v-if="!fdLimits.length">未知</span>
              </dd>
            </div>
            <div class="record">
              <dt>BBR / fq 模块补装</dt>
              <dd>{{ moduleSupported ? '支持' : '不支持，仅限 Ubuntu 宿主' }}<span v-if="!moduleSupported && moduleError" class="block text-xs text-ios-secondary">{{ moduleError }}</span></dd>
            </div>
            <div v-if="recommendations?.rulesVersion" class="record">
              <dt>建议规则版本</dt>
              <dd>{{ recommendations.rulesVersion }}</dd>
            </div>
          </dl>
        </div>
      </details>
    </template>

    <ConfirmDialog v-model="dialog" :title="clearing ? '确认清除调优？' : '确认应用调优？'" :message="confirmMessage" :confirm-text="clearing ? '清除' : '应用'" :is-danger="clearing" @confirm="submit" />
  </div>
</template>

<script setup lang="ts">
import { formatTime } from '../../../../app/auth';
import { computed, ref, watch, onUnmounted } from 'vue';
import { isOwner as sessionOwner } from '../../../../app/auth';
import { showToast } from '../../../../app/api';
import { forgetPendingGet, invalidatesRead } from '../../../../app/apiClient';
import ConfirmDialog from '../../../../components/ConfirmDialog.vue';
import { nodeAPI, type NodeView, type NodeTuning, type NodeTuningInput, type RecommendationView, type RecommendationItem } from '../../api';
import {
  tuningFields, tuningStatus, tuningRequest, tuningPresets, tuningDraft, presetDraft, sameSettings, revertedKeys,
  keyStatus, algorithmOptions, adoptExternal, applyAdvice, tuningValueText, outOfRange, type TuningField
} from './serverTuningModel';

const props = defineProps<{node:NodeView;isOwner?:boolean}>();
const emit = defineEmits<{ refreshNode: [] }>();
const owner = computed(() => sessionOwner.value && props.isOwner !== false);
const state = ref<NodeTuning | null>(null), draft = ref<Record<string,string>>({});
const recommendations = ref<RecommendationView | null>(null);
const adviceError = ref(''), readError = ref(''), replacedRequest = ref('');
const loading = ref(false), sending = ref(false), error = ref(''), dialog = ref(false), clearing = ref(false), pollExpired = ref(false);
const canEdit = computed(() => owner.value && state.value?.supported === true && state.value.status !== 'pending' && !loading.value && !sending.value);

const installModules = ref(false);
const hostInfo = computed(() => props.node.capabilities?.host);
const moduleSupported = computed(() => !!(hostInfo.value?.tuningModuleInstallSupported || hostInfo.value?.tuning_module_install_supported));
const moduleError = computed(() => hostInfo.value?.tuningModuleInstallError || hostInfo.value?.tuning_module_install_error || '');
const virtualization = computed(() => { const value = hostInfo.value?.virtualization; return value && value !== 'unknown' ? value : '未知 / 物理机'; });
const probeStatus = computed(() => hostInfo.value?.tuningProbeStatus || hostInfo.value?.tuning_probe_status || '');
const fdLimits = computed(() => hostInfo.value?.fdLimits || hostInfo.value?.fd_limits || []);

const availableKeys = computed(() => {
  const keys = hostInfo.value?.tuningKeys || hostInfo.value?.tuning_keys;
  if (probeStatus.value && (probeStatus.value !== 'ready' || !Array.isArray(keys))) return new Set<string>();
  if (!Array.isArray(keys)) return undefined;
  return new Set(keys.filter(k => k.present && k.writable).map(k => k.key));
});

function isKeyAvailable(key: string): boolean {
  if (!availableKeys.value) return true;
  return availableKeys.value.has(key);
}

function unavailableReason(key: string): string {
  const host = hostInfo.value;
  const entry = (host?.tuningKeys || host?.tuning_keys)?.find(k => k.key === key);
  const reason = entry?.probeError || entry?.probe_error;
  if (key === 'net.core.default_qdisc' && ['lxc','docker','openvz','podman','systemd-nspawn','userns'].includes(virtualization.value) && reason?.startsWith('缺少入口')) return '当前容器缺少默认排队算法设置入口，无法通过此面板参数启用';
  return reason || (probeStatus.value && probeStatus.value !== 'ready' ? '权限尚未探测' : '此环境不可用');
}

function displayStatus(value: NodeTuning): string {
  if (value.status === 'failed' && value.result?.keys?.some(item => item.error?.startsWith('tuning status unconfirmed:'))) return '结果未确认';
  return tuningStatus(value.status);
}

/** Applied on the server, but the readings shown here are from before it. */
const awaitingHeartbeat = computed(() => {
  const value = state.value;
  if (!value?.requestId || (value.status !== 'applied' && value.status !== 'cleared')) return false;
  return !props.node.lastHeartbeat || !value.updatedAt || Date.parse(props.node.lastHeartbeat) <= Date.parse(value.updatedAt);
});

const operationFeedback = computed(() => {
  if (sending.value) return '正在发送调优请求…';
  const value = state.value;
  const messages = readError.value ? [readError.value] : [];
  if (replacedRequest.value) messages.push(replacedRequest.value);
  if (value?.requestId) {
    const failure = value.result?.keys?.find(item => item.error);
    messages.push(`${displayStatus(value)} · ${value.requestId}`);
    if (value.status === 'pending' && value.installMissingModules) messages.push('正在等待模块检查、按需补装和参数应用回执');
    if (failure) messages.push([failure.key, failure.error].filter(Boolean).join(' · '));
    if (value.status === 'pending' && pollExpired.value) messages.push(value.installMissingModules ? '结果未确认，已超过模块准备和参数应用的 15 分 30 秒等待时间，请刷新状态' : '结果未确认，已超过 60 秒等待时间，请刷新状态');
    if (value.status === 'unconfirmed') messages.push('操作可能已生效，请核对下一次心跳的当前值；系统不会自动重发');
    if (awaitingHeartbeat.value) messages.push('等待下次心跳更新当前值');
  }
  return messages.join(' · ');
});

// Only what the user has to know now; a settled result stays in the record below.
const showFeedback = computed(() => {
  const value = state.value;
  if (sending.value || readError.value || replacedRequest.value) return true;
  return !!value?.requestId && (['pending', 'failed', 'unconfirmed'].includes(value.status) || awaitingHeartbeat.value);
});
const feedbackClass = computed(() => {
  if (sending.value) return 'text-ios-secondary';
  if (readError.value || (state.value?.status === 'failed' && displayStatus(state.value) !== '结果未确认')) return 'text-ios-red';
  return state.value?.status === 'failed' || state.value?.status === 'unconfirmed' || pollExpired.value ? 'text-amber-700' : 'text-ios-secondary';
});

const desiredCount = computed(() => Object.values(state.value?.desired || {}).filter(Boolean).length);
// Until the server has reported again its readings are old, not wrong.
const driftFields = computed(() => {
  if (!state.value || sending.value || state.value.status === 'pending' || awaitingHeartbeat.value) return [];
  return tuningFields.filter(field => keyStatus(field.key, state.value, hostInfo.value) === 'drift');
});
const externalFields = computed(() => state.value ? tuningFields.filter(field => keyStatus(field.key, state.value, hostInfo.value) === 'external') : []);

const summary = computed(() => {
  if (!state.value?.supported) return '';
  if (driftFields.value.length) return `${driftFields.value.length} 项与设定不一致`;
  const parts: string[] = [];
  if (!desiredCount.value) parts.push('未调优，全部为系统原有设置');
  else {
    parts.push(scenes.value.find(scene => scene.inUse)?.preset.name || '自定义');
    // Counted as in effect only when the server reported the same values.
    parts.push(state.value.status === 'applied' && !awaitingHeartbeat.value ? `${desiredCount.value} 项已生效` : `已设定 ${desiredCount.value} 项`);
  }
  if (recommendations.value && !activeRecommendations.value.length) parts.push('暂无调优建议');
  return parts.join(' · ');
});

// Scenes: what each one comes to on this server, where some keys may not be writable.
const scenes = computed(() => tuningPresets.map(preset => {
  const settings = presetDraft(preset, availableKeys.value, hostInfo.value, installModules.value);
  const empty = sameSettings(settings, {});
  return { preset, settings, inUse: !empty && sameSettings(settings, state.value?.desired || {}), chosen: !empty && sameSettings(settings, draft.value) };
}).filter(scene => !sameSettings(scene.settings, {})));
const skippedLabels = computed(() => tuningFields.filter(({ key }) => tuningPresets.some(preset => {
  return preset.settings[key] && !presetDraft(preset, availableKeys.value, hostInfo.value, installModules.value)[key];
})).map(field => field.label));
/** The kernel lacks BBR or fq and this server can install the module. */
const moduleUseful = computed(() => moduleSupported.value && ([['cc', 'net.ipv4.tcp_congestion_control', 'bbr'], ['qdisc', 'net.core.default_qdisc', 'fq']] as const)
  .some(([kind, key, target]) => isKeyAvailable(key) && !algorithmOptions(kind, hostInfo.value).some(option => option.value === target)));
function chooseScene(settings: Record<string, string>) { draft.value = { ...settings }; }
function discardDraft() { draft.value = tuningDraft(state.value?.desired); error.value = ''; }

function edited(field: TuningField): boolean {
  return (draft.value[field.key] || '') !== (state.value?.desired?.[field.key] || '');
}
interface Change { field: TuningField; from: string; to: string; advice?: RecommendationItem }
const changes = computed<Change[]>(() => {
  if (!state.value || !tuningFields.some(edited)) return [];
  // Keys this server cannot set are left out of the request, so an old value of theirs is dropped too.
  const next = (key: string) => isKeyAvailable(key) ? (draft.value[key] || '').trim() : '';
  return tuningFields.filter(({ key }) => next(key) !== (state.value!.desired?.[key] || '')).map(field => {
    const value = next(field.key), initial = state.value!.initial?.[field.key];
    return {
      field, from: currentText(field),
      to: value ? tuningValueText(field, value) : initial ? `${tuningValueText(field, initial)}（初始值）` : '初始值',
      advice: adviceItems.value.find(item => item.key === field.key && item.value === value)
    };
  });
});
const canApply = computed(() => canEdit.value && (!probeStatus.value || probeStatus.value === 'ready') && !tuningFields.some(field => isKeyAvailable(field.key) && outOfRange(field, draft.value[field.key] || '')));
const reapplyReason = computed(() => {
  if (!desiredCount.value) return '';
  if (driftFields.value.length) return '服务器上的值和设定不一致';
  if (state.value?.status === 'failed') return '上次应用没有全部成功';
  if (state.value?.status === 'unconfirmed' && state.value.requestId) return '上次应用的结果未确认';
  return installModules.value ? '补装模块并重新应用' : '';
});

function currentText(field: TuningField): string {
  return tuningValueText(field, state.value?.current?.[field.key] || state.value?.desired?.[field.key] || state.value?.initial?.[field.key]);
}
function fieldNote(field: TuningField): string {
  if (driftFields.value.includes(field)) return `现在是 ${currentText(field)}`;
  if (state.value?.desired?.[field.key]) {
    const initial = state.value.initial?.[field.key];
    return initial ? `初始 ${tuningValueText(field, initial)}` : '';
  }
  return `现在 ${currentText(field)}`;
}
const failedKeys = computed(() => (state.value?.result?.keys || []).filter(item => item.error || !item.applied));
const receiptText = computed(() => {
  const value = state.value;
  if (!value?.requestId) return '暂无调优请求';
  const total = value.result?.keys?.length || 0;
  const count = value.status === 'pending' || !total ? '' : failedKeys.value.length ? `，${total} 项中 ${failedKeys.value.length} 项失败` : `，${total} 项全部成功`;
  return displayStatus(value) + count + (value.updatedAt ? ` · ${time(value.updatedAt)}` : '');
});

function fieldLabel(key: string): string {
  const f = tuningFields.find(field => field.key === key);
  return f ? f.label : key;
}

function fieldOptions(field: TuningField): { value: string; label: string }[] {
  if (field.key === 'net.ipv4.tcp_congestion_control') {
    return algorithmOptions('cc', hostInfo.value, state.value?.current?.['net.ipv4.tcp_congestion_control'], installModules.value);
  }
  if (field.key === 'net.core.default_qdisc') {
    return algorithmOptions('qdisc', hostInfo.value, state.value?.current?.['net.core.default_qdisc'], installModules.value);
  }
  return Object.entries(field.labels || {}).map(([value, label]) => ({ value, label }));
}

// Recommendations
const activeRecommendations = computed(() => (recommendations.value?.items || []).filter(item => !item.dismissed));
// Advice this server can take and that is not already the setting.
const adviceItems = computed(() => activeRecommendations.value.filter(item => {
  return item.value !== state.value?.desired?.[item.key] && applyAdvice({}, [item], availableKeys.value, hostInfo.value, installModules.value)[item.key];
}));
const adviceDraft = computed(() => applyAdvice(tuningDraft(state.value?.desired), adviceItems.value, availableKeys.value, hostInfo.value, installModules.value));
const adviceChosen = computed(() => adviceItems.value.length > 0 && sameSettings(adviceDraft.value, draft.value));
// The server list already counts the advice, which holds its place while it loads.
const adviceSlot = computed(() => adviceItems.value.length > 0 || (!recommendations.value && !adviceError.value && (props.node.tuningAdviceCount || 0) > 0));
function chooseAdvice() { draft.value = { ...adviceDraft.value }; }

async function rejectAdvice(item: RecommendationItem) {
  await dismissAdvice(item);
  // A failed dismissal keeps the advice, and the value it filled in.
  if (activeRecommendations.value.some(({ key }) => key === item.key) || draft.value[item.key] !== item.value) return;
  draft.value = { ...draft.value, [item.key]: state.value?.desired?.[item.key] || '' };
}

async function dismissAdvice(item: RecommendationItem) {
  const current = lifecycle;
  try {
    await nodeAPI.dismissTuningRecommendation(props.node.id, item.key, item.value);
    if (current !== lifecycle) return;
    showToast('已记录不采纳建议');
    await loadRecommendations();
  } catch (e) {
    if (current === lifecycle) adviceError.value = '不采纳操作失败：' + (e as Error).message;
  }
}

function adoptExternalToDraft() {
  if (!state.value) return;
  draft.value = adoptExternal(draft.value, state.value, hostInfo.value);
  showToast('已填入，应用后由面板管理');
}

let lifecycle = 0, reads = 0, timer: ReturnType<typeof setTimeout> | undefined, deadline = 0;
let adviceReads = 0;
const confirmed = ref<NodeTuningInput | null>(null);
const confirmMessage = computed(() => {
  const name = `「${props.node.name}」`, after = '代理核心不会重启，结果以执行回执为准。';
  if (clearing.value) return `${name}的全部调优参数恢复为初始值，并删除服务器上的调优配置文件。${after}`;
  if (!state.value || !confirmed.value) return '';
  const { settings, installMissingModules } = confirmed.value, desired = state.value.desired || {};
  const list = tuningFields.filter(({ key }) => settings[key] && settings[key] !== desired[key]).map(field => `${field.label} ${tuningValueText(field, settings[field.key])}`);
  const reverted = revertedKeys(desired, settings).map(fieldLabel);
  let msg = list.length ? `${name}将改为：${list.join('、')}。` : `${name}将重新写入已设定的 ${Object.keys(settings).length} 项参数。`;
  if (reverted.length) msg += `恢复初始值：${reverted.join('、')}。`;
  if (installMissingModules) msg += '本次允许安装与运行内核完全匹配的 Ubuntu 官方 BBR / fq 模块包，装好后才应用参数，以后恢复参数不会卸载它。';
  return msg + after;
});
function time(value?:string|null) { return value ? formatTime(value) : '—'; }
function stopPoll() { clearTimeout(timer); timer = undefined; }
function pollDeadline(install?: boolean, requestedAt?: string | null) {
  const start = requestedAt ? Math.min(Date.now(), Date.parse(requestedAt)) : Date.now();
  return start + (install ? (15 * 60 + 30) * 1000 : 60000);
}
function pollingExpired() {
  if (state.value?.status !== 'pending' || Date.now() < deadline) return false;
  pollExpired.value = true;
  stopPoll();
  return true;
}
function autoRefresh() {
  if (document.visibilityState === 'visible' && !pollingExpired()) void refresh();
}
function schedulePoll() {
  stopPoll();
  if (document.visibilityState !== 'visible' || state.value?.status !== 'pending') return;
  if (!pollingExpired()) timer = setTimeout(autoRefresh, Math.min(3000, deadline - Date.now()));
}

async function loadRecommendations() {
  const current = lifecycle, ticket = ++adviceReads;
  try {
    const result = await nodeAPI.tuningRecommendations(props.node.id);
    if (current === lifecycle && ticket === adviceReads) { recommendations.value = result; adviceError.value = ''; }
  } catch (e) {
    if (current !== lifecycle || ticket !== adviceReads) return;
    if (invalidatesRead(e)) {
      recommendations.value = null;
    }
    adviceError.value = '调优建议读取失败：' + (e as Error).message;
  }
}

let refreshing = false;
async function refresh() {
  if (refreshing || sending.value || document.visibilityState !== 'visible') return;
  refreshing = true;
  const cycle = lifecycle, ticket = ++reads, id = props.node.id;
  loading.value = state.value === null;
  try {
    const result = await nodeAPI.tuning(id);
    if (cycle !== lifecycle || ticket !== reads) return;
    // Reads started before a submission were invalidated by its ticket. A later
    // GET returns the single authoritative row, including another owner's request.
    if (state.value?.status === 'pending' && state.value.requestId !== result.requestId) {
      const previous = state.value.requestId;
      replacedRequest.value = result.requestId ? `请求 ${previous} 已由 ${result.requestId} 接替` : `请求 ${previous} 的回执已不在当前记录中`;
    }
    // A draft the user has not touched follows the settings, also when another owner changed them.
    const untouched = state.value === null || !tuningFields.some(edited);
    const finished = state.value?.status === 'pending' && result.status !== 'pending';
    if (result.status === 'pending' && state.value?.requestId !== result.requestId) {
      deadline = pollDeadline(result.installMissingModules, result.requestedAt);
      pollExpired.value = false;
    } else if (result.status !== 'pending') {
      pollExpired.value = false;
    }
    readError.value = '';
    state.value = result;
    if (finished) emit('refreshNode');
    if (untouched) draft.value = tuningDraft(result.desired);
  } catch(e) {
    if (cycle !== lifecycle || ticket !== reads) return;
    if (invalidatesRead(e)) {
      forgetPendingGet(`/nodes/${encodeURIComponent(id)}/tuning/recommendations`);
      resetTuning();
    }
    readError.value = '调优状态读取失败：' + (e as Error).message;
  }
  finally { if (cycle === lifecycle && ticket === reads) { refreshing = false; loading.value = false; schedulePoll(); } }
}
function manualRefresh() {
  void refresh();
  emit('refreshNode');
  if (state.value?.status !== 'pending') void loadRecommendations();
}
function confirm(clear:boolean) {
  if (!canEdit.value) return;
  try {
    confirmed.value = tuningRequest(props.node.id, draft.value, clear, availableKeys.value, hostInfo.value, installModules.value);
    clearing.value = clear;
    dialog.value = true;
    error.value = '';
  } catch(e) {
    error.value = (e as Error).message;
  }
}
async function submit() {
  if (!canEdit.value || !confirmed.value || confirmed.value.confirmNodeId !== props.node.id) return;
  const input = confirmed.value, cycle = lifecycle;
  reads++; refreshing = false; readError.value = '';
  sending.value = true; error.value = ''; replacedRequest.value = ''; stopPoll();
  try {
    const result = await nodeAPI.saveTuning(props.node.id, input);
    if (cycle !== lifecycle) return;
    sending.value = false;
    installModules.value = false;
    if (state.value) draft.value = tuningDraft(input.settings);
    if (state.value) state.value = {...state.value, desired: input.settings, installMissingModules:input.installMissingModules, requestId: result.requestId, status: result.status, result: null, requestedAt: null, updatedAt: null, initial: {}};
    deadline = pollDeadline(input.installMissingModules); pollExpired.value = false;
    await refresh();
  } catch(e) { if (cycle === lifecycle) { error.value = '请求失败（服务端为最终校验）：' + (e as Error).message; } }
  finally { if (cycle === lifecycle) sending.value = false; }
}
function visibilityChanged() {
  if (document.visibilityState === 'visible') autoRefresh();
  else stopPoll();
}
const refreshTimer = setInterval(autoRefresh, 60000);
document.addEventListener('visibilitychange', visibilityChanged);
function resetTuning() {
  lifecycle++;
  reads++;
  refreshing = false;
  stopPoll();
  loading.value = false;
  state.value = null;
  draft.value = tuningDraft();
  recommendations.value = null;
  installModules.value = false;
  sending.value = false;
  dialog.value = false;
  clearing.value = false;
  confirmed.value = null;
  error.value = '';
  readError.value = '';
  replacedRequest.value = '';
  adviceError.value = '';
  pollExpired.value = false;
  deadline = Date.now()+60000;
}
watch(() => props.node.id, () => {
  resetTuning();
  void refresh();
  void loadRecommendations();
}, {immediate:true});
onUnmounted(() => { lifecycle++; stopPoll(); clearInterval(refreshTimer); document.removeEventListener('visibilitychange', visibilityChanged); });
</script>

<style scoped>
.scene { @apply flex min-h-[108px] flex-col rounded-2xl border border-black/[0.1] bg-white px-3 py-3.5 text-left transition-colors sm:px-4; }
button.scene:not(:disabled):hover { @apply bg-black/[0.02]; }
button.scene:disabled { @apply cursor-default; }
button.scene.scene-active, button.scene.scene-active:hover { @apply border-ios-blue bg-ios-blue/[0.06]; }
.scene-name { @apply text-[15px] font-semibold leading-6 text-ios-label; }
.scene-note { @apply text-[13px] leading-5 text-ios-secondary; }
.scene-value { @apply mt-auto pt-2 text-sm font-medium leading-5 text-ios-label; }
.field-edited { @apply border-ios-blue bg-ios-blue/[0.04]; }
.record { @apply flex justify-between gap-4 border-t border-black/[0.05] py-2; }
.record dt { @apply shrink-0 text-ios-secondary; }
.record dd { @apply min-w-0 break-words text-right text-ios-label; }
</style>
