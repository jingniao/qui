<template>
  <p v-if="node.deletedAt" class="panel-card p-4 text-sm text-ios-secondary">服务器已删除，设置不可修改。</p>
  <div v-else class="space-y-4">
    <form id="server-settings" class="grid gap-4 md:grid-cols-2 xl:grid-cols-3" @submit.prevent="saveAll">
      <!-- 1. Identity and addresses -->
      <div class="panel-card p-4 sm:p-5">
        <h2 class="section-title">基本信息</h2>
        <div class="fields">
          <label>
            <span class="field-label">服务器名称</span>
            <input v-model.trim="form.name" required maxlength="40" class="form-input-base" :class="mark('basic', 'name')" />
          </label>
          <label>
            <span class="field-label">地区</span>
            <input v-model.trim="metaForm.region" class="form-input-base" :class="mark('basic', 'region')" placeholder="例如 🇯🇵 东京" />
          </label>
          <label>
            <span class="field-label">备注</span>
            <input v-model.trim="metaForm.remark" class="form-input-base" :class="mark('basic', 'remark')" placeholder="仅管理员可见" />
          </label>
          <label>
            <span class="field-label">线路带宽（Mbps）</span>
            <input v-model.number="metaForm.bandwidthMbps" type="number" min="1" max="100000" class="form-input-base" :class="mark('basic', 'bandwidthMbps')" placeholder="不限" />
          </label>
        </div>

        <div class="section-next">
          <h2 class="section-title">地址与端口</h2>
          <div class="fields">
            <label class="col-span-2">
              <span class="field-label flex justify-between gap-2">
                <span>公网 IP</span>
                <span v-if="publicIpSource !== 'auto'" :class="publicIpSource === 'selected' ? 'text-ios-blue' : ''">{{ publicIpSourceText }}</span>
              </span>
              <select v-model="form.publicIpSelected" class="form-input-base truncate" :class="mark('basic', 'publicIpSelected')">
                <option value="">自动探测（{{ node.publicIp || '未探测到' }}）</option>
                <option v-for="cand in node.publicAddresses || []" :key="cand.address" :value="cand.address">{{ candidateLabel(cand) }}</option>
                <option v-if="node.publicIpSelectionMissing && node.publicIpSelected" :value="node.publicIpSelected">{{ node.publicIpSelected }} · 原手动地址</option>
              </select>
              <span v-if="node.publicIpSelectionMissing" role="alert" class="field-note !text-amber-700">原手动地址不在探测结果中，请确认</span>
              <span v-else class="field-note">中转和节点之间通信用</span>
            </label>
            <label class="col-span-2">
              <span class="field-label">客户端连接地址</span>
              <input v-model.trim="form.connectHost" class="form-input-base" :class="mark('basic', 'connectHost')" placeholder="用公网 IP" />
              <span class="field-note">订阅和分享链接用，可填域名</span>
            </label>
            <div class="col-span-2" role="group" aria-label="默认端口范围">
              <span class="field-label">默认端口范围</span>
              <span class="flex items-center gap-2">
                <input v-model.number="metaForm.portRangeStart" type="number" min="1" max="65535" aria-label="起始端口" class="form-input-base min-w-0" :class="mark('basic', 'portRangeStart')" placeholder="起始" />
                <span class="text-ios-secondary">–</span>
                <input v-model.number="metaForm.portRangeEnd" type="number" min="1" max="65535" aria-label="结束端口" class="form-input-base min-w-0" :class="mark('basic', 'portRangeEnd')" placeholder="结束" />
              </span>
              <span class="field-note">新入站和中转的随机端口从这里分配</span>
            </div>
          </div>
        </div>
      </div>

      <!-- 2. Renewal and machine traffic -->
      <div class="panel-card p-4 sm:p-5">
        <h2 class="section-title">续费<span v-if="metaForm.renewDate" class="title-note">{{ calculateRemainingDays(metaForm.renewDate).label }}</span></h2>
        <div class="fields">
          <label>
            <span class="field-label">到期日期</span>
            <input v-model="metaForm.renewDate" type="date" class="form-input-base !pr-2" :class="mark('renewal', 'renewDate')" />
          </label>
          <label>
            <span class="field-label">提前提醒（天）</span>
            <input v-model.number="metaForm.renewNoticeDays" type="number" required min="0" max="60" class="form-input-base" :class="mark('renewal', 'renewNoticeDays')" />
          </label>
          <div class="col-span-2" role="group" aria-label="续费价格">
            <span class="field-label">续费价格</span>
            <span class="flex gap-2">
              <input v-model="metaForm.renewPrice" type="number" min="0" step="any" aria-label="价格" class="form-input-base min-w-0 flex-1" :class="mark('renewal', 'renewPrice')" placeholder="0.00" />
              <select v-model="metaForm.renewCurrency" aria-label="币种" class="form-input-base unit-select !w-[5.75rem]" :class="mark('renewal', 'renewCurrency')">
                <option v-for="c in CURRENCY_LIST" :key="c.code" :value="c.code">{{ c.label }}</option>
              </select>
              <select v-model="metaForm.renewCycle" aria-label="周期" class="form-input-base unit-select !w-[4.75rem]" :class="mark('renewal', 'renewCycle')">
                <option v-for="cycle in CYCLE_LIST" :key="cycle">{{ cycle }}</option>
              </select>
            </span>
          </div>
          <label v-if="canAutoRenew(metaForm.renewDate, metaForm.renewCycle)" class="switch-row">
            <span><span class="switch-name">自动续费</span><span class="field-note !mt-0">过了到期日自动顺延一个周期</span></span>
            <AppSwitch v-model="metaForm.autoRenew" aria-label="自动续费" />
          </label>
        </div>

        <div class="section-next">
          <h2 class="section-title">整机流量</h2>
          <div class="fields">
            <div class="col-span-2" role="group" aria-label="每月额度">
              <span class="field-label">每月额度</span>
              <span class="flex gap-2">
                <input v-model.trim="machineForm.allowanceValue" inputmode="decimal" aria-label="额度" class="form-input-base min-w-0 flex-1" :class="mark('machine', 'allowanceValue')" placeholder="不限" />
                <select v-model="machineForm.allowanceUnit" aria-label="单位" class="form-input-base unit-select !w-[4.75rem]" :class="mark('machine', 'allowanceUnit')">
                  <option v-for="unit in MACHINE_TRAFFIC_UNITS" :key="unit" :value="unit">{{ unit }}</option>
                </select>
              </span>
              <span class="field-note">只用于展示，不限速</span>
            </div>
            <label class="col-span-2">
              <span class="field-label">统计方式</span>
              <select v-model="machineForm.method" class="form-input-base" :class="mark('machine', 'method')">
                <option v-for="item in MACHINE_TRAFFIC_METHODS" :key="item.value" :value="item.value">{{ item.label }}</option>
              </select>
            </label>
            <label>
              <span class="field-label">每月重置日</span>
              <input v-model.number="machineForm.resetDay" type="number" required min="1" max="31" class="form-input-base" :class="mark('machine', 'resetDay')" />
              <span class="field-note">短月份按最后一天</span>
            </label>
            <div class="min-w-0">
              <NetworkSelect :key="'nic:' + resets" v-model="machineForm.interfaceName" label="统计网卡" :options="interfaceOptions.map(name => ({ value: name, label: name }))"
                :default-label="autoInterface ? `自动（${autoInterface}）` : '自动'" :edited="changed('machine', 'interfaceName')" />
              <span class="field-note">更换后重新计算本期</span>
            </div>
          </div>
          <p v-if="machineError" role="alert" class="mt-3 text-[13px] text-ios-red">读取整机流量设置失败：{{ machineError }} <button type="button" class="ml-1 text-ios-blue hover:underline" @click="loadMachineTraffic">重试</button></p>
        </div>
      </div>

      <!-- 3. Access and outbound network -->
      <div class="panel-card p-4 sm:p-5 md:col-span-2 xl:col-span-1">
        <h2 class="section-title">订阅与维护</h2>
        <div class="grid gap-3">
          <label class="switch-row">
            <span class="switch-name">允许用户订阅</span>
            <AppSwitch v-model="form.allowSubscription" aria-label="允许用户订阅" />
          </label>
          <label class="switch-row">
            <span><span class="switch-name">维护模式</span><span class="field-note !mt-0">暂时从用户订阅中移除</span></span>
            <AppSwitch v-model="form.maintenance" aria-label="维护模式" />
          </label>
          <label class="switch-row">
            <span><span class="switch-name">控制连接</span><span class="field-note !mt-0">关闭后不收心跳，也不能下发配置</span></span>
            <AppSwitch v-model="form.enabled" aria-label="控制连接" />
          </label>
        </div>

        <div class="section-next">
          <h2 class="section-title">出站网络<span class="title-note">保存后要发布配置才生效</span></h2>
          <div class="-mx-2.5 -mb-2">
            <button v-for="row in egressRows" :key="row.target" type="button" class="egress-row" @click="editEgress(row.target)">
              <span class="w-[4.25rem] shrink-0 text-[13px] leading-5 text-ios-secondary">{{ row.name }}</span>
              <span class="min-w-0 flex-1" :class="row.edited ? 'text-ios-blue' : 'text-ios-label'">
                <span v-if="!row.ips.length" class="block text-[13px] leading-5" :class="{ 'text-ios-secondary': !row.edited }">系统默认</span>
                <span v-for="ip in row.ips" :key="ip" class="block break-all text-[13px] font-medium leading-5">{{ ip }}</span>
                <span v-if="row.usage" class="row-note">{{ row.usage }}</span>
                <span v-if="row.nic" class="row-note">网卡 {{ row.nic }}</span>
                <span v-if="row.unavailable" class="row-note !text-amber-700">有 {{ row.unavailable }} 个规则集不可用，点开移除</span>
              </span>
              <span class="shrink-0 text-ios-tertiary" aria-hidden="true">›</span>
            </button>
          </div>
          <p v-if="serviceSetError" role="alert" class="mt-3 text-[13px] text-ios-red">{{ serviceSetError }}</p>
        </div>
      </div>
    </form>

    <!-- 4. Programs, certificate and deletion -->
    <section class="panel-card flex flex-wrap items-baseline gap-x-4 gap-y-2 px-4 py-3.5 text-[13px] sm:px-5">
      <span class="text-ios-secondary">Agent <b class="font-medium text-ios-label">{{ node.agentVersion || '—' }}</b></span>
      <router-link to="/nodes/versions" class="text-ios-blue hover:underline">版本管理</router-link>
      <button v-if="isOwner && node.status === 'pending'" type="button" class="text-ios-blue hover:underline" @click="$emit('install')">安装命令</button>
      <span class="text-ios-secondary sm:ml-3">代理核心 <b class="font-medium text-ios-label">{{ coreSummaryLabel(node) }}</b></span>
      <button type="button" class="text-ios-blue hover:underline" :aria-expanded="coreUpdatesOpen" @click="coreUpdatesOpen = !coreUpdatesOpen">{{ coreUpdatesOpen ? '收起核心更新' : '核心更新' }}</button>
      <NodeRestartPanel :node="node" />
      <span class="flex gap-4 sm:ml-auto">
        <button type="button" class="text-ios-red hover:underline" :disabled="revoking" @click="revokeOpen = true">吊销证书</button>
        <button type="button" class="text-ios-red hover:underline" @click="$emit('delete')">删除服务器</button>
      </span>
      <p v-if="revokeError" role="alert" class="w-full text-ios-red">{{ revokeError }}</p>
    </section>
    <EgressDialog v-model="egressOpen" :target="egressTarget" :value="egressValue" :options="networkOptions" :default-ip="node.publicIp" :sets="serviceSets" :sets-ready="serviceSetsFetched" :sets-error="serviceSetError" @apply="applyEgress" @reload="loadServiceSets" />
    <CoreUpdatesPanel v-if="coreUpdatesOpen" :nodes="[node]" :fixed-node-id="node.id" />

    <!-- 5. One save for every change on the page -->
    <div v-if="hasUnsaved || saveError" class="sticky bottom-4 z-20 flex flex-wrap items-center gap-x-4 gap-y-2 rounded-2xl border border-ios-blue/25 bg-white py-3 pl-5 pr-3 shadow-ios-lg">
      <p v-if="hasUnsaved" class="text-sm font-medium text-ios-label">{{ changedLabels.length }} 项改动未保存</p>
      <p v-if="saveError" role="alert" class="min-w-0 text-[13px] text-ios-red">{{ saveError }}</p>
      <p v-else class="min-w-0 text-[13px] text-ios-secondary">{{ changedLabels.slice(0, 4).join('、') }}{{ changedLabels.length > 4 ? '等' : '' }}</p>
      <div class="ml-auto flex items-center gap-4">
        <button type="button" class="text-[13px] text-ios-blue hover:underline" :disabled="saving" @click="discardChanges">{{ hasUnsaved ? '放弃' : '关闭' }}</button>
        <button v-if="hasUnsaved" type="submit" form="server-settings" class="ios-btn-primary" :disabled="saving || !isOwner">{{ saving ? '保存中…' : '保存' }}</button>
      </div>
    </div>

    <ConfirmDialog
      v-model="revokeOpen"
      title="吊销服务器证书"
      message="吊销后此服务器不能再使用当前证书建立控制连接，已有连接也会在下一次消息校验时关闭。"
      confirm-text="吊销"
      is-danger
      @confirm="revoke"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import { nodeAPI, type NodeView, type NodeSettingsInput } from '../../api';
