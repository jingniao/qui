<template>
  <section class="panel-card flex min-h-0 flex-col overflow-hidden" :aria-label="user ? `${user.displayName || user.username}的资料和操作` : '用户资料'">
    <div class="min-h-0 flex-1 px-5 py-5 scrollbar-thin lg:overflow-y-auto lg:px-6">
      <ErrorState v-if="error" class="!mt-0" :message="error" @retry="load" />
      <UserPanelSkeleton v-if="!user && !error" />

      <template v-if="user">
        <div class="flex items-center gap-3.5">
          <span class="flex h-12 w-12 shrink-0 items-center justify-center rounded-full bg-ios-blue/10 text-lg font-semibold text-ios-blue" aria-hidden="true">{{ initial }}</span>
          <div class="min-w-0 flex-1">
            <h2 class="truncate text-xl font-semibold leading-snug text-ios-label">{{ user.displayName || user.username }}</h2>
            <p class="flex flex-wrap items-center gap-x-2 text-sm text-ios-tertiary">
              <span class="truncate">@{{ user.username }}</span>
              <span v-if="notice" :class="['text-xs', noticeClass[notice.tone]]">{{ notice.text }}</span>
            </p>
          </div>
          <div class="shrink-0 text-right">
            <TrafficValue :bytes="user.usedTraffic" value-class="text-xl font-semibold" />
            <p class="text-xs text-ios-tertiary">已用流量，{{ user.trafficLimit ? `额度 ${quotaText}` : '不限额' }}</p>
          </div>
        </div>
        <ResourceProgress v-if="user.trafficLimit" class="mt-4" :percentage="quotaPercent(user)" :show-label="false" />

        <div class="mt-5 grid grid-cols-1 gap-5 md:grid-cols-[minmax(0,1fr)_14.5rem] lg:grid-cols-1 xl:grid-cols-[minmax(0,1fr)_14.5rem]">
          <!-- 发给用户 -->
          <div class="flex flex-col items-center rounded-2xl bg-ios-bg p-5">
            <select v-model="clientFormat" class="form-input-base" aria-label="客户端">
              <option value="">{{ AUTO_SUBSCRIPTION_LABEL }}</option>
              <option v-for="client in clientRows" :key="client.format" :value="client.format">{{ client.label }}</option>
            </select>
            <p class="mt-2 min-h-[2rem] w-full text-xs leading-4 text-ios-tertiary">{{ clientHint }}</p>
            <div class="mt-2 flex h-52 w-52 shrink-0 items-center justify-center rounded-2xl border border-black/[0.06] bg-white p-2.5 text-center text-xs text-ios-tertiary">
              <div v-if="subQrSvg" class="subscription-qr h-full w-full" role="img" aria-label="订阅二维码" v-html="subQrSvg"></div>
              <span v-else-if="!linkSettled" class="h-full w-full animate-pulse rounded-xl bg-black/[0.05]" aria-hidden="true"></span>
              <span v-else>{{ currentLink ? '链接太长，请直接复制' : subscriptionEmptyHint }}</span>
            </div>
            <div v-if="linkMessage" class="mt-3 text-center text-xs text-ios-secondary">
              <p>{{ linkMessage }}</p>
              <button v-if="linkReadFailed" type="button" class="mt-1 font-semibold text-ios-blue hover:underline" @click="load">重新读取</button>
            </div>
            <p class="mt-3.5 h-10 w-full truncate rounded-xl border border-black/[0.06] bg-white px-3 font-mono text-xs leading-10 text-ios-secondary">{{ currentLink }}</p>
            <button type="button" class="ios-btn-primary mt-2.5 !w-full" :disabled="!currentLink" @click="copyText(currentLink)">复制链接</button>
            <button type="button" class="mt-3 text-xs text-ios-red hover:underline" :disabled="subRotating" @click="rotateConfirmVisible = true">{{ subRotating ? '正在重置…' : '重置订阅链接' }}</button>
          </div>

          <!-- 一键操作 -->
          <div class="grid content-start gap-4">
            <div>
              <h3 class="mb-2 text-xs text-ios-tertiary">续期，现在{{ expiryText }}</h3>
              <div class="grid grid-cols-3 gap-2">
                <button v-for="item in renewals" :key="item.months" type="button" class="ios-btn-secondary !min-w-0 !px-0" :disabled="quickBusy" @click="extendExpiry(item.months)">{{ item.label }}</button>
              </div>
            </div>
            <div>
              <h3 class="mb-2 text-xs text-ios-tertiary">加额度，现在{{ user.trafficLimit ? ` ${quotaText}` : '不限' }}</h3>
              <div class="grid grid-cols-3 gap-2">
                <button v-for="size in [50, 100, 500]" :key="size" type="button" class="ios-btn-secondary !min-w-0 !px-0" :disabled="quickBusy" @click="addQuota(size)">{{ size }} G</button>
              </div>
            </div>
            <div>
              <div class="flex h-10 items-center justify-between text-sm">
                <span>启用</span>
                <AppSwitch :model-value="user.status === 'active'" :disabled="quickBusy" aria-label="启用这个用户" @update:model-value="setActive" />
              </div>
              <div class="flex h-10 items-center justify-between text-sm">
                <span>门户登录</span>
                <AppSwitch :model-value="user.loginEnabled" :disabled="quickBusy" aria-label="允许登录用户门户" @update:model-value="setPortal" />
              </div>
            </div>
            <div class="grid gap-2">
              <button type="button" class="ios-btn-secondary !w-full" @click="resetTrafficVisible = true">清零流量</button>
              <button type="button" class="ios-btn-secondary !w-full" @click="credentialsVisible = true">重置连接密码</button>
              <button type="button" class="ios-btn-secondary !w-full !text-ios-red" @click="removeVisible = true">删除用户</button>
            </div>
          </div>
        </div>

        <!-- 逐项修改 -->
        <div class="mt-5">
          <PanelRow label="自选到期日" :open="section === 'expiry'" @toggle="toggleSection('expiry')">
            <form @submit.prevent="saveSection">
              <label class="block text-xs text-ios-secondary">到期时间（{{ authState.timezone }}，留空为不过期）
                <input v-model="form.expiresLocal" type="datetime-local" class="form-input-base mt-1.5" />
              </label>
              <div class="mt-2.5 flex flex-wrap gap-2">
                <button v-for="item in renewals" :key="item.months" type="button" class="section-chip" @click="form.expiresLocal = extendedExpiry(user, item.months)">加 {{ item.label }}</button>
                <button type="button" class="section-chip" @click="form.expiresLocal = ''">不过期</button>
              </div>
              <button class="ios-btn-primary mt-4" :disabled="saving">保存</button>
            </form>
          </PanelRow>

          <PanelRow label="自定额度和流量重置" :open="section === 'quota'" @toggle="toggleSection('quota')">
            <template #value>{{ resetCycles[user.trafficResetCycle] }}</template>
            <form @submit.prevent="saveSection">
              <div class="grid gap-4 sm:grid-cols-2">
                <label class="block text-xs text-ios-secondary">流量额度（GiB，0 为不限）
                  <input v-model.number="form.trafficGiB" type="number" min="0" max="1000000" step="any" class="form-input-base mt-1.5" />
                </label>
                <label class="block text-xs text-ios-secondary">流量重置
                  <select v-model="form.resetCycle" class="form-input-base mt-1.5">
                    <option v-for="(label, cycle) in resetCycles" :key="cycle" :value="cycle">{{ label }}</option>
                  </select>
                </label>
              </div>
              <button class="ios-btn-primary mt-4" :disabled="saving">保存</button>
            </form>
          </PanelRow>

          <!-- 设备上限 -->
          <PanelRow label="设备上限" :open="section === 'devices'" @toggle="toggleSection('devices')">
            <template #value>
              <span v-if="user.deviceLimit && user.deviceLimitUnsupportedNodes?.length" class="mr-2 text-xs text-amber-700">{{ user.deviceLimitUnsupportedNodes.length }} 台服务器未生效</span>
              {{ user.deviceLimit === 0 ? '不限' : `${user.deviceLimit} 台` }}
            </template>
            <form class="flex flex-wrap items-end gap-3" @submit.prevent="saveSection">
              <label class="block min-w-[12rem] flex-1 text-xs text-ios-secondary">同时在线设备上限（0 为不限）
                <input v-model.number="form.deviceLimit" type="number" min="0" max="100" step="1" class="form-input-base mt-1.5" />
              </label>
              <button class="ios-btn-primary" :disabled="saving">保存</button>
            </form>
            <div class="mt-4 border-t border-black/[0.06] pt-3 text-sm">
              <p v-if="deviceError" class="text-ios-red">在线设备读取失败：{{ deviceError }} <button type="button" class="font-semibold text-ios-blue hover:underline" @click="loadDevices">重新读取</button></p>
              <p v-else-if="!deviceView" class="text-ios-tertiary">正在读取在线设备…</p>
              <template v-else>
                <p>{{ deviceView.onlineDevices === null ? '节点还没有上报在线设备' : `在线 ${deviceView.onlineDevices} 台设备` }}<template v-if="user.onlineConnections !== null">，{{ user.onlineConnections }} 个连接</template></p>
                <p v-if="deviceView.deviceLimit && !deviceView.deviceLimitEnforced" class="mt-1 text-xs text-amber-700">上限在这些服务器上未完全生效：{{ deviceView.deviceLimitUnsupportedNodes.join('、') }}</p>
                <p v-if="deviceView.deviceLimit && deviceView.deviceLimitUdpUnsupportedProtocols?.length" class="mt-1 text-xs text-amber-700">{{ udpUnsupportedText(deviceView.deviceLimitUdpUnsupportedProtocols) }}</p>
                <div v-for="(item, index) in deviceView.items" :key="index" class="mt-1.5 flex justify-between gap-3 text-xs">
                  <span class="truncate font-mono">{{ item.address }}</span>
                  <span :class="['shrink-0', item.allowed ? 'text-ios-tertiary' : 'text-ios-red']">{{ item.allowed ? '允许' : '受限' }}，{{ item.active ? '活跃' : '等待释放' }}</span>
                </div>
                <button v-if="deviceView.items.length" type="button" class="ios-btn-secondary mt-3" :disabled="devicesBusy" @click="resetDeviceOrder">重置设备顺序</button>
              </template>
            </div>
            <details class="mt-3 text-xs leading-relaxed text-ios-tertiary"><summary class="cursor-pointer">限制与隐私</summary><p v-for="help in deviceLimitHelp" :key="help" class="mt-1.5">{{ help }}</p></details>
          </PanelRow>

          <PanelRow label="门户密码和地址" :open="section === 'portal'" @toggle="toggleSection('portal')">
            <form @submit.prevent="saveLogin">
              <div class="flex h-9 items-center justify-between text-sm"><span>允许登录用户门户</span><AppSwitch v-model="loginEnabled" aria-label="允许登录用户门户，保存后生效" /></div>
              <label class="mt-2 block text-xs text-ios-secondary">门户登录密码（留空则保留原密码）
                <input ref="loginPasswordInput" v-model="loginPassword" type="password" autocomplete="new-password" maxlength="128" placeholder="12～128 个字符" class="form-input-base mt-1.5" />
              </label>
              <p class="mt-2 text-xs text-ios-tertiary">关闭登录或换密码后，这个用户已登录的门户会全部退出。连接密码不受影响。</p>
              <div class="mt-3 flex flex-wrap gap-2.5">
                <button class="ios-btn-primary" :disabled="loginBusy">保存</button>
                <button v-if="user.loginEnabled" type="button" class="ios-btn-secondary" :disabled="loginBusy" @click="revokeVisible = true">退出所有登录</button>
              </div>
            </form>
            <div class="mt-4 border-t border-black/[0.06] pt-3">
              <p class="text-xs text-ios-secondary">门户地址，用户用用户名和门户密码登录</p>
              <div class="mt-1.5 flex items-center gap-2 rounded-xl border border-black/[0.06] bg-white py-1 pl-3 pr-1">
                <span class="min-w-0 flex-1 truncate font-mono text-xs text-ios-secondary">{{ portalUrl }}</span>
                <button type="button" class="section-chip" :disabled="!portalEndpointLoaded" @click="copyText(portalUrl)">复制</button>
              </div>
              <div class="mt-3 flex flex-wrap gap-2.5">
                <button v-if="subUrl" type="button" class="ios-btn-secondary" :disabled="!portalEndpointLoaded" @click="copyText(portalShareText(portalUrl, subUrl))">复制门户地址和订阅链接</button>
                <router-link class="ios-btn-secondary" :to="{ path: '/portal-preview', query: { user: user.id } }">预览门户</router-link>
              </div>
            </div>
          </PanelRow>

          <PanelRow label="名称和备注" :open="section === 'account'" @toggle="toggleSection('account')">
            <template #value>{{ user.remark || user.displayName }}</template>
            <form @submit.prevent="saveSection">
              <label class="block text-xs text-ios-secondary">显示名称<input v-model="form.displayName" maxlength="80" class="form-input-base mt-1.5" /></label>
              <label class="mt-3 block text-xs text-ios-secondary">备注<textarea v-model="form.remark" maxlength="300" rows="2" class="form-input-base mt-1.5"></textarea></label>
              <button class="ios-btn-primary mt-4" :disabled="saving">保存</button>
            </form>
          </PanelRow>

          <!-- 可用节点 -->
          <PanelRow label="可用节点" :open="section === 'nodes'" @toggle="toggleSection('nodes')">
            <template #value><template v-if="previewLoaded && !previewFailed">{{ previewItems.length }} 个</template></template>
            <div v-if="previewFailed" class="text-sm text-ios-secondary">
              <p>节点列表读取失败</p>
              <button type="button" class="mt-1 text-xs font-semibold text-ios-blue hover:underline" @click="load">重新读取</button>
            </div>
            <p v-else-if="!previewLoaded" class="text-sm text-ios-tertiary">正在读取可用节点…</p>
            <p v-else-if="!previewItems.length" class="text-sm text-ios-tertiary">没有可用节点，先在节点分组里授权</p>
            <div v-for="item in previewItems" :key="item.inboundId + item.address + item.port" class="flex items-center gap-3 border-t border-black/[0.06] py-2 first:border-t-0">
              <div class="min-w-0 flex-1">
                <p class="truncate text-sm">{{ item.name }}<span v-if="item.kind !== 'inbound'" class="ml-2 text-xs text-ios-tertiary">{{ item.kind === 'relay' ? '中转' : '导入' }}</span></p>
                <p class="truncate font-mono text-xs text-ios-tertiary">{{ item.address.includes(':') ? '[' + item.address + ']' : item.address }}:{{ item.port }}</p>
              </div>
              <ProtocolBadge :protocol="item.protocol" compact />
            </div>
            <router-link to="/proxy/groups" class="mt-2 inline-block text-xs font-semibold text-ios-blue hover:underline">管理节点分组</router-link>
          </PanelRow>

          <!-- 记录 -->
          <PanelRow label="记录" :open="section === 'records'" @toggle="toggleSection('records')">
            <template #value><template v-if="userOperations.length">最近 {{ formatMinute(userOperations[0].timestamp) }}</template></template>
            <div class="flex items-center justify-between text-sm">
              <h3 class="font-semibold">访问</h3>
              <router-link to="/access" class="text-xs font-semibold text-ios-blue hover:underline">完整访问记录</router-link>
            </div>
            <p class="mt-1.5 text-sm text-ios-secondary">
              <template v-if="activity.traffic === 'ready'">今日上行 {{ formatBytes(trafficSummary.uploadBytes, 2) }}，下行 {{ formatBytes(trafficSummary.downloadBytes, 2) }}，采样 {{ trafficSummary.observations }} 次</template>
              <template v-else>{{ activity.traffic === 'reading' ? '正在读取今日流量…' : '今日流量读取失败' }}</template>
            </p>
            <p v-if="choicesError" class="mt-1 text-xs text-ios-red">{{ choicesError }}</p>
            <p v-else-if="usageIncomplete" class="mt-1 text-xs text-amber-700">部分 sing-box 节点仅上报节点总量，其流量不计入用户额度。</p>
            <div v-for="record in recentAccessList" :key="record.id" class="mt-1.5 flex items-center gap-3 text-xs">
              <span class="min-w-0 flex-1 truncate">{{ record.domain || record.target_ip }}</span>
              <ProtocolBadge :protocol="record.inbound_protocol" compact />
              <span v-if="!record.allowed" class="text-ios-red">阻断</span>
              <span class="w-14 shrink-0 text-right tabular-nums text-ios-tertiary">{{ record.bucket ? record.bucket.slice(11, 19) : '刚刚' }}</span>
            </div>
            <p v-if="!recentAccessList.length" class="mt-1.5 text-sm text-ios-tertiary">{{ activity.access === 'reading' ? '正在读取访问记录…' : activity.access === 'failed' ? '访问记录读取失败，刷新页面可重试' : '还没有访问明细' }}</p>

            <div class="mt-4 flex items-center justify-between border-t border-black/[0.06] pt-3 text-sm">
              <h3 class="font-semibold">管理记录</h3>
              <router-link to="/system/operations" class="text-xs font-semibold text-ios-blue hover:underline">所有操作日志</router-link>
            </div>
            <div v-for="operation in userOperations" :key="operation.id" class="mt-2 text-xs sm:flex sm:items-center sm:gap-3">
              <span class="block tabular-nums text-ios-tertiary sm:w-28 sm:shrink-0">{{ formatMinute(operation.timestamp) }}</span>
              <span class="min-w-0 flex-1 break-words text-sm">{{ operation.action }}<span v-if="operation.result !== 'success' && operation.result !== '成功'" class="ml-2 text-xs text-ios-red">{{ operation.result }}</span></span>
              <span class="block text-ios-tertiary sm:shrink-0">{{ operation.operator }}，{{ operation.ip }}</span>
            </div>
            <p v-if="!userOperations.length" class="mt-1.5 text-sm text-ios-tertiary">{{ activity.operations === 'reading' ? '正在读取管理记录…' : activity.operations === 'failed' ? '管理记录读取失败，刷新页面可重试' : '还没有管理记录' }}</p>
          </PanelRow>
        </div>
      </template>
    </div>

    <ConfirmDialog v-model="resetTrafficVisible" title="清零流量" :message="`${name}已用的流量会从 0 重新计算，不能恢复。`" confirm-text="清零" @confirm="submitResetTraffic" />
    <ConfirmDialog v-model="credentialsVisible" title="重置连接密码" :message="`会为${name}换上新的连接密码并自动下发到节点。旧密码失效后，客户端更新订阅才能继续连接。`" confirm-text="重置" @confirm="submitResetPassword" />
    <ConfirmDialog v-model="rotateConfirmVisible" title="重置订阅链接" :message="`${name}现在的订阅链接会立即失效，需要把新链接重新发一次。`" confirm-text="重置" @confirm="doRotateSubscription" />
    <ConfirmDialog v-model="revokeVisible" title="退出所有登录" :message="`${name}在所有设备上都要重新登录门户。`" confirm-text="退出" @confirm="revokeSessions" />
    <ConfirmDialog v-model="removeVisible" title="删除用户" :message="`${name}的设备、连接密码和订阅授权会一起删除，不能恢复。已下发到节点的连接密码约一分钟内撤销。`" confirm-text="删除" @confirm="removeUser" />
    <ConfirmDialog :model-value="!!leaving" title="放弃没保存的修改？" message="刚才改的内容还没有保存。" confirm-text="放弃修改" :is-danger="false" @confirm="leaving?.(true)" @update:model-value="leaving?.(false)" />
  </section>
