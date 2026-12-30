<template>
  <section class="panel-card divide-y divide-black/[0.05]">
    <ErrorState v-if="error" class="mx-6" :message="error" @retry="load" />
    <template v-else-if="saved">
      <SettingRow v-slot="{ id }" label="允许记录保留" help="可设置 1～3650 天。缩短后，超期记录会在后台清理，再次延长也找不回来。迟到的上报按当前设置处理。"><input :id="id" v-model.number="form.allowedDays" type="number" min="1" max="3650" step="1" class="form-input-base min-w-0 !w-28 text-right" />天</SettingRow>
      <SettingRow v-slot="{ id }" label="阻断记录保留"><input :id="id" v-model.number="form.blockedDays" type="number" min="1" max="3650" step="1" class="form-input-base min-w-0 !w-28 text-right" />天</SettingRow>
      <SettingRow v-slot="{ id }" label="小时流量和账户明细保留" help="日流量长期保留，不受这里影响。"><input :id="id" v-model.number="form.hourlyDays" type="number" min="1" max="3650" step="1" class="form-input-base min-w-0 !w-28 text-right" />天</SettingRow>
      <SettingSave :dirty="dirty" :saving="saving" @save="confirm" @reset="fill(saved)" />
    </template>
    <ConfirmDialog v-model="confirmation" title="确认修改访问记录保留时间" :message="`允许记录保留 ${pending.allowedDays} 天，阻断记录 ${pending.blockedDays} 天，小时流量和账户明细 ${pending.hourlyDays} 天。`" warning-details="缩短时间会清理超期记录。日流量仍长期保留。" confirm-text="确认保存" :is-danger="shortening" @confirm="save" />
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue';
import { showToast } from '../../../app/api';
import { APIError } from '../../../app/apiClient';
import { settingsAPI, type RetentionPolicy, type RetentionSettings } from '../settingsApi';
import ConfirmDialog from '../../../components/ConfirmDialog.vue';
import ErrorState from '../../../components/ErrorState.vue';
import SettingRow from '../../../components/SettingRow.vue';
import SettingSave from '../../../components/SettingSave.vue';

const emit = defineEmits<{ (e: 'settled'): void }>();
const saved = ref<RetentionSettings | null>(null), saving = ref(false), error = ref(''), confirmation = ref(false);
const form = reactive<RetentionPolicy>({ allowedDays: 30, blockedDays: 90, hourlyDays: 90 });
const pending = ref<RetentionPolicy>({ allowedDays: 0, blockedDays: 0, hourlyDays: 0 });
const kinds = ['allowedDays', 'blockedDays', 'hourlyDays'] as const;
const dirty = computed(() => !!saved.value && kinds.some(kind => form[kind] !== saved.value!.policy[kind]));
const shortening = computed(() => !!saved.value && kinds.some(kind => pending.value[kind] < saved.value!.policy[kind]));

function fill(value: RetentionSettings) { saved.value = value; Object.assign(form, value.policy); }
async function load() {
  try { fill(await settingsAPI.retention()); error.value = ''; }
  catch (e) { error.value = (e as Error).message; }
  finally { emit('settled'); }
}
function confirm() {
  if (kinds.some(kind => !Number.isInteger(form[kind]) || form[kind] < 1 || form[kind] > 3650)) { showToast('保留天数须为 1～3650 的整数', 'error'); return; }
  pending.value = { ...form };
  confirmation.value = true;
}
async function save() {
  if (saving.value || !saved.value) return;
  saving.value = true;
  try { fill(await settingsAPI.saveRetention({ ...pending.value }, saved.value.revision)); showToast('保留策略已保存，后台将按新策略清理'); }
  catch (e) {
    if (e instanceof APIError && e.status === 409) { showToast('保留策略已在其他页面修改，已读取最新值，请核对后重试', 'error'); await load(); }
    else showToast((e as Error).message, 'error');
  } finally { saving.value = false; }
}
onMounted(load);
</script>
