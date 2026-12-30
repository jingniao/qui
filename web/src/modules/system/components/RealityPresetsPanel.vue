<template>
  <section class="panel-card p-6 space-y-5 text-sm">
    <div class="flex flex-wrap justify-between items-center gap-3">
      <LabelHelp help="新建节点和中转入口时，可以直接填入预设里的握手目标和服务器名称。每个入站仍独立生成密钥与 Short ID。新预设保存后才能设为默认。"><h3 class="text-base font-semibold leading-normal">Reality 预设</h3></LabelHelp>
      <button v-if="saved && items.length < 20" type="button" class="ios-btn-secondary" :disabled="saving" @click="add">添加预设</button>
    </div>
    <ErrorState v-if="error" :message="error" @retry="load" />
    <template v-else-if="saved">
      <fieldset :disabled="saving || loading" class="space-y-5">
        <p v-if="!items.length" class="text-xs text-gray-500">尚无系统预设，编辑器使用内置的 5 个常用目标。</p>
        <div v-for="(item, index) in items" :key="index" class="space-y-3 border-t border-ios-separator pt-4">
          <div class="flex items-center justify-between gap-3">
            <button v-if="item.id" type="button" class="flex items-center gap-2 min-w-0 flex-1 text-left" :aria-expanded="expanded.has(item)" @click="toggle(item)">
              <svg class="w-4 h-4 shrink-0 text-ios-secondary transition-transform" :class="expanded.has(item) ? 'rotate-90' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7" /></svg>
              <span class="font-semibold shrink-0">{{ item.name || '未命名' }}</span>
              <span class="font-mono text-xs text-gray-500 truncate">{{ item.handshakeTarget }}</span>
              <span v-if="transportLabel(item)" class="shrink-0 rounded-full bg-ios-fill px-2 py-0.5 text-xs text-ios-secondary">{{ transportLabel(item) }}</span>
              <span v-if="item.sniGuard" class="shrink-0 rounded-full bg-ios-fill px-2 py-0.5 text-xs text-ios-secondary">防偷</span>
            </button>
            <span v-else class="text-xs text-gray-500">新预设</span>
            <div class="flex items-center gap-3 shrink-0">
              <label v-if="item.id" class="flex items-center gap-2"><input v-model="defaultId" type="radio" name="reality-default" :value="item.id" />设为默认</label>
              <button type="button" class="ios-btn-secondary" @click="remove(index)">删除</button>
            </div>
          </div>
          <template v-if="!item.id || expanded.has(item)">
          <label class="block">名称<input v-model="item.name" maxlength="64" class="form-input-base mt-2" /></label>
          <label class="block">握手目标 (host:port)<input v-model="item.handshakeTarget" placeholder="www.amd.com:443" class="form-input-base mt-2 font-mono" /></label>
          <label class="block">服务器名称（每行一个，留空取握手目标主机）<textarea :value="item.serverNames.join('\n')" rows="2" class="form-input-base mt-2 font-mono" @input="item.serverNames = ($event.target as HTMLTextAreaElement).value.split(/\r?\n/).filter(name => name !== '')" /></label>
          <label class="block">默认传输与 Flow（可选）
            <select :value="item.transport ? item.flow ? 'vision' : item.transport : ''" class="form-input-base mt-2" @change="setTransport(item, ($event.target as HTMLSelectElement).value)">
              <option value="">保留编辑器选择</option><option value="tcp">TCP</option><option value="vision">TCP（Vision）</option><option value="xhttp">xhttp</option>
            </select>
          </label>
          <label class="block text-xs"><input v-model="item.sniGuard" type="checkbox" /> 防偷流量（SNI 守卫）：握手目标是开启了 CDN 的自有域名时勾选，填入入站后会开启守卫</label>
          </template>
        </div>
        <button v-if="defaultId" type="button" class="text-xs font-medium text-ios-blue hover:underline" @click="defaultId = ''">取消默认</button>
      </fieldset>
      <SettingSave class="-mx-6" :dirty="dirty" :saving="saving" :error="formError" @save="save" @reset="fill(saved); formError = ''" />
    </template>
  </section>
</template>
<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { APIError } from '../../../app/apiClient';
import { showToast } from '../../../app/api';
import { formatTime } from '../../../app/auth';
import ErrorState from '../../../components/ErrorState.vue';
import LabelHelp from '../../../components/LabelHelp.vue';
import SettingSave from '../../../components/SettingSave.vue';
import { settingsAPI, type RealityPreset, type RealityPresets } from '../settingsApi';
import { rememberRealityPresets } from '../realityPresets';

// Tells the settings drawer that the first read has answered or failed.
const emit = defineEmits<{ (e: 'settled'): void }>();
const saved = ref<RealityPresets | null>(null), items = ref<RealityPreset[]>([]), defaultId = ref('');
const loading = ref(false), saving = ref(false), error = ref(''), formError = ref('');
// Saved presets show as one summary line until opened; new ones stay open.
const expanded = ref(new Set<RealityPreset>());
function toggle(item: RealityPreset) {
  if (expanded.value.has(item)) expanded.value.delete(item); else expanded.value.add(item);
}
function transportLabel(item: RealityPreset) {
  return item.flow ? 'TCP（Vision）' : item.transport === 'tcp' ? 'TCP' : item.transport;
}
const dirty = computed(() => !!saved.value && (defaultId.value !== saved.value.defaultId || JSON.stringify(items.value) !== JSON.stringify(saved.value.items)));
function fill(value: RealityPresets) {
  saved.value = value;
  expanded.value = new Set();
  items.value = value.items.map(item => ({ ...item, serverNames: [...item.serverNames] }));
  defaultId.value = value.defaultId;
  rememberRealityPresets(value);
}
async function load() {
  if (loading.value || saving.value) return;
  loading.value = true;
  try { fill(await settingsAPI.realityPresets()); error.value = ''; formError.value = ''; }
  catch (e) { error.value = (e as Error).message; }
  finally { loading.value = false; emit('settled'); }
}
function add() { items.value.push({ id: '', name: '', handshakeTarget: '', serverNames: [], transport: '', flow: '', sniGuard: false }); }
function remove(index: number) {
  if (items.value[index]!.id === defaultId.value) defaultId.value = '';
  items.value.splice(index, 1);
}
function setTransport(item: RealityPreset, value: string) {
  item.transport = value === 'vision' ? 'tcp' : value as RealityPreset['transport'];
  item.flow = value === 'vision' ? 'xtls-rprx-vision' : '';
}
async function save() {
  if (!saved.value || saving.value) return;
  saving.value = true;
  try { fill(await settingsAPI.saveRealityPresets(items.value, defaultId.value, saved.value.revision)); formError.value = ''; showToast('Reality 预设已保存'); }
  catch (e) { formError.value = e instanceof APIError && e.code === 'settings_conflict' ? '预设已在其他页面修改，请关闭后重新打开再改' : (e as Error).message; }
  finally { saving.value = false; }
}
onMounted(load);
</script>