</template>

<script setup lang="ts">
import { computed, effectScope, nextTick, onMounted, onUnmounted, reactive, ref, watch, type EffectScope, type Ref } from 'vue';
import { instantLoad } from '../../../app/instantLoad';
import { request, forgetPendingGet, APIError, type Page } from '../../../app/apiClient';
import { authState } from '../../../app/auth';
import { showToast } from '../../../app/api';
import { formatBytes } from '../../../app/bytes';
import { deviceLimitHelp, udpUnsupportedText } from '../../../app/deviceLimit';
import { throttleTrailing } from '../../../app/nodeStatusEvents';
import { generateQRCodeSVG } from '../../../app/qrcode';
import { AUTO_SUBSCRIPTION_LABEL, orderedSubscriptionClients, subscriptionClient } from '../../../app/subscriptionClients';
import { formatMinute, localInput, utcInput } from '../../../app/time';
import { accessAPI, accountSummaryPath, accessRecordsPath, type AccessRecord } from '../../access/api';
import { nodeAPI, type NodeView } from '../../nodes/api';
import { settingsAPI } from '../../system/settingsApi';
import { userAPI, type DevicesOnline, type ProxyUser, type UserInput } from '../api';
import { portalAddress, portalShareText } from '../portalLogin';
import { GiB, addMonths, quotaPercent, userInput, userNotice, type UserNotice } from '../userRules';
import AppSwitch from '../../../components/AppSwitch.vue';
import ConfirmDialog from '../../../components/ConfirmDialog.vue';
import ErrorState from '../../../components/ErrorState.vue';
import ProtocolBadge from '../../../components/ProtocolBadge.vue';
import ResourceProgress from '../../../components/ResourceProgress.vue';
import TrafficValue from '../../../components/TrafficValue.vue';
import PanelRow from './PanelRow.vue';
import UserPanelSkeleton from './UserPanelSkeleton.vue';