import { type NodeMeta, loadNodeMeta, saveNodeMeta, parseRenewPrice, calculateRemainingDays, CURRENCY_LIST, CYCLE_LIST, canAutoRenew } from '../../nodeMeta';
import { isOwner } from '../../../../app/auth';
import { showToast } from '../../../../app/api';
import { invalidateStatistics } from '../../../../app/useStatistics';
import NodeRestartPanel from '../NodeRestartPanel.vue';
import CoreUpdatesPanel from '../../../system/components/CoreUpdatesPanel.vue';
import NetworkSelect from './NetworkSelect.vue';
import EgressDialog from './EgressDialog.vue';
import AppSwitch from '../../../../components/AppSwitch.vue';
import ConfirmDialog from '../../../../components/ConfirmDialog.vue';
import { isDirty } from './serverDetailModel';
import { coreSummaryLabel } from '../../coreSummary';
import type { HostMetrics } from '../../metrics';
import {
  MACHINE_TRAFFIC_METHODS, MACHINE_TRAFFIC_UNITS, formFromSettings, payloadFromForm, type MachineTrafficForm
} from '../../machineTrafficModel';
import { addressChanges, validConnectHost, candidateLabel, type NodeAddress } from '../../nodeAddress';
import { formatEgressListText, hostListEligible } from '../../egressListModel';
import { EGRESS_TARGETS, egressModeOf, interfacePattern, networkBody, type EgressTarget, type NetworkSnapshot } from '../../egressSettings';
import type { EgressMode } from '../../api';
import { ipv4, ipv6 } from '../../networkValidation';
import { policyAPI, type ServiceSet } from '../../../routing/api';
import { allPages } from '../../../../app/pagination';

