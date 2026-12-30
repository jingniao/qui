<template>
  <section class="panel-card divide-y divide-black/[0.05] text-sm">
    <ErrorState v-if="error" class="mx-6" :message="error" @retry="reload" />
    <template v-else-if="saved">
      <div class="space-y-4 px-6 pb-5 pt-4">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <h3 class="text-base font-semibold leading-normal">证书</h3>
          <button v-if="issuingReady" type="button" class="ios-btn-primary" @click="openRequest">申请证书</button>
        </div>
        <p v-if="!issuingReady" class="text-xs text-ios-secondary">请先填写并保存下面的 ACME 邮箱和 Cloudflare Token，再申请证书。</p>
        <p v-if="listError" role="alert" class="text-sm text-ios-red">{{ listError }}</p>
        <p v-if="!certificates.length" class="text-xs text-gray-500">还没有证书。</p>
        <ul v-else class="space-y-3">
          <li v-for="item in certificates" :key="item.id" class="rounded-2xl border border-black/[0.08] p-4 space-y-2">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <span class="font-mono break-all">{{ item.domains.join('、') }}</span>
              <span :class="['rounded px-2 py-0.5 text-xs font-medium', badgeClass(item.status)]">{{ CERTIFICATE_STATUS_LABELS[item.status] }}</span>
            </div>
            <p v-if="item.notAfter" class="text-xs text-gray-500">到期：{{ formatTime(item.notAfter) }}</p>
            <p v-if="item.lastErrorText" role="alert" class="text-xs text-ios-red">{{ item.lastErrorText }}</p>
            <div class="flex flex-wrap items-center justify-between gap-2">
              <span v-if="item.usedBy.length" class="text-xs text-gray-500">使用中：{{ item.usedBy.map(use => use.name).join('、') }}</span>
              <span v-else class="text-xs text-gray-500">未被入站使用</span>
              <span class="flex items-center gap-2">
                <button v-if="item.status === 'valid' || item.status === 'failed'" class="ios-btn-secondary" :disabled="busyId === item.id" @click="renew(item)">续期</button>
                <button v-if="!item.usedBy.length" class="ios-btn-secondary text-ios-red" :disabled="busyId === item.id" @click="deleting = item">删除</button>
              </span>
            </div>
          </li>
        </ul>
      </div>
      <SettingRow v-slot="{ id }" label="ACME 邮箱"><input :id="id" v-model.trim="form.email" type="email" maxlength="254" placeholder="admin@example.com" class="form-input-base min-w-0 !w-60" /></SettingRow>
      <SettingRow v-slot="{ id }" label="CA 环境" help="测试环境签发的证书不受信任，只用于先试一遍流程。"><select :id="id" v-model="form.directory" class="form-input-base min-w-0 !w-60"><option value="production">正式（Let's Encrypt）</option><option value="staging">测试（staging）</option></select></SettingRow>
      <SettingRow v-slot="{ id }" label="自动发布时段" :help="`按系统时区 ${timezone}，不含结束的整点。续期后的证书在这个时段自动发布到节点；发布会重启该节点全部核心，现有连接会短暂中断。`">
        <select :id="id" v-model.number="form.deployStartHour" aria-label="自动发布开始" class="form-input-base min-w-0 !w-28"><option v-for="hour in hours" :key="hour" :value="hour">{{ hourText(hour) }}</option></select>至
        <select v-model.number="form.deployEndHour" aria-label="自动发布结束" class="form-input-base min-w-0 !w-28"><option v-for="hour in hours" :key="hour" :value="hour">{{ hourText(hour) }}</option></select>
      </SettingRow>
      <SettingRow v-slot="{ id }" label="Cloudflare Token" :help="`${cloudflareText}。\n在 Cloudflare 创建只授予「区域 → DNS → 编辑」权限的 API Token，不要使用 Global API Key。Token 加密保存，不会再显示。`">
        <button v-if="saved.cloudflare.configured" type="button" class="shrink-0 font-medium text-ios-red hover:underline" :disabled="saving" @click="clearConfirmation = true">清除</button>
        <input :id="id" v-model="form.token" type="password" autocomplete="off" maxlength="256" :placeholder="saved.cloudflare.configured ? '已设置，粘贴新的可替换' : '未设置'" class="form-input-base min-w-0 !w-60" />
      </SettingRow>
      <SettingSave :dirty="dirty" :saving="saving" :error="formError" @save="save()" @reset="fill(saved); formError = ''" />
    </template>
    <ConfirmDialog v-model="clearConfirmation" title="清除 Cloudflare Token" message="清除后不能再申请或续期证书，已签发的证书继续有效。" warning-details="自动申请的证书到期前须重新保存 Token，否则无法续期。" confirm-text="确认清除" @confirm="save('')" />
    <ConfirmDialog :model-value="!!deleting" title="删除证书" :message="`确认删除证书 ${deleting?.domains.join('、') || ''}？`" confirm-text="确认删除" @update:model-value="deleting = null" @confirm="removeCertificate" />
    <AppDialog v-model="requesting" title="申请证书" max-width="md">
      <div class="space-y-4 text-sm">
        <label class="block">域名（每行一个）
          <textarea v-model="domainText" rows="4" placeholder="node.example.com&#10;*.example.com" class="form-input-base mt-2 font-mono" />
          <span class="block text-xs text-gray-500 mt-1">1～10 个域名，可带前导 *.（通配）；域名须在 Cloudflare 账号的某个区域下。</span>
        </label>
        <label class="block"><input v-model="autoDns" type="checkbox" /> 自动把域名解析到节点</label>
        <label v-if="autoDns" class="block">节点
          <select v-model="dnsNodeId" class="form-input-base mt-2"><option value="" disabled>请选择节点</option><option v-for="node in dnsNodes" :key="node.id" :value="node.id">{{ node.name }}（{{ node.publicIp }}）</option></select>
          <span class="block text-xs text-gray-500 mt-1">会在 Cloudflare 写入 A/AAAA 记录并关闭代理（灰云）</span>
        </label>
        <p v-if="requestError" role="alert" class="text-sm text-ios-red">{{ requestError }}</p>
      </div>
      <template #footer>
        <button type="button" class="ios-dialog-btn-secondary" @click="requesting = false">取消</button>
        <button type="button" class="ios-dialog-btn-primary" :disabled="requestBusy" @click="submitRequest">{{ requestBusy ? '提交中…' : '申请' }}</button>
      </template>
    </AppDialog>
  </section>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue';