interface Operation {
  id: number;
  timestamp: string;
  operator: string;
  action: string;
  target: string;
  result: string;
  ip: string;
}

// `listed` is the row the list already has; it is shown until the user has been read.
const props = defineProps<{ userId: string; listed?: ProxyUser }>();
const emit = defineEmits<{ (e: 'updated', user: ProxyUser): void; (e: 'removed', id: string): void }>();
const userId = computed(() => props.userId);

const user = ref<ProxyUser | null>(null);
const allNodes = ref<NodeView[]>([]);
// What the panel's own subscription preview reports: the local node list cannot
// tell why an endpoint is missing, for example a node without a connection
// address (§11.1).
const previewItems = ref<Awaited<ReturnType<typeof userAPI.preview>>['items']>([]);
const previewLoaded = ref(false);
const previewFailed = ref(false);
const error = ref('');
const choicesError = ref('');

const name = computed(() => user.value?.displayName || user.value?.username || '');
const initial = computed(() => Array.from(name.value)[0]?.toUpperCase());
const notice = computed(() => user.value ? userNotice(user.value) : undefined);
const noticeClass: Record<UserNotice['tone'], string> = { danger: 'text-ios-red', warning: 'text-amber-700', muted: 'text-ios-tertiary' };
const quotaText = computed(() => formatGiB(user.value?.trafficLimit ?? 0));
const expiryText = computed(() => {
  const at = user.value?.expiresAt;
  if (!at) return '不过期';
  return Date.parse(at) <= Date.now() ? `已于 ${formatMinute(at)} 到期` : `到 ${formatMinute(at)}`;
});
const resetCycles: Record<ProxyUser['trafficResetCycle'], string> = { none: '不自动重置', monthly: '每月重置（月末自动调整）', '30days': '每 30 天重置' };
function shownGiB(bytes: number) { return +(bytes / GiB).toFixed(3); }
function formatGiB(bytes: number) { return `${shownGiB(bytes)} GiB`; }