const coreUpdatesOpen = ref(false);

const props = defineProps<{ node: NodeView; meta: NodeMeta }>();
const emit = defineEmits<{ changed: []; install: []; delete: [] }>();

const form = reactive<NodeSettingsInput>({ ...props.node });
const metaForm = reactive({
  region: '',
  remark: '',
  renewDate: '',
  renewCurrency: 'CNY',
  renewPrice: '',
  renewCycle: '/年',
  renewNoticeDays: 7,
  autoRenew: false,
  portRangeStart: undefined as number | undefined,
  portRangeEnd: undefined as number | undefined,
  bandwidthMbps: undefined as number | undefined
});

const saving = ref(false);
const saveError = ref('');
const machineError = ref('');
const revokeOpen = ref(false);
const revoking = ref(false);
const revokeError = ref('');
// Selects remount after a discard, so an open manual input closes with it.
const resets = ref(0);
// A cleared number input holds '', which means the same as an absent value.
const optional = (value: unknown) => value === '' || value === null ? undefined : value as number | undefined;

// The public address is the Agent's detection unless the Owner typed one, so
// the hint names which of the two the stored value is (§11.1).
const publicIpSource = computed(() => props.node.publicIpSource);
const publicIpSourceText = computed(() => {
  if (publicIpSource.value === 'selected') return '已指定地址';
  if (publicIpSource.value === 'manual') return '手动设置';
  if (publicIpSource.value === 'auto') return '自动探测';
  return '未探测到';
});

