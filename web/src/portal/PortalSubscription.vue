<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { orderedSubscriptionClients, AUTO_SUBSCRIPTION_LABEL } from '../app/subscriptionClients';
import { showToast } from '../app/api';
import AppDialog from '../components/AppDialog.vue';
import ConfirmDialog from '../components/ConfirmDialog.vue';
import ToastContainer from '../components/ToastContainer.vue';
import PortalRouting from './PortalRouting.vue';
import SubscriptionLinkButton from './SubscriptionLinkButton.vue';
import { portalAPI, type RoutingCards, type Subscription } from './api';

const props = defineProps<{ subscription: Subscription; routing?: RoutingCards; preview?: boolean }>();
const emit = defineEmits<{ update: [Subscription] }>();
const busy = ref(false), resetVisible = ref(false), helpVisible = ref(false);
const visible = ref(false), selected = ref(''), format = ref(''), qr = ref(''), qrOpen = ref(false);
const profile = computed(() => props.routing?.library.profiles.find(p => p.id === selected.value));
const available = computed(() => props.subscription.state === 'ready' && !busy.value);
const recovery = computed(() => props.subscription.state === 'missing'
  ? '尚无订阅链接。'
  : '原链接仍可使用，但无法再次查看。重置后可获得新链接。');
const choices = computed(() => {
  const { formats = [], defaultFormat, path } = props.subscription;
  const ids = selected.value
    ? ['clash', 'clash-legacy'].filter(id => formats.some(f => f.id === id))
    : formats.map(f => f.id);
  const clients = orderedSubscriptionClients(ids, selected.value ? 'clash' : defaultFormat);
  if (!selected.value && path) {
    clients.unshift({ format: '', label: AUTO_SUBSCRIPTION_LABEL, clients: '无法识别客户端时使用系统默认格式。导入失败时请手动选择格式。' });
  }
  return clients;
});
const url = computed(() => {
  const path = format.value ? props.subscription.formats?.find(f => f.id === format.value)?.url : props.subscription.path;
  if (!path || !available.value) return '';
  const result = new URL(path, location.origin);
  if (selected.value) {
    if (!profile.value || !format.value) return '';
    result.searchParams.set('routing', selected.value);
  }
  return result.href;
});
watch(url, () => { qr.value = ''; qrOpen.value = false; }, { flush: 'sync' });
function openLinks(id = '') {
  selected.value = id;
  format.value = choices.value[0]?.format ?? '';
  qr.value = '';
  qrOpen.value = false;
  visible.value = true;
}
async function copyLink() {
  try {
    await navigator.clipboard.writeText(url.value);
    showToast('订阅链接已复制');
  } catch {
    visible.value = true;
    showToast('请手动选择链接复制', 'error');
  }
}
async function toggleQR() {
  if (qrOpen.value) { qr.value = ''; qrOpen.value = false; return; }
  const target = url.value;
  qrOpen.value = !!target;
  try {
    const { generateQRCodeSVG } = await import('../app/qrcode');
    if (visible.value && target && target === url.value) qr.value = generateQRCodeSVG(target, 200);
  } catch (error) { qrOpen.value = false; showToast((error as Error).message, 'error'); }
}
function quickLink(action: 'copy' | 'qr') {
  selected.value = '';
  format.value = '';
  qr.value = '';
  qrOpen.value = false;
  if (action === 'copy') void copyLink();
  else { visible.value = true; void toggleQR(); }
}
async function reset() {
  if (props.preview || busy.value) return;
  busy.value = true;
  try {
    const created = props.subscription.state === 'missing';
    emit('update', await portalAPI.reset());
    showToast(created ? '订阅链接已创建' : '订阅链接已重置');
  } catch (error) { showToast((error as Error).message, 'error'); }
  finally { busy.value = false; }
}
</script>