// 订阅与二维码
const subUrl = ref('');
const subRotating = ref(false);
const subFormats = ref<{ id: string; url: string }[]>([]);
const linkMessage = ref('');
const linkReadFailed = ref(false);
const linkSettled = ref(false);
const resetProfileRetryRequired = ref(false);
const subscriptionEmptyHint = computed(() => resetProfileRetryRequired.value || linkReadFailed.value ? '重试后可查看' : '重置后可查看');
const loginEnabled = ref(false), loginPassword = ref(''), loginBusy = ref(false), revokeVisible = ref(false);
const loginPasswordInput = ref<HTMLInputElement>();
const defaultFormat = ref('');
const installEndpoint = ref<{ host: string; httpPort: number } | null>(null);
const portalEndpointLoaded = ref(false);
const portalUrl = computed(() => portalEndpointLoaded.value ? portalAddress(installEndpoint.value, window.location.host) : '');
const clientRows = computed(() =>
  orderedSubscriptionClients(subFormats.value.map(f => f.id), defaultFormat.value)
    .map(c => ({ ...c, url: subFormats.value.find(f => f.id === c.format)?.url ?? '' }))
    .filter(c => c.url));
// 空表示不指定格式，由订阅按客户端识别。
const clientFormat = ref('');
const clientHint = computed(() => clientFormat.value
  ? subscriptionClient(clientFormat.value).clients
  : `一般发这个。识别不了客户端时使用${defaultFormat.value ? ` ${subscriptionClient(defaultFormat.value).label}` : '系统默认格式'}`);