// 整机流量 (T1): the settings have their own endpoint, so they carry their own
// form copy, baseline and dirty flag instead of a group in the snapshots.
const machineForm = reactive<MachineTrafficForm>(formFromSettings(null));
const machineBaseline = ref<MachineTrafficForm>(formFromSettings(null));
let machineGeneration = 0;
const machineSnapshot = computed<MachineTrafficForm>(() => ({
  method: machineForm.method,
  interfaceName: machineForm.interfaceName,
  allowanceValue: machineForm.allowanceValue,
  allowanceUnit: machineForm.allowanceUnit,
  allowanceBytes: machineForm.allowanceBytes,
  resetDay: machineForm.resetDay
}));
const machineDirty = computed(() => isDirty(machineSnapshot.value, machineBaseline.value));
const autoInterface = computed(() => props.node.heartbeat?.defaultRouteInterface || '');
const interfaceOptions = computed(() => {
  const names = (props.node.heartbeat as unknown as HostMetrics)?.interfaces?.map(nic => nic.name) || [];
  return [...new Set(names)].sort();
});

// The list settings are edited as text (one entry per line) and rule set IDs;
// they are converted to the API shape only when they are saved.
const listForm = reactive({
  outboundSourceMode: '' as EgressMode,
  outboundListText: '',
  outboundServiceIds: [] as string[],
  hostSourceMode: '' as EgressMode,
  hostListText: '',
  hostServiceIds: [] as string[]
});

function loadListForm(node: NodeView) {
  Object.assign(listForm, {
    outboundSourceMode: node.outboundSourceMode || '',
    outboundListText: formatEgressListText(node.outboundSourceList),
    outboundServiceIds: [...(node.outboundSourceList?.serviceIds || [])],
    hostSourceMode: node.hostSourceMode || '',
    hostListText: formatEgressListText(node.hostSourceList),
    hostServiceIds: [...(node.hostSourceList?.serviceIds || [])]
  });
}