import { authState, formatTime } from '../../../app/auth';
import { showToast } from '../../../app/api';
import { choices } from '../../proxy/api';
import { nodeAPI, type NodeView } from '../../nodes/api';
import ErrorState from '../../../components/ErrorState.vue';
import ConfirmDialog from '../../../components/ConfirmDialog.vue';
import AppDialog from '../../../components/AppDialog.vue';
import SettingRow from '../../../components/SettingRow.vue';
import SettingSave from '../../../components/SettingSave.vue';
import { CERTIFICATE_STATUS_LABELS, certificatesAPI, certificatesInProgress, deployWindowError, parseDomainLines, type CertificateSettings, type CertificateStatus, type ManagedCertificate } from '../certificatesApi';

// Tells the settings drawer that the first read has answered or failed.
const emit = defineEmits<{ (e: 'settled'): void }>();
const timezone = computed(() => authState.timezone);
const hours = Array.from({ length: 24 }, (_, hour) => hour);
const hourText = (hour: number) => `${String(hour).padStart(2, '0')}:00`;
const saved = ref<CertificateSettings | null>(null), saving = ref(false), error = ref(''), formError = ref('');
const form = reactive({ email: '', directory: 'production' as 'production' | 'staging', deployStartHour: 3, deployEndHour: 6, token: '' });
const certificates = ref<ManagedCertificate[]>([]), listError = ref(''), busyId = ref('');
const clearConfirmation = ref(false), deleting = ref<ManagedCertificate | null>(null);
const requesting = ref(false), requestBusy = ref(false), requestError = ref(''), domainText = ref(''), autoDns = ref(false), dnsNodeId = ref('');
const dnsNodes = ref<NodeView[]>([]);
let disposed = false, timer = 0;