const currentLink = computed(() => {
  if (!clientFormat.value) return subUrl.value;
  const path = subFormats.value.find(f => f.id === clientFormat.value)?.url;
  return path ? absoluteLink(path) : '';
});
const subQrSvg = computed(() => {
  if (!currentLink.value) return '';
  // A link too long for a QR code is still there to be copied; the page says so.
  try { return generateQRCodeSVG(currentLink.value, 200); }
  catch { return ''; }
});
async function loadPortalContext(current = userGeneration) {
  await Promise.all([
    settingsAPI.runtimePolicy().then(policy => {
      if (current === userGeneration) defaultFormat.value = policy.policy.subscriptionFormat;
    }).catch(e => { if (current === userGeneration && !invalidateDeniedUser(e)) showToast(`订阅格式设置读取失败：${(e as Error).message}`, 'error'); }),
    settingsAPI.installEndpoint().then(endpoint => {
      if (current === userGeneration) { installEndpoint.value = endpoint; portalEndpointLoaded.value = true; }
    }).catch(e => { if (current === userGeneration && !invalidateDeniedUser(e)) showToast(`门户地址设置读取失败：${(e as Error).message}`, 'error'); })
  ]);
}
function absoluteLink(path: string) { return new URL(path, window.location.origin).href; }
let subscriptionGeneration = 0;
function subscriptionLinkPath(id: string) { return `/users/${id}/subscription-link`; }
function clearSubscription(id: string) {
  subscriptionGeneration++;
  if (id) forgetPendingGet(subscriptionLinkPath(id));
  subUrl.value = ''; subFormats.value = []; linkMessage.value = '';
  linkReadFailed.value = false;
  linkSettled.value = false;
}
async function loadSubscription(id: string, current: number, primary: Promise<ProxyUser | null>) {
  const subscription = ++subscriptionGeneration;
  const isCurrent = () => current === userGeneration && subscription === subscriptionGeneration;
  try {
    const link = await request<{ path: string; formats: { id: string; url: string }[] }>(subscriptionLinkPath(id));
    if (!(await primary) || !isCurrent()) return;
    subUrl.value = absoluteLink(link.path); subFormats.value = link.formats; linkMessage.value = '';
    if (clientFormat.value && !link.formats.some(format => format.id === clientFormat.value)) clientFormat.value = '';
    linkReadFailed.value = false;
  } catch (e) {
    if (!isCurrent() || invalidateDeniedUser(e)) return;
    if (e instanceof APIError && (e.status === 404 || e.code === 'link_not_recoverable')) {
      clearSubscription(id);
      linkMessage.value = e.code === 'link_not_recoverable' ? '重置后可查看' : '尚无订阅链接，请重置以创建';
      return;
    }
    linkMessage.value = (e as Error).message;
    linkReadFailed.value = true;
  } finally {
    if (current === userGeneration) linkSettled.value = true;
  }
}
async function saveLogin() {
  await writeUser(u => userAPI.setLogin(u.id, loginEnabled.value, loginPassword.value || undefined), async () => {
    loginPassword.value = '';
    showToast('门户设置已保存');
    await load();
  }, loginBusy);
}
async function revokeSessions() {
  await writeUser(u => request(`/users/${u.id}/sessions`, 'DELETE'), () => {
    revokeVisible.value = false;
    showToast('已退出所有门户登录');
  }, loginBusy);
}

// 流量历史统计与访问
const trafficSummary = ref<{ uploadBytes: number; downloadBytes: number; observations: number }>({
  uploadBytes: 0,
  downloadBytes: 0,
  observations: 0
});
const recentAccessList = ref<AccessRecord[]>([]);

// 管理记录
const userOperations = ref<Operation[]>([]);
// Nothing is reported as empty or zero before its read has succeeded.
const activity = reactive<Record<'traffic' | 'access' | 'operations', 'reading' | 'ready' | 'failed'>>({ traffic: 'reading', access: 'reading', operations: 'reading' });
const usageIncomplete = computed(() => {
  const used = new Set(previewItems.value.map(item => item.nodeId));
  return allNodes.value.some(node => used.has(node.id) && node.capabilities?.core_name === 'sing-box' && !node.capabilities?.singbox_user_stats);
});

// 点一下就生效的操作，都可以撤销
const renewals = [{ months: 1, label: '1 个月' }, { months: 3, label: '3 个月' }, { months: 12, label: '1 年' }];
const quickBusy = ref(false);
// An expired or unlimited account is extended from now.
function extendedExpiry(account: ProxyUser, months: number) {
  const from = Math.max(Date.now(), account.expiresAt ? Date.parse(account.expiresAt) : 0);
  return addMonths(localInput(new Date(from).toISOString()), months);
}
async function changeUser(change: (account: ProxyUser) => Partial<UserInput>, message: (saved: ProxyUser) => string) {
  await writeUser(async account => {
    const changes = change(account);
    const before = Object.fromEntries(Object.keys(changes).map(key => [key, account[key as keyof ProxyUser]])) as Partial<UserInput>;
    return { before, saved: await userAPI.save(account.id, userInput(account, changes)) };
  }, ({ id }, { before, saved }) => {
    adoptUser(saved);
    showToast(message(saved), 'success', undefined, { label: '撤销', run: () => undo(id, async latest => { await userAPI.save(id, userInput(latest, before)); }) });
  }, quickBusy);
}
function extendExpiry(months: number) {
  return changeUser(account => ({ expiresAt: utcInput(extendedExpiry(account, months)) }), saved => `已续期到 ${formatMinute(saved.expiresAt)}`);
}
function addQuota(size: number) {
  // Without a quota the new one leaves this much on top of what is already used.
  return changeUser(account => ({ trafficLimit: (account.trafficLimit || Math.ceil(account.usedTraffic / GiB) * GiB) + size * GiB }), saved => `额度改为 ${formatGiB(saved.trafficLimit)}`);
}
function setActive(active: boolean) {
  return changeUser(() => ({ status: active ? 'active' : 'disabled' }), () => active ? '已启用' : '已禁用，这个用户的连接会断开');
}
async function setPortal(enabled: boolean) {
  await writeUser(async account => {
    try { await userAPI.setLogin(account.id, enabled); return true; }
    catch (e) {
      // The only request the panel refuses here is opening the login before a password exists.
      if (enabled && e instanceof APIError && e.status === 400) return false;
      throw e;
    }
  }, async (account, changed) => {
    if (!changed) {
      if (section.value !== 'portal' && !(await openSection('portal'))) return;
      loginEnabled.value = true;
      showToast('第一次开放门户登录，先设置一个密码', 'info');
      await nextTick();
      loginPasswordInput.value?.focus();
      return;
    }
    if (user.value) { loginEnabled.value = enabled; adoptUser({ ...user.value, loginEnabled: enabled }); }
    showToast(enabled ? '已开放门户登录' : '已关闭门户登录，已登录的门户会退出', 'success', undefined,
      { label: '撤销', run: () => undo(account.id, async () => { await userAPI.setLogin(account.id, !enabled); }) });
  }, quickBusy);
}
// The user may have changed, or another one may be open, since the button was pressed.
async function undo(id: string, restore: (latest: ProxyUser) => Promise<void>) {
  try {
    await restore(await userAPI.get(id));
    const saved = await userAPI.get(id);
    if (id === userId.value && user.value) {
      if (!editingLogin()) loginEnabled.value = saved.loginEnabled;
      adoptUser(saved);
    } else emit('updated', saved);
    showToast('已撤销');
  } catch (e) { showToast(`撤销失败：${(e as Error).message}`, 'error'); }
}