<template>
  <div class="space-y-4">
    <PortalRouting :data="preview ? undefined : routing" @subscribe="openLinks">
      <article aria-label="默认订阅" class="panel-card min-w-0 p-5 flex flex-col gap-5">
        <header class="flex gap-3 items-center">
          <span class="rounded-xl bg-indigo-50 p-2.5 text-indigo-500" aria-hidden="true">
            <svg width="21" height="21" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 2 3.5 5.5V11c0 5 4 9 8.5 11 4.5-2 8.5-6 8.5-11V5.5L12 2ZM8.5 12l2.3 2.3 4.8-5"/>
            </svg>
          </span>
          <h2 class="font-semibold text-lg">默认订阅</h2>
        </header>
        <dl class="text-sm space-y-2.5 mt-auto">
          <div class="flex justify-between"><dt class="text-ios-secondary">分流策略</dt><dd>跟随管理员</dd></div>
          <div v-if="subscription.state === 'ready'" class="flex justify-between">
            <dt class="text-ios-secondary">订阅格式</dt><dd>自动识别或手动选择</dd>
          </div>
          <div v-else><dt class="sr-only">链接状态</dt><dd class="text-ios-secondary">{{ recovery }}</dd></div>
        </dl>
        <footer v-if="subscription.state === 'ready'" class="grid grid-cols-[2.5rem_auto_1fr] gap-2.5 pt-4 border-t border-black/[.06]">
          <button class="grid place-items-center rounded-xl bg-black/[.035] text-ios-secondary hover:text-ios-blue"
            aria-label="默认订阅二维码" title="自动识别二维码" :disabled="!available || !subscription.path" @click="quickLink('qr')">
            <svg width="18" height="18" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round">
              <path d="M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h3v3h-3zM21 14v3M14 21h3M21 21h-1v-1"/>
            </svg>
          </button>
          <button class="ios-btn-secondary" :disabled="!available || !subscription.path" aria-label="复制默认订阅自动识别链接" @click="quickLink('copy')">复制</button>
          <SubscriptionLinkButton name="默认订阅" :disabled="busy" @click="openLinks()"/>
        </footer>
        <button v-else-if="!preview" class="ios-btn-primary" :disabled="busy" @click="resetVisible = true">
          {{ subscription.state === 'missing' ? '创建订阅链接' : '重置订阅链接' }}
        </button>
      </article>
    </PortalRouting>
    <div class="flex items-center justify-between text-sm text-ios-secondary">
      <button class="inline-flex items-center gap-1.5 p-2 hover:text-ios-blue" @click="helpVisible = true">
        <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round">
          <path d="M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM9 9a3 3 0 1 1 4.6 2.6Q12 12.4 12 14m0 3h.01"/>
        </svg>导入步骤
      </button>
      <button v-if="!preview && subscription.state === 'ready'" class="inline-flex items-center gap-1.5 p-2 hover:text-ios-red"
        :disabled="busy" @click="resetVisible = true">
        <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
          <path d="M3 10a9 9 0 1 1 2 8M3 4v6h6"/>
        </svg>重置订阅链接
      </button>
    </div>
    <AppDialog v-model="visible" :show-footer="false" :title="(profile?.name || '默认订阅') + ' · 订阅链接'">
      <template v-if="available && choices.length">
        <label class="block text-sm font-medium">订阅格式
          <select class="form-input-base mt-2" v-model="format">
            <option v-for="choice in choices" :key="choice.format" :value="choice.format">
              {{ choice.label }}{{ !selected && choice.format === subscription.defaultFormat ? ' · 系统默认' : '' }}
            </option>
          </select>
        </label>
        <p class="text-sm text-ios-secondary">{{ choices.find(c => c.format === format)?.clients }}</p>
        <input class="form-input-base font-mono select-all" readonly :value="url" aria-label="订阅链接" @click="($event.target as HTMLInputElement).select()"/>
        <div class="flex gap-3">
          <button class="ios-btn-primary flex-1" :disabled="!url" @click="copyLink">复制链接</button>
          <button class="ios-btn-secondary" :disabled="!url" @click="toggleQR">{{ qrOpen ? '收起二维码' : '二维码' }}</button>
        </div>
        <!-- Sized before the code is generated, so the dialog does not jump. -->
        <div v-if="qrOpen" class="box-content w-[200px] h-[200px] mx-auto p-2 border rounded-xl" :class="qr ? 'bg-white' : 'bg-black/[0.06] animate-pulse'" v-html="qr"></div>
        <p v-if="url.startsWith('http://127.0.0.1:')" class="text-sm text-amber-700">仅限本机访问</p>
        <p class="text-xs text-ios-secondary">订阅链接包含接入凭据，请妥善保存。</p>
      </template>
      <p v-else-if="busy">正在更新订阅链接…</p>
      <p v-else-if="available">当前没有可用的订阅格式。</p>
      <div v-else class="space-y-4">
        <p>{{ recovery }}</p>
        <button v-if="!preview" class="ios-btn-primary" @click="resetVisible = true">
          {{ subscription.state === 'missing' ? '创建订阅链接' : '重置订阅链接' }}
        </button>
      </div>
    </AppDialog>
    <AppDialog v-model="helpVisible" title="导入步骤" :show-footer="false">
      <ol class="list-decimal pl-5 text-sm space-y-2">
        <li>选择跟随管理员策略的默认订阅，或新建个人分流订阅。</li>
        <li>打开「订阅链接」，选择客户端支持的格式并复制链接。</li>
        <li>在客户端中添加订阅，粘贴链接或扫码，更新订阅后生效。</li>
      </ol>
      <p class="text-sm text-ios-secondary">个人分流支持 Clash Meta 和旧版 Clash。旧版 Clash 不支持后台及远程规则集。</p>
    </AppDialog>
    <ConfirmDialog v-model="resetVisible" :is-danger="subscription.state !== 'missing'"
      :title="subscription.state === 'missing' ? '创建订阅链接' : '重置全部订阅链接'"
      :confirm-text="subscription.state === 'missing' ? '创建' : '确认重置'"
      :message="subscription.state === 'missing' ? '为当前账号创建订阅链接？' : '默认订阅和所有个人订阅的旧链接将立即失效，需要在各设备重新导入。已保存的分流配置不受影响。'"
      @confirm="reset"/>
    <ToastContainer/>
  </div>
</template>
