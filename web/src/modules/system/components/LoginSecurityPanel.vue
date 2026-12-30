<template>
  <div class="divide-y divide-black/[0.05]">
    <ErrorState v-if="error" class="mx-6" :message="error" @retry="load" />
    <template v-else-if="saved && security">
      <SettingRow v-slot="{ id }" label="登录有效时间" help="15～1440 分钟，默认 1 天（1440 分钟）。只对之后的新登录生效，已有会话保持原到期时间。"><input :id="id" v-model.number="sessionMinutes" type="number" min="15" max="1440" step="1" class="form-input-base min-w-0 !w-28 text-right" />分钟</SettingRow>
      <SettingSave :dirty="dirty" :saving="saving" @save="save" @reset="fill(saved)" />
      <SettingRow label="登录限制" :value="`${security.loginWindowMinutes} 分钟内 ${security.loginAttempts} 次`" help="按来源地址计算，超过后要等一段时间才能再试。" />
      <SettingRow label="密码长度" :value="`${security.passwordMinCharacters}～${security.passwordMaxCharacters} 字符`" />
      <SettingRow label="Cookie" :value="`HttpOnly · ${security.sameSite} · ${security.secureCookies ? 'Secure' : '开发模式'}`" />
      <SettingRow label="请求保护" :value="`同源 / CSRF · JSON 最大 ${formatBytes(security.requestBytes, 1, 'MiB')}`" />
    </template>
  </div>
</template>

<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { computed, onMounted, ref } from 'vue';
import { formatBytes } from '../../../app/bytes';
import { showToast } from '../../../app/api';
import { APIError } from '../../../app/apiClient';
import { settingsAPI, type RuntimeInfo, type RuntimeSettings } from '../settingsApi';
import ErrorState from '../../../components/ErrorState.vue';
import SettingRow from '../../../components/SettingRow.vue';
import SettingSave from '../../../components/SettingSave.vue';

// Tells the settings page that the first read has answered or failed.
const emit = defineEmits<{ (e: 'settled'): void }>();
const saved = ref<RuntimeSettings | null>(null), security = ref<RuntimeInfo['security'] | null>(null), sessionMinutes = ref(1440), saving = ref(false), error = ref('');
const dirty = computed(() => !!saved.value && sessionMinutes.value !== saved.value.policy.sessionMinutes);
function fill(value: RuntimeSettings) { saved.value = value; sessionMinutes.value = value.policy.sessionMinutes; }
async function load() {
  try {
    const [settings, runtime] = await Promise.all([settingsAPI.runtimePolicy(), settingsAPI.runtime()]);
    security.value = runtime.security; fill(settings); error.value = '';
  } catch (e) { error.value = (e as Error).message; }
  finally { emit('settled'); }
}
async function save() {
  if (saving.value || !saved.value) return;
  if (!Number.isInteger(sessionMinutes.value) || sessionMinutes.value < 15 || sessionMinutes.value > 1440) { showToast('登录有效时间须为 15～1440 的整数', 'error'); return; }
  saving.value = true;
  try { fill(await settingsAPI.saveRuntimePolicy({ ...saved.value.policy, sessionMinutes: sessionMinutes.value }, saved.value.revision)); showToast('登录有效时间已保存'); }
  catch (e) {
    if (e instanceof APIError && e.status === 409) { showToast('设置已在其他页面修改，已读取最新值，请核对后重试', 'error'); await load(); }
    else showToast((e as Error).message, 'error');
  } finally { saving.value = false; }
}
onMounted(() => instantLoad(load, () => dirty.value));
</script>
