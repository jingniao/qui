<template>
  <section class="panel-card">
    <ErrorState v-if="error" class="mx-6" :message="error" @retry="load" />
    <SettingRow v-else-if="revision !== null" v-slot="{ id }" label="新服务器自动应用调优推荐" help="新服务器首次上报硬件与内核能力时，按白名单规则自动生成并下发调优配置。已有自定义调优的服务器不受影响。">
      <AppSwitch :id="id" :model-value="enabled" :disabled="saving" @update:model-value="save" />
    </SettingRow>
  </section>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue';
import { showToast } from '../../../app/api';
import { nodeAPI } from '../../nodes/api';
import AppSwitch from '../../../components/AppSwitch.vue';
import ErrorState from '../../../components/ErrorState.vue';
import SettingRow from '../../../components/SettingRow.vue';

const emit = defineEmits<{ (e: 'settled'): void }>();
const enabled = ref(false), revision = ref<number | null>(null), saving = ref(false), error = ref('');
async function load() {
  try { const result = await nodeAPI.tuningAutoApply(); enabled.value = result.enabled; revision.value = result.revision; error.value = ''; }
  catch (e) { error.value = '读取调优自动应用设置失败：' + (e as Error).message; }
  finally { emit('settled'); }
}
async function save(value: boolean) {
  if (saving.value || revision.value === null) return;
  saving.value = true;
  try {
    const result = await nodeAPI.saveTuningAutoApply(value, revision.value);
    enabled.value = result.enabled; revision.value = result.revision;
    showToast('调优自动应用设置已更新');
  } catch (e) {
    showToast('保存调优自动应用设置失败：' + (e as Error).message, 'error');
    await load();
  } finally { saving.value = false; }
}
function settingsChanged() { if (!saving.value) void load(); }
onMounted(() => { void load(); window.addEventListener('proxy-system-settings', settingsChanged); });
onUnmounted(() => window.removeEventListener('proxy-system-settings', settingsChanged));
</script>