const serviceSets = ref<ServiceSet[]>([]);
const serviceSetError = ref('');
let serviceSetsLoaded = false;
const serviceSetsFetched = ref(false);
async function loadServiceSets() {
  if (serviceSetsLoaded) return;
  serviceSetsLoaded = true;
  serviceSetError.value = '';
  try {
    serviceSets.value = (await allPages(page => policyAPI.services(page, 100, 'egress_list'))).items;
    serviceSetsFetched.value = true;
  } catch (e) {
    serviceSetsLoaded = false;
    serviceSetError.value = `读取规则集失败：${(e as Error).message}`;
  }
}
watch(() => listForm.outboundSourceMode || listForm.hostSourceMode, mode => { if (mode) void loadServiceSets(); });

const networkOptions = computed(() => {
  const names = new Set(interfaceOptions.value);
  const route = props.node.heartbeat?.defaultRouteInterface;
  if (route) names.add(route);
  const addresses = (props.node.publicAddresses || []).map(({ address, source }) => {
    const nic = source.startsWith('interface:') ? source.slice('interface:'.length) : '';
    if (nic) names.add(nic);
    return { value: address, label: address + ' · ' + (address === props.node.publicIp ? '默认出口' : nic || '连接对端') };
  });
  const v4 = addresses.filter(item => ipv4(item.value));
  const v6 = addresses.filter(item => ipv6(item.value));
  return {
    outboundSourceIp: [...v4, ...v6],
    outboundInterface: [...names].filter(name => interfacePattern.test(name)).sort()
      .map(name => ({ value: name, label: name === route ? name + ' · 默认路由' : name })),
    hostSourceIpv4: v4,
    hostSourceIpv6: v6
  };
});

watch(() => props.node.id, () => {
  Object.assign(form, props.node);
  // Both addresses are strings in the form even when the API omits them, so the
  // dirty check compares what the Owner sees instead of undefined against ''.
  form.publicIpSelected = props.node.publicIpSelected || '';
  form.connectHost = props.node.connectHost || '';
  loadListForm(props.node);
  const meta = props.meta;
  const price = parseRenewPrice(meta.renewPrice, meta.renewCurrency, meta.renewCycle);
  Object.assign(metaForm, {
    region: meta.region || '',
    remark: meta.remark || '',
    renewDate: meta.renewDate || '',
    renewCurrency: price.currency,
    renewPrice: price.price,
    renewCycle: price.cycle,
    renewNoticeDays: meta.renewNoticeDays ?? 7,
    autoRenew: meta.autoRenew ?? false,
    portRangeStart: meta.portRangeStart ?? undefined,
    portRangeEnd: meta.portRangeEnd ?? undefined,
    bandwidthMbps: meta.bandwidthMbps ?? undefined
  });
  void loadMachineTraffic();
}, { immediate: true });

watch(() => props.meta, (meta) => {
  const price = parseRenewPrice(meta.renewPrice, meta.renewCurrency, meta.renewCycle);
  const incoming = {
    basic: { region: meta.region || '', remark: meta.remark || '',
      portRangeStart: meta.portRangeStart ?? undefined, portRangeEnd: meta.portRangeEnd ?? undefined,
      bandwidthMbps: meta.bandwidthMbps ?? undefined },
    renewal: { renewDate: meta.renewDate || '', renewCurrency: price.currency,
      renewPrice: price.price, renewCycle: price.cycle, renewNoticeDays: meta.renewNoticeDays ?? 7, autoRenew: meta.autoRenew ?? false }
  };
  // Merge per field: editing the name must not prevent late metadata from filling in.
  for (const group of ['basic', 'renewal'] as const) {
    const saved = baseline[group] as Record<string, unknown>;
    for (const [key, value] of Object.entries(incoming[group])) {
      if (Object.is((metaForm as Record<string, unknown>)[key], saved[key])) {
        Object.assign(metaForm, { [key]: value });
        saved[key] = value;
      }
    }
  }
});

const egressValue = computed<NetworkSnapshot>(() => ({
  outboundSourceIp: form.outboundSourceIp || '',
  outboundInterface: form.outboundInterface || '',
  hostSourceIpv4: form.hostSourceIpv4 || '',
  hostSourceIpv6: form.hostSourceIpv6 || '',
  ...listForm
}));
const outboundMode = computed(() => egressModeOf(egressValue.value, 'core'));
const hostMode = computed(() => egressModeOf(egressValue.value, 'host'));