// 逐项修改：一次展开一项，没保存就离开会先问
type Section = '' | 'expiry' | 'quota' | 'devices' | 'portal' | 'account' | 'nodes' | 'records';
const section = ref<Section>('');
const saving = ref(false);
function emptyForm() { return { expiresLocal: '', trafficGiB: 0, resetCycle: 'none' as ProxyUser['trafficResetCycle'], deviceLimit: 0, displayName: '', remark: '' }; }
const form = reactive(emptyForm());
const formShown = ref(JSON.stringify(form));
const dirty = computed(() => JSON.stringify(form) !== formShown.value || !!loginPassword.value || editingLogin());
function editingLogin() { return !!user.value && loginEnabled.value !== user.value.loginEnabled; }
function fillFields() {
  const account = user.value;
  Object.assign(form, account ? {
    expiresLocal: localInput(account.expiresAt), trafficGiB: shownGiB(account.trafficLimit), resetCycle: account.trafficResetCycle,
    deviceLimit: account.deviceLimit, displayName: account.displayName, remark: account.remark
  } : emptyForm());
  formShown.value = JSON.stringify(form);
}
function fillForm() {
  fillFields();
  loginEnabled.value = user.value?.loginEnabled ?? false;
  loginPassword.value = '';
}
const leaving = ref<((leave: boolean) => void) | null>(null);
async function canLeave() {
  if (!dirty.value) return true;
  leaving.value?.(false);
  const leave = await new Promise<boolean>(resolve => {
    leaving.value = answer => { leaving.value = null; resolve(answer); };
  });
  if (leave) fillForm();
  return leave;
}
async function openSection(next: Section) {
  if (!(await canLeave())) return false;
  section.value = next;
  fillForm();
  if (next === 'devices') void loadDevices();
  return true;
}
function toggleSection(next: Section) { return openSection(section.value === next ? '' : next); }
function sectionChanges(account: ProxyUser): Partial<UserInput> {
  switch (section.value) {
    // The input has no seconds, and the quota is shown rounded: an untouched value stays exact.
    case 'expiry': return { expiresAt: form.expiresLocal === localInput(account.expiresAt) ? account.expiresAt : utcInput(form.expiresLocal) };
    case 'quota':
      if (typeof form.trafficGiB !== 'number' || form.trafficGiB < 0) throw new Error('流量额度须为 0 或更大的数');
      return { trafficLimit: form.trafficGiB === shownGiB(account.trafficLimit) ? account.trafficLimit : Math.round(form.trafficGiB * GiB), trafficResetCycle: form.resetCycle };
    case 'devices':
      if (!Number.isInteger(form.deviceLimit) || form.deviceLimit < 0 || form.deviceLimit > 100) throw new Error('设备上限须为 0～100 的整数');
      return { deviceLimit: form.deviceLimit };
    case 'account': return { displayName: form.displayName, remark: form.remark };
    default: return {};
  }
}
async function saveSection() {
  await writeUser(async account => userAPI.save(account.id, userInput(account, sectionChanges(account))), (_, saved) => {
    adoptUser(saved);
    fillForm();
    showToast('已保存');
    if (section.value === 'devices') void loadDevices();
  }, saving);
}

// 在线设备
const deviceView = ref<DevicesOnline>(), deviceError = ref(''), devicesBusy = ref(false);
async function loadDevices() {
  const id = userId.value, lifetime = userLifetime;
  deviceError.value = '';
  try {
    const view = await userAPI.devicesOnline(id);
    if (lifetime === userLifetime && id === userId.value) deviceView.value = view;
  } catch (e) {
    if (lifetime === userLifetime && id === userId.value && !invalidateDeniedUser(e)) deviceError.value = (e as Error).message;
  }
}
async function resetDeviceOrder() {
  await writeUser(account => userAPI.resetDevicesOnline(account.id), (_, view) => {
    deviceView.value = view;
    showToast('设备顺序已重置');
  }, devicesBusy);
}

// 需要确认的操作
const credentialsVisible = ref(false), resetTrafficVisible = ref(false), rotateConfirmVisible = ref(false), removeVisible = ref(false);

async function submitResetPassword() {
  // Old credentials stop working after the nodes apply the automatic revision.
  await writeUser(u => userAPI.resetCredentials(u.id), async ({ id }) => {
    clearSubscription(id);
    clearPreview(id);
    showToast('连接密码已重置，节点应用新配置后旧密码失效');
    credentialsVisible.value = false;
    const current = userGeneration;
    const primary = confirmPrimaryAfterReset(id, current);
    void loadPreview(id, current, primary);
    await loadSubscription(id, current, primary);
  });
}

async function submitResetTraffic() {
  await writeUser(u => userAPI.resetTraffic(u.id), async u => {
    showToast(`${u.displayName || u.username}的流量已清零`);
    resetTrafficVisible.value = false;
    await load();
  });
}