const cloudflareText = computed(() => {
  const status = saved.value?.cloudflare;
  return status?.configured ? `已设置（末 4 位 ${status.last4}，验证于 ${formatTime(status.verifiedAt)}）` : '未设置';
});
// The saved values decide whether issuing can start, not the unsaved form.
const issuingReady = computed(() => !!saved.value?.email && !!saved.value.cloudflare.configured);
const badgeClass = (status: CertificateStatus) => status === 'failed' ? 'bg-ios-red/10 text-ios-red' : 'badge-plain';

const dirty = computed(() => !!saved.value && (!!form.token || (['email', 'directory', 'deployStartHour', 'deployEndHour'] as const).some(key => form[key] !== saved.value![key])));
function fill(result: CertificateSettings) {
  saved.value = result;
  Object.assign(form, { email: result.email, directory: result.directory, deployStartHour: result.deployStartHour, deployEndHour: result.deployEndHour, token: '' });
}
async function loadSettings() {
  try { fill(await certificatesAPI.settings()); error.value = ''; }
  catch (e) { error.value = (e as Error).message; }
}
async function loadList() {
  try {
    const items = await certificatesAPI.list();
    if (disposed) return;
    certificates.value = items; listError.value = '';
  } catch (e) { if (!disposed) listError.value = (e as Error).message; }
  schedulePoll();
}
// Issuance runs in the background and is not pushed over SSE, so the list is polled
// while a certificate is moving and the page is visible.
function schedulePoll() {
  window.clearTimeout(timer);
  if (disposed || !certificatesInProgress(certificates.value)) return;
  timer = window.setTimeout(() => { if (document.visibilityState === 'visible') void loadList(); else schedulePoll(); }, 5000);
}
function reload() { void Promise.all([loadSettings(), loadList()]).finally(() => emit('settled')); }

// token undefined keeps the stored one, '' clears it, a typed value replaces it.
async function save(clearToken?: ''): Promise<void> {
  if (saving.value || !saved.value) return;
  const windowError = deployWindowError(form.deployStartHour, form.deployEndHour);
  if (windowError) { formError.value = windowError; return; }
  const cloudflareToken = clearToken ?? (form.token.trim() || undefined);
  saving.value = true; formError.value = '';
  try {
    fill(await certificatesAPI.saveSettings({ email: form.email, directory: form.directory, deployStartHour: form.deployStartHour, deployEndHour: form.deployEndHour, cloudflareToken, expectedRevision: saved.value.revision }));
    showToast('证书设置已保存');
  } catch (e) {
    formError.value = (e as Error).message;
    if ((e as { status?: number }).status === 409 && (e as { code?: string }).code === 'settings_conflict') void loadSettings();
  } finally { saving.value = false; }
}

function openRequest() {
  domainText.value = ''; autoDns.value = false; dnsNodeId.value = ''; requestError.value = '';
  requesting.value = true;
  void choices((page, size) => nodeAPI.list(page, '', false, size)).then(nodes => { dnsNodes.value = nodes.filter(node => !node.deletedAt && node.publicIp); }, () => { dnsNodes.value = []; });
}
async function submitRequest() {
  const domains = parseDomainLines(domainText.value);
  if (!domains.length) { requestError.value = '请至少填写一个域名'; return; }
  if (autoDns.value && !dnsNodeId.value) { requestError.value = '请选择要解析到的节点'; return; }
  requestBusy.value = true; requestError.value = '';
  try {
    await certificatesAPI.create(domains, autoDns.value, dnsNodeId.value);
    requesting.value = false;
    showToast('已提交证书申请');
    await loadList();
  } catch (e) { requestError.value = (e as Error).message; }
  finally { requestBusy.value = false; }
}
async function renew(item: ManagedCertificate) {
  busyId.value = item.id;
  try { await certificatesAPI.renew(item.id); showToast('已提交续期'); await loadList(); }
  catch (e) { showToast((e as Error).message, 'error'); }
  finally { busyId.value = ''; }
}
async function removeCertificate() {
  const item = deleting.value;
  if (!item) return;
  busyId.value = item.id;
  try { await certificatesAPI.remove(item.id); showToast('证书已删除'); await loadList(); }
  catch (e) { showToast((e as Error).message, 'error'); await loadList(); }
  finally { busyId.value = ''; deleting.value = null; }
}
onMounted(reload);
onUnmounted(() => { disposed = true; window.clearTimeout(timer); });
</script>