const snapshots = computed(() => ({
  basic: {
    name: form.name,
    publicIpSelected: form.publicIpSelected ?? '',
    connectHost: form.connectHost ?? '',
    region: metaForm.region,
    remark: metaForm.remark,
    portRangeStart: optional(metaForm.portRangeStart),
    portRangeEnd: optional(metaForm.portRangeEnd),
    bandwidthMbps: optional(metaForm.bandwidthMbps)
  },
  renewal: {
    renewDate: metaForm.renewDate,
    renewCurrency: metaForm.renewCurrency,
    // A number input hands back a number; the saved price is text.
    renewPrice: String(metaForm.renewPrice ?? ''),
    renewCycle: metaForm.renewCycle,
    renewNoticeDays: optional(metaForm.renewNoticeDays),
    autoRenew: metaForm.autoRenew
  },
  access: { enabled: form.enabled, allowSubscription: form.allowSubscription, maintenance: form.maintenance },
  // A list only counts while its IP and mode are set; what is hidden is not a change.
  network: {
    outboundSourceIp: form.outboundSourceIp || '',
    outboundInterface: form.outboundInterface || '',
    hostSourceIpv4: form.hostSourceIpv4 || '',
    hostSourceIpv6: form.hostSourceIpv6 || '',
    outboundSourceMode: outboundMode.value,
    outboundListText: outboundMode.value ? listForm.outboundListText : '',
    outboundServiceIds: outboundMode.value ? [...listForm.outboundServiceIds].sort() : [],
    hostSourceMode: hostMode.value,
    hostListText: hostMode.value ? listForm.hostListText : '',
    hostServiceIds: hostMode.value ? [...listForm.hostServiceIds].sort() : []
  }
}));

const baseline = reactive<Record<string, unknown>>(JSON.parse(JSON.stringify(snapshots.value)));
const dirty = computed(() => Object.fromEntries(Object.entries(snapshots.value).map(([key, value]) => [key, isDirty(value, baseline[key])])));
const hasUnsaved = computed(() => machineDirty.value || Object.values(dirty.value).some(Boolean));

type FieldGroup = 'basic' | 'renewal' | 'access' | 'network' | 'machine';
function changed(group: FieldGroup, key: string) {
  const current = (group === 'machine' ? machineSnapshot.value : snapshots.value[group]) as unknown as Record<string, unknown>;
  const saved = (group === 'machine' ? machineBaseline.value : baseline[group]) as unknown as Record<string, unknown>;
  return isDirty(current[key], saved[key]);
}
const mark = (group: FieldGroup, key: string) => ({ 'field-edited': changed(group, key) });
const CHANGE_LABELS: [string, FieldGroup, string[]][] = [
  ['服务器名称', 'basic', ['name']], ['地区', 'basic', ['region']], ['备注', 'basic', ['remark']], ['线路带宽', 'basic', ['bandwidthMbps']],
  ['公网 IP', 'basic', ['publicIpSelected']], ['客户端连接地址', 'basic', ['connectHost']], ['默认端口范围', 'basic', ['portRangeStart', 'portRangeEnd']],
  ['到期日期', 'renewal', ['renewDate']], ['提前提醒', 'renewal', ['renewNoticeDays']], ['续费价格', 'renewal', ['renewCurrency', 'renewPrice', 'renewCycle']], ['自动续费', 'renewal', ['autoRenew']],
  ['每月额度', 'machine', ['allowanceValue', 'allowanceUnit']], ['统计方式', 'machine', ['method']], ['每月重置日', 'machine', ['resetDay']], ['统计网卡', 'machine', ['interfaceName']],
  ['允许用户订阅', 'access', ['allowSubscription']], ['维护模式', 'access', ['maintenance']], ['控制连接', 'access', ['enabled']],
  ['代理流量出口 IP', 'network', ['outboundSourceIp']], ['代理流量网卡', 'network', ['outboundInterface']], ['代理流量出口用法', 'network', ['outboundSourceMode']], ['代理流量名单', 'network', ['outboundListText', 'outboundServiceIds']],
  ['整台服务器出口 IPv4', 'network', ['hostSourceIpv4']], ['整台服务器出口 IPv6', 'network', ['hostSourceIpv6']], ['整台服务器出口用法', 'network', ['hostSourceMode']], ['整台服务器名单', 'network', ['hostListText', 'hostServiceIds']]
];
const changedLabels = computed(() => CHANGE_LABELS.filter(([, group, keys]) => keys.some(key => changed(group, key))).map(([label]) => label));

