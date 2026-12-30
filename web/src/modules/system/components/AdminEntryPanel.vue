<template>
  <div class="divide-y divide-black/[0.05]">
    <ErrorState v-if="error" class="mx-6" :message="error" @retry="load" />
    <template v-else-if="saved">
      <SettingRow v-slot="{ id }" label="管理员登录地址" :help="`当前完整地址：${adminEntryURL(origin, saved.path)}\n填以 / 开头的一段路径，4～64 个字符，只含小写字母、数字、- 和 _。\n这只用来隐藏入口，登录验证和限流不变。忘记地址时可在服务器上运行 qui 菜单重置。`"><input :id="id" v-model.trim="path" maxlength="64" placeholder="/login" class="form-input-base min-w-0 !w-60 font-mono" /></SettingRow>
      <SettingSave :dirty="path !== saved.path" :saving="saving" :error="formError" @save="requestSave" @reset="reset" />
    </template>
    <ConfirmDialog v-model="confirmVisible" title="确认修改管理员登录地址" :message="`新的管理员登录地址：${adminEntryURL(origin, pending)}`" :warning-details="ADMIN_ENTRY_CONFIRM_NOTE" confirm-text="确认保存" :is-danger="false" @confirm="save" />
  </div>
</template>
<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { onMounted, ref } from 'vue';
import { showToast } from '../../../app/api';
import { rememberAdminEntry } from '../../../app/adminEntry';
import { APIError } from '../../../app/apiClient';
import ErrorState from '../../../components/ErrorState.vue';
import ConfirmDialog from '../../../components/ConfirmDialog.vue';
import SettingRow from '../../../components/SettingRow.vue';
import SettingSave from '../../../components/SettingSave.vue';
import { settingsAPI, type AdminEntry } from '../settingsApi';
import { ADMIN_ENTRY_CONFIRM_NOTE, adminEntryPathError, adminEntryURL } from '../adminEntry';

// Tells the settings page that the first read has answered or failed.
const emit = defineEmits<{ (e: 'settled'): void }>();
const origin = window.location.origin;
const saved = ref<AdminEntry | null>(null), path = ref(''), pending = ref(''), formError = ref(''), error = ref('');
const loading = ref(false), saving = ref(false), confirmVisible = ref(false);

async function load() {
  if (loading.value || saving.value) return;
  loading.value = true;
  try { const result = await settingsAPI.adminEntry(); saved.value = result; path.value = result.path; error.value = ''; formError.value = ''; }
  catch (e) { error.value = (e as Error).message; }
  finally { loading.value = false; emit('settled'); }
}
function reset() { path.value = saved.value!.path; formError.value = ''; }
function requestSave() {
  formError.value = '';
  if (!saved.value) return;
  const value = path.value.trim();
  const problem = adminEntryPathError(value);
  if (problem) { formError.value = problem; return; }
  pending.value = value;
  confirmVisible.value = true;
}
async function save() {
  if (saving.value || !saved.value) return;
  saving.value = true;
  try {
    const result = await settingsAPI.saveAdminEntry(pending.value, saved.value.revision);
    rememberAdminEntry(result.path);
    saved.value = result; path.value = result.path; formError.value = '';
    showToast(`管理员登录地址已更新：${adminEntryURL(origin, result.path)}`);
  } catch (e) {
    if (e instanceof APIError && e.code === 'settings_conflict') {
      showToast('登录地址已在其他页面修改，已读取最新值，请核对后重试', 'error');
      saving.value = false;
      await load();
    } else formError.value = (e as Error).message;
  } finally { saving.value = false; }
}
onMounted(() => instantLoad(load));
</script>
