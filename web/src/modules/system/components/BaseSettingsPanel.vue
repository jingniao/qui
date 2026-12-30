<template>
  <div class="divide-y divide-black/[0.05]">
    <ErrorState v-if="error" class="mx-6" :message="error" @retry="load" />
    <template v-else-if="saved">
      <SettingRow v-slot="{ id }" label="平台名称"><input :id="id" v-model="form.platformName" maxlength="120" class="form-input-base min-w-0 !w-52" /></SettingRow>
      <SettingRow v-slot="{ id }" label="系统时区" help="时间仍以 UTC 保存，页面按所选时区显示。已发布的节点规则保留原时区，之后生成的规则和配置使用新时区。">
        <input :id="id" v-model="form.timezone" list="system-timezones" placeholder="例如 Asia/Shanghai" class="form-input-base min-w-0 !w-52" />
        <datalist id="system-timezones"><option value="Asia/Shanghai" /><option value="UTC" /><option value="Asia/Tokyo" /><option value="America/New_York" /><option value="Europe/London" /></datalist>
      </SettingRow>
      <p v-if="changedElsewhere" role="alert" class="px-6 py-3 text-sm text-ios-orange">其他页面已修改平台设置。<button type="button" class="font-medium text-ios-blue hover:underline" @click="load">读取最新值</button></p>
      <SettingSave v-else :dirty="dirty" :saving="saving" @save="confirm" @reset="fill(saved)" />
    </template>
    <ConfirmDialog v-model="confirmation" title="确认修改平台设置" :message="`平台名称：${pending.platformName}，系统时区：${pending.timezone}。`" warning-details="时区变化会影响页面时间与后续配置。已发布规则仍按原时区执行。" confirm-text="确认保存" :is-danger="false" @confirm="save" />
  </div>
</template>

<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue';
import { showToast } from '../../../app/api';
import { refreshSettingsView } from '../../../app/events';
import { settingsAPI, type BaseSettings } from '../settingsApi';
import ConfirmDialog from '../../../components/ConfirmDialog.vue';
import ErrorState from '../../../components/ErrorState.vue';
import SettingRow from '../../../components/SettingRow.vue';
import SettingSave from '../../../components/SettingSave.vue';

// Tells the settings page that the first read has answered or failed.
const emit = defineEmits<{ (e: 'settled'): void }>();
const saved = ref<BaseSettings | null>(null), saving = ref(false), error = ref(''), confirmation = ref(false), changedElsewhere = ref(false);
const form = reactive({ platformName: '', timezone: '' });
const pending = ref({ platformName: '', timezone: '' });
const dirty = computed(() => !!saved.value && (form.platformName !== saved.value.platformName || form.timezone !== saved.value.timezone));
let generation = 0;

function fill(value: BaseSettings) { saved.value = value; Object.assign(form, { platformName: value.platformName, timezone: value.timezone }); }
async function load() {
  if (saving.value) return;
  const current = ++generation;
  try { const result = await settingsAPI.base(); if (current !== generation) return; fill(result); changedElsewhere.value = false; error.value = ''; }
  catch (e) { if (current === generation) error.value = (e as Error).message; }
  finally { if (current === generation) emit('settled'); }
}
function confirm() {
  if (!form.platformName.trim() || !form.timezone.trim()) { showToast('请填写平台名称和明确的系统时区', 'error'); return; }
  pending.value = { ...form };
  confirmation.value = true;
}
async function save() {
  if (saving.value || !saved.value) return;
  saving.value = true;
  try { fill(await settingsAPI.saveBase(pending.value.platformName, pending.value.timezone, saved.value.revision)); await refreshSettingsView(); showToast('平台设置已保存'); }
  catch (e) { showToast((e as Error).message, 'error'); }
  finally { saving.value = false; }
}
// Another session saved: unsaved input stays until the user asks for the new values.
function settingsChanged() { if (saving.value) return; if (dirty.value) changedElsewhere.value = true; else void load(); }
onMounted(() => { void instantLoad(load, () => dirty.value); window.addEventListener('proxy-system-settings', settingsChanged); });
onUnmounted(() => { generation++; window.removeEventListener('proxy-system-settings', settingsChanged); });
</script>