// 出站网络 shows one line per half and edits it in a dialog.
const egressOpen = ref(false);
const egressTarget = ref<EgressTarget>('core');
const egressRows = computed(() => (['core', 'host'] as const).map(target => {
  const { name, ips, mode: modeKey, text, ids } = EGRESS_TARGETS[target];
  const value = egressValue.value, mode = egressModeOf(value, target);
  const chosen = value[ids].map(id => serviceSets.value.find(set => set.id === id));
  const names = [...chosen.map(set => set?.name || '已删除的规则集'), ...value[text].split('\n').map(line => line.trim()).filter(Boolean)];
  const listNames = value[ids].length && !serviceSetsFetched.value ? '名单里的' : names.slice(0, 3).join('、') + (names.length > 3 ? ` 等 ${names.length} 条` : '');
  const keys = [...ips.map(ip => ip.key), modeKey, text, ids, ...(target === 'core' ? ['outboundInterface'] : [])];
  return {
    target, name,
    ips: ips.map(ip => value[ip.key]).filter(Boolean),
    usage: !ips.some(ip => value[ip.key]) ? '' : !mode ? '全部流量' : `${mode === 'only_listed' ? '只有' : '除了'} ${listNames}`,
    nic: target === 'core' ? value.outboundInterface : '',
    unavailable: mode && serviceSetsFetched.value ? chosen.filter(set => !set || target === 'host' && !hostListEligible(set)).length : 0,
    edited: keys.some(key => changed('network', key))
  };
}));
function editEgress(target: EgressTarget) {
  egressTarget.value = target;
  egressOpen.value = true;
  void loadServiceSets();
}
function applyEgress(value: NetworkSnapshot) {
  for (const [key, item] of Object.entries(value)) Object.assign(key in listForm ? listForm : form, { [key]: item });
}

function discardChanges() {
  saveError.value = '';
  const saved = JSON.parse(JSON.stringify(baseline)) as Record<string, Record<string, unknown>>;
  // Keys missing from the baseline were saved without a value.
  for (const group of ['basic', 'renewal', 'access', 'network'] as const) {
    for (const key of Object.keys(snapshots.value[group])) {
      const target = key in listForm ? listForm : key in metaForm ? metaForm : form;
      Object.assign(target, { [key]: saved[group][key] });
    }
  }
  Object.assign(machineForm, machineBaseline.value);
  resets.value++;
}

// The addresses the form was loaded (or last saved) with. Only a field the Owner
// moved away from these is submitted, because a non-empty public IP is stored as
// a manual value that Agent detection never replaces (§11.1).
const loadedAddresses = computed<NodeAddress>(() => {
  const basic = baseline.basic as NodeAddress;
  return { publicIpSelected: (basic as any).publicIpSelected, connectHost: basic.connectHost };
});

defineExpose({ hasUnsaved });


// Everything the update endpoint requires plus the outbound network, read from
// the server's current row so a partial save cannot reset another group. The two
// address fields stay absent unless the Owner changed them.
function settingsBody(latest: NodeView, name: string): NodeSettingsInput {
  return {
    id: latest.id,
    name,
    enabled: latest.enabled,
    allowSubscription: latest.allowSubscription,
    maintenance: latest.maintenance,
    outboundSourceIp: latest.outboundSourceIp || '',
    outboundInterface: latest.outboundInterface || '',
    hostSourceIpv4: latest.hostSourceIpv4 || '',
    hostSourceIpv6: latest.hostSourceIpv6 || ''
  };
}

function validateBasic() {
  if (!validConnectHost(form.connectHost ?? '')) {
    throw new Error('客户端连接地址需为域名或 IP，不能包含协议、端口或方括号');
  }
  const { portRangeStart: start, portRangeEnd: end, bandwidthMbps } = snapshots.value.basic;
  const port = (value: number) => Number.isInteger(value) && value >= 1 && value <= 65535;
  if (start !== undefined && end !== undefined) {
    if (!port(start) || !port(end)) throw new Error('端口范围必须在 1 到 65535 之间');
    if (start > end) throw new Error('起始端口不能大于结束端口');
  } else if (start !== undefined || end !== undefined) {
    throw new Error('请同时指定起始端口和结束端口，或全部留空清除范围');
  }
  if (bandwidthMbps !== undefined && (!Number.isInteger(bandwidthMbps) || bandwidthMbps < 1 || bandwidthMbps > 100000)) {
    throw new Error('线路带宽需为 1 到 100000 之间的整数（Mbps），或留空');
  }
}

const NODE_KEYS = ['name', 'publicIpSelected', 'connectHost'] as const;
const META_KEYS = ['region', 'remark', 'portRangeStart', 'portRangeEnd', 'bandwidthMbps'] as const;