async function doRotateSubscription() {
  await writeUser(u => userAPI.rotateToken(u.id), async ({ id }) => {
    clearSubscription(id);
    rotateConfirmVisible.value = false;
    showToast('订阅链接已重置，旧链接已失效');
    const current = userGeneration;
    await loadSubscription(id, current, confirmPrimaryAfterReset(id, current));
  }, subRotating, '重置订阅失败：');
}

async function removeUser() {
  await writeUser(u => userAPI.delete(u.id), ({ id }) => {
    invalidateUser();
    showToast('用户已删除');
    emit('removed', id);
  });
}

async function copyText(text: string) {
  if (!text) return;
  try {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      await navigator.clipboard.writeText(text);
    } else {
      const el = document.createElement('textarea');
      el.value = text;
      document.body.appendChild(el);
      el.select();
      document.execCommand('copy');
      document.body.removeChild(el);
    }
    showToast('已复制到剪贴板');
  } catch {
    showToast('复制失败，请手动选择复制', 'error');
  }
}

// 主数据加载
async function readPages<T>(fetchPage: (page: number) => Promise<{ items: T[]; total: number }>): Promise<{ items: T[] }> {
  const first = await fetchPage(1), items = [...first.items];
  for (let page = 2; items.length < first.total; page++) {
    const next = await fetchPage(page);
    if (!next.items.length) throw new Error('服务器分页读取不完整');
    items.push(...next.items);
  }
  return { items };
}
let userGeneration = 0;
let userLifetime = 0;
let activityGeneration = 0;
let previewGeneration = 0;
// Raised when a write returned the user, so that a read started before it cannot bring the old values back.
let profileVersion = 0;
let activeUserId = '';
let loadingUser = false;
const noPrimaryUser = Promise.resolve(null);
let primaryUserRead: Promise<ProxyUser | null> = noPrimaryUser;
const userOperationReadPaths = new Set<string>();

function adoptUser(saved: ProxyUser) {
  profileVersion++;
  user.value = saved;
  loadActivity(saved.id, userGeneration, Promise.resolve(saved));
}

async function writeUser<T>(write: (account: ProxyUser) => Promise<T>, saved: (account: ProxyUser, result: T) => void | Promise<void>, busy?: Ref<boolean>, errorPrefix = '') {
  const account = user.value;
  if (!account) return;
  const lifetime = userLifetime;
  const isCurrent = () => lifetime === userLifetime && account.id === userId.value;
  if (busy) busy.value = true;
  try {
    const result = await write(account);
    if (isCurrent()) await saved(account, result);
  } catch (e) {
    if (isCurrent() && !invalidateDeniedUser(e)) showToast(`${errorPrefix}${(e as Error).message}`, 'error');
  } finally {
    if (busy && isCurrent()) busy.value = false;
  }
}

function clearPreview(id: string) {
  previewGeneration++;
  if (id) forgetPendingGet(`/users/${id}/subscription-preview`);
  previewItems.value = [];
  previewLoaded.value = false;
  previewFailed.value = false;
}

function invalidateUser(message = '') {
  userLifetime++;
  userGeneration++;
  loadingUser = false;
  primaryUserRead = noPrimaryUser;
  resetProfileRetryRequired.value = false;
  const id = activeUserId;
  activeUserId = '';
  if (id) {
    forgetPendingGet(`/users/${id}`);
    forgetPendingGet(accountSummaryPath({ userId: id }));
    forgetPendingGet(accessRecordsPath({ userId: id }, 1));
    for (const path of userOperationReadPaths) forgetPendingGet(path);
    userOperationReadPaths.clear();
  }
  clearSubscription(id);
  clearPreview(id);
  user.value = null;
  section.value = '';
  fillForm();
  leaving.value?.(false);
  credentialsVisible.value = false;
  resetTrafficVisible.value = false;
  revokeVisible.value = false;
  rotateConfirmVisible.value = false;
  removeVisible.value = false;
  saving.value = false;
  quickBusy.value = false;
  loginBusy.value = false;
  devicesBusy.value = false;
  subRotating.value = false;
  deviceView.value = undefined;
  deviceError.value = '';
  defaultFormat.value = '';
  installEndpoint.value = null;
  portalEndpointLoaded.value = false;
  allNodes.value = [];
  choicesError.value = '';
  trafficSummary.value = { uploadBytes: 0, downloadBytes: 0, observations: 0 };
  recentAccessList.value = []; userOperations.value = [];
  activity.traffic = activity.access = activity.operations = 'reading';
  error.value = message;
}

function invalidateDeniedUser(e: unknown, primary = false) {
  if (!(e instanceof APIError) || (e.status !== 401 && e.status !== 403 && !(primary && e.status === 404))) return false;
  invalidateUser(e.message);
  return true;
}

function observeUserDenial(isCurrent: () => boolean) {
  return (e: unknown): never => {
    if (isCurrent()) invalidateDeniedUser(e);
    throw e;
  };
}

async function loadPrimaryUser(id: string, current: number, purpose: 'page' | 'status' | 'reset' = 'page') {
  const version = profileVersion;
  try {
    const result = await userAPI.get(id);
    if (current !== userGeneration) return null;
    if (version === profileVersion) {
      const keepLogin = !!user.value && loginEnabled.value !== user.value.loginEnabled;
      user.value = result;
      if (!keepLogin) loginEnabled.value = result.loginEnabled;
    }
    if (purpose === 'page') resetProfileRetryRequired.value = false;
    if (!resetProfileRetryRequired.value) error.value = '';
    return result;
  } catch (e) {
    if (current === userGeneration && !invalidateDeniedUser(e, true)) {
      const message = (e as Error).message;
      if (purpose === 'status') showToast(`用户状态刷新失败：${message}`, 'error');
      else if (purpose === 'reset' || resetProfileRetryRequired.value) {
        resetProfileRetryRequired.value = true;
        error.value = `无法确认用户资料（${message}）。点击重试可重新读取新订阅数据。`;
      } else error.value = message;
    }
    return null;
  } finally {
    if (current === userGeneration) loadingUser = false;
  }
}

