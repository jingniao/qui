<template>
  <section class="panel-card divide-y divide-black/[0.05]">
    <ErrorState v-if="error" class="mx-6" :message="error" @retry="load" />
    <template v-else-if="saved">
      <SettingRow v-slot="{ id }" label="默认格式" :help="`订阅链接没有指定格式时使用。链接带 ?format= 时按链接里的格式（${formats.map(item => item.id).join('、')}）。\nClash 格式带有「客户端策略」中的分流规则。默认格式不会改变用户权限或正在运行的节点配置。`">
        <select :id="id" v-model="form.subscriptionFormat" class="form-input-base min-w-0 !w-60"><option v-for="item in formats" :key="item.id" :value="item.id">{{ formatNames[item.id] || item.id }}</option></select>
      </SettingRow>
      <SettingRow v-slot="{ id }" label="客户端刷新间隔" help="1～168 小时。写入订阅响应的 profile-update-interval，客户端据此定期重新拉取。"><input :id="id" v-model.number="form.subscriptionUpdateHours" type="number" min="1" max="168" step="1" class="form-input-base min-w-0 !w-24 text-right" />小时</SettingRow>
      <SettingRow v-slot="{ id }" label="按客户端自动选择格式" :help="'Clash Verge／Mihomo Party／Clash Meta／FlClash → Clash Meta（mihomo）；sing-box 官方客户端 → sing-box；v2rayN 等 → Base64。\n识别不了时使用默认格式；关闭后始终使用默认格式。'"><AppSwitch :id="id" v-model="form.subscriptionUaDetection" /></SettingRow>
      <SettingSave :dirty="dirty" :saving="saving" @save="save" @reset="fill(saved)" />
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue';
import { showToast } from '../../../app/api';
import { APIError } from '../../../app/apiClient';
import { settingsAPI, type RuntimeSettings, type SubscriptionFormatInfo } from '../settingsApi';
import AppSwitch from '../../../components/AppSwitch.vue';
import ErrorState from '../../../components/ErrorState.vue';
import SettingRow from '../../../components/SettingRow.vue';
import SettingSave from '../../../components/SettingSave.vue';

const emit = defineEmits<{ (e: 'settled'): void }>();
const saved = ref<RuntimeSettings | null>(null), saving = ref(false), error = ref('');
// The format list comes from the server registry, so a new format needs no change here.
const formats = ref<SubscriptionFormatInfo[]>([]);
const formatNames: Record<string, string> = { uri: '通用 URI 列表', base64: 'Base64 URI 列表', 'sing-box': 'sing-box JSON（出站片段）', clash: 'Clash / mihomo 完整配置', 'clash-legacy': '旧版 Clash / Clash Premium' };
const form = reactive({ subscriptionFormat: 'uri', subscriptionUpdateHours: 12, subscriptionUaDetection: true });
const dirty = computed(() => !!saved.value && (['subscriptionFormat', 'subscriptionUpdateHours', 'subscriptionUaDetection'] as const).some(key => form[key] !== saved.value!.policy[key]));

function fill(value: RuntimeSettings) {
  saved.value = value;
  const { subscriptionFormat, subscriptionUpdateHours, subscriptionUaDetection } = value.policy;
  Object.assign(form, { subscriptionFormat, subscriptionUpdateHours, subscriptionUaDetection });
}
async function load() {
  try {
    const [settings, registry] = await Promise.all([settingsAPI.runtimePolicy(), settingsAPI.subscriptionFormats()]);
    formats.value = registry.items; fill(settings); error.value = '';
  } catch (e) { error.value = (e as Error).message; }
  finally { emit('settled'); }
}
async function save() {
  if (saving.value || !saved.value) return;
  if (!Number.isInteger(form.subscriptionUpdateHours) || form.subscriptionUpdateHours < 1 || form.subscriptionUpdateHours > 168) { showToast('刷新间隔须为 1～168 的整数', 'error'); return; }
  saving.value = true;
  try { fill(await settingsAPI.saveRuntimePolicy({ ...saved.value.policy, ...form }, saved.value.revision)); showToast('订阅设置已保存'); }
  catch (e) {
    if (e instanceof APIError && e.status === 409) { showToast('设置已在其他页面修改，已读取最新值，请核对后重试', 'error'); await load(); }
    else showToast((e as Error).message, 'error');
  } finally { saving.value = false; }
}
onMounted(load);
</script>