// One save for the page. Everything is checked before the first write, and each
// finished write moves its own baseline, so after a failure only the rest stays
// unsaved.
async function saveAll() {
  if (saving.value || !isOwner.value || !hasUnsaved.value) return;
  const id = props.node.id;
  const submitted = JSON.parse(JSON.stringify(snapshots.value)) as typeof snapshots.value;
  const machine = { ...machineSnapshot.value };
  const { access, network, renewal } = dirty.value;
  const nodeBasic = NODE_KEYS.some(key => changed('basic', key)), metaBasic = META_KEYS.some(key => changed('basic', key));
  const saveMachine = machineDirty.value;
  const done: string[] = [];
  saving.value = true;
  saveError.value = '';
  try {
    if (dirty.value.basic) validateBasic();
    const outbound = network ? networkBody(submitted.network) : {};
    if (saveMachine && machineError.value) throw new Error('整机流量设置还没有读取成功，请先重试读取');
    const machineBody = saveMachine ? payloadFromForm(machine) : null;

    if (nodeBasic || access || network) {
      const latest = await nodeAPI.get(id);
      await nodeAPI.save({
        ...settingsBody(latest, nodeBasic ? submitted.basic.name : latest.name),
        ...(nodeBasic ? addressChanges(loadedAddresses.value, submitted.basic) : {}),
        ...(access ? submitted.access : {}),
        ...outbound
      });
      const { name, publicIpSelected, connectHost } = submitted.basic;
      baseline.basic = { ...(baseline.basic as object), name, publicIpSelected, connectHost };
      if (access) baseline.access = submitted.access;
      if (network) baseline.network = submitted.network;
      done.push(network ? '服务器和出站网络设置' : '服务器设置');
    }
    if (metaBasic || renewal) {
      const { region, remark, portRangeStart, portRangeEnd, bandwidthMbps } = submitted.basic;
      const latestMeta = await loadNodeMeta(id);
      await saveNodeMeta(id, {
        ...latestMeta,
        ...(metaBasic ? { region, remark, portRangeStart, portRangeEnd, bandwidthMbps: bandwidthMbps ?? null } : {}),
        ...(renewal ? submitted.renewal : {})
      });
      baseline.basic = { ...(baseline.basic as object), region, remark, portRangeStart, portRangeEnd, bandwidthMbps };
      if (renewal) baseline.renewal = submitted.renewal;
      done.push(metaBasic && renewal ? '备注信息和续费' : renewal ? '续费' : '备注信息');
    }
    if (machineBody) {
      const current = ++machineGeneration;
      const saved = await nodeAPI.saveMachineTrafficSettings(id, machineBody);
      invalidateStatistics();
      if (current !== machineGeneration) return;
      mergeMachineSettings(formFromSettings(saved), machine);
    }
    showToast(network ? '设置已保存，出站网络发布配置后生效' : '设置已保存');
  } catch (e) {
    saveError.value = (done.length ? done.join('、') + '已保存，其余未保存：' : '') + (e as Error).message;
  } finally {
    saving.value = false;
    emit('changed');
  }
}

function mergeMachineSettings(incoming: MachineTrafficForm, previous: MachineTrafficForm) {
  for (const key of Object.keys(incoming) as (keyof MachineTrafficForm)[]) {
    if (Object.is(machineForm[key], previous[key])) Object.assign(machineForm, { [key]: incoming[key] });
  }
  machineBaseline.value = { ...incoming };
}
async function loadMachineTraffic() {
  const current = ++machineGeneration;
  const id = props.node.id, previous = { ...machineBaseline.value };
  machineError.value = '';
  try {
    const settings = await nodeAPI.machineTrafficSettings(id);
    if (current !== machineGeneration || id !== props.node.id) return;
    mergeMachineSettings(formFromSettings(settings), previous);
  } catch (e) {
    if (current === machineGeneration) machineError.value = (e as Error).message;
  }
}

async function revoke() {
  if (revoking.value) return;
  revoking.value = true;
  revokeError.value = '';
  try {
    await nodeAPI.revoke(props.node.id);
    showToast('服务器证书已吊销');
    emit('changed');
  } catch (e) {
    revokeError.value = '吊销失败：' + (e as Error).message;
  } finally {
    revoking.value = false;
  }
}
</script>

<style scoped>
.section-title { @apply mb-3 flex flex-wrap items-baseline gap-x-2 text-[15px] font-semibold text-ios-label; }
.title-note { @apply text-xs font-normal text-ios-secondary; }
.section-next { @apply mt-5 border-t border-black/[0.06] pt-4; }
.fields { @apply grid grid-cols-2 gap-3; }
.fields > * { @apply min-w-0; }
.field-label { @apply mb-1 block text-xs text-ios-secondary; }
.field-note { @apply mt-1 block text-[11px] text-ios-secondary; }
.switch-row { @apply col-span-full flex min-h-[36px] cursor-pointer items-center justify-between gap-3; }
.switch-name { @apply block text-sm text-ios-label; }
.egress-row { @apply flex w-full items-start gap-2 rounded-xl px-2.5 py-2.5 text-left text-sm transition-colors hover:bg-black/[0.03]; }
.row-note { @apply block text-xs text-ios-secondary; }
.unit-select { @apply shrink-0 pl-2.5 pr-7; background-position: right 0.4rem center; }
.field-edited { border-color: #0071E3; background-color: rgba(0, 113, 227, 0.04); }
</style>