async function confirmPrimaryAfterReset(id: string, current: number): Promise<ProxyUser | null> {
  const previous = primaryUserRead;
  const confirmed = await previous;
  if (current !== userGeneration) return null;
  if (previous !== primaryUserRead) return confirmPrimaryAfterReset(id, current);
  if (confirmed) return confirmed;
  loadingUser = true;
  const primary = primaryUserRead = loadPrimaryUser(id, current, 'reset');
  return primary;
}

async function loadPreview(id: string, current: number, primary: Promise<ProxyUser | null>) {
  const preview = ++previewGeneration;
  const isCurrent = () => current === userGeneration && preview === previewGeneration;
  try {
    const result = await userAPI.preview(id);
    if (!(await primary) || !isCurrent()) return;
    previewItems.value = result.items;
    previewFailed.value = false;
    previewLoaded.value = true;
  } catch (e) {
    if (!isCurrent() || invalidateDeniedUser(e)) return;
    previewFailed.value = true;
    previewLoaded.value = true;
  }
}

async function load() {
  const id = userId.value;
  if (!id) return;
  if (activeUserId !== id) {
    invalidateUser();
    if (props.listed?.id === id) { user.value = props.listed; fillForm(); }
  }
  activeUserId = id;
  const current = ++userGeneration;
  loadingUser = true;
  if (!resetProfileRetryRequired.value) error.value = '';
  choicesError.value = '';
  const primary = primaryUserRead = loadPrimaryUser(id, current);
  void loadPortalContext(current);
  void loadSubscription(id, current, primary);
  void loadPreview(id, current, primary);
  loadActivity(id, current, primary);
  const denied = observeUserDenial(() => current === userGeneration);
  const choices = readPages(page => nodeAPI.choices(page, '', 100)).catch(denied).then(result => {
    if (current === userGeneration) allNodes.value = result.items;
  }).catch(e => {
    if (current === userGeneration) choicesError.value = `服务器信息读取失败：${(e as Error).message}`;
  });
  await Promise.all([primary, choices]);
}

function loadActivity(id: string, current: number, primary: Promise<ProxyUser | null>) {
  const generation = ++activityGeneration;
  const isCurrent = () => current === userGeneration && generation === activityGeneration;
  const failed = (part: string, key: keyof typeof activity, e: unknown) => {
    if (!isCurrent() || invalidateDeniedUser(e)) return;
    if (activity[key] === 'reading') activity[key] = 'failed';
    showToast(`${part}读取失败：${(e as Error).message}`, 'error');
  };
  void accessAPI.accounts({ userId: id }).then(async summary => {
    if (!(await primary) || !isCurrent()) return;
    trafficSummary.value = {
      uploadBytes: summary.uploadBytes || 0,
      downloadBytes: summary.downloadBytes || 0,
      observations: summary.observations || 0
    };
    activity.traffic = 'ready';
  }).catch(e => failed('流量记录', 'traffic', e));

  void accessAPI.list({ userId: id }, 1).then(async res => {
    if (!(await primary) || !isCurrent()) return;
    recentAccessList.value = res.items.slice(0, 10);
    activity.access = 'ready';
  }).catch(e => failed('访问记录', 'access', e));

  // 操作记录需要主资料中的用户名。
  void primary.then(async u => {
    if (!u || !isCurrent()) return;
    const paths = [u.username, u.id].map(keyword => `/operations?page=1&pageSize=10&keyword=${encodeURIComponent(keyword)}`);
    for (const path of paths) userOperationReadPaths.add(path);
    const denied = observeUserDenial(isCurrent);
    const [res1, res2] = await Promise.all(paths.map(path => request<Page<Operation>>(path).catch(denied)));
    if (!isCurrent()) return;
    const map = new Map<number, Operation>();
    for (const it of res1.items) map.set(it.id, it);
    for (const it of res2.items) map.set(it.id, it);
    const merged = Array.from(map.values());
    merged.sort((a, b) => new Date(b.timestamp).getTime() - new Date(a.timestamp).getTime());
    userOperations.value = merged.slice(0, 10);
    activity.operations = 'ready';
  }).catch(e => failed('操作记录', 'operations', e));
}

async function refreshUserStatus() {
  if (document.hidden || loadingUser || !user.value) return;
  const current = userGeneration;
  const id = user.value.id;
  loadingUser = true;
  const primary = primaryUserRead = loadPrimaryUser(id, current, 'status');
  if (await primary && current === userGeneration) loadActivity(id, current, primary);
}
const refreshStatus = throttleTrailing(() => { void refreshUserStatus(); }, 5000);
function visibilityChanged() { if (!document.hidden) refreshStatus(); }

// Another user takes over the panel; the one before leaves nothing behind.
let opening: EffectScope | undefined;
function open() {
  opening?.stop();
  opening = effectScope(true);
  opening.run(() => { void instantLoad(load, () => dirty.value); });
}
watch(userId, id => { if (activeUserId && activeUserId !== id) invalidateUser(); }, { flush: 'sync' });
watch(userId, open);
watch(() => user.value, account => {
  // Input that was started stays; anything else follows the user.
  if (JSON.stringify(form) === formShown.value) fillFields();
  if (account) emit('updated', account);
}, { flush: 'sync' });
watch(() => authState.currentUser?.role, (role, previous) => {
  if (previous === 'Owner' && role !== 'Owner') invalidateUser('当前账号没有执行此操作的权限。');
}, { flush: 'sync' });
defineExpose({ canLeave });
onMounted(() => {
  open();
  document.addEventListener('visibilitychange', visibilityChanged);
  window.addEventListener('proxy-system-alert', refreshStatus);
});
onUnmounted(() => {
  opening?.stop();
  invalidateUser(); refreshStatus.cancel();
  document.removeEventListener('visibilitychange', visibilityChanged);
  window.removeEventListener('proxy-system-alert', refreshStatus);
});
</script>

<style scoped>
.subscription-qr :deep(svg) {
  display: block;
  width: 100%;
  height: 100%;
  box-shadow: none;
}
.section-chip {
  flex-shrink: 0;
  border: 1px solid rgba(0, 0, 0, 0.08);
  border-radius: 0.625rem;
  background: #fff;
  padding: 0.25rem 0.75rem;
  font-size: 0.75rem;
  line-height: 1.25rem;
  color: #1d1d1f;
}
.section-chip:hover:not(:disabled) { background: #fafafa; border-color: rgba(0, 0, 0, 0.2); }
</style>
