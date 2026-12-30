<template>
  <AppDialog v-model="open" :title="spec.name + '出口'" :description="spec.note" max-width="lg">
    <form id="egress-form" class="space-y-4" @submit.prevent="apply">
      <NetworkSelect v-for="ip in spec.ips" :key="ip.key" v-model="draft[ip.key]" :label="ip.label" :options="options[ip.key]" />
      <label v-if="hasIp" class="block">
        <span class="field-label">哪些流量用它</span>
        <select v-model="draft[spec.mode]" class="form-input-base">
          <option value="">全部流量</option>
          <option value="only_listed">只有名单里的</option>
          <option value="except_listed">除了名单里的</option>
        </select>
      </label>
      <template v-if="listed">
        <div role="group" aria-label="引用规则集">
          <span class="field-label">引用规则集</span>
          <div v-if="choices.length" class="flex max-h-32 flex-wrap gap-1.5 overflow-y-auto">
            <button v-for="set in choices" :key="set.id" type="button" class="set-chip" :class="{ selected: selected(set.id) }" :aria-pressed="selected(set.id)" @click="toggle(set.id)">
              {{ selected(set.id) ? '✓ ' : '' }}{{ set.name }}{{ set.enabled ? '' : '（已停用）' }}
            </button>
          </div>
          <p v-else-if="setsReady" class="note">暂无可引用的规则集</p>
          <p v-if="setsError" role="alert" class="note !text-ios-red">{{ setsError }} <button type="button" class="ml-1 text-ios-blue hover:underline" @click="$emit('reload')">重试</button></p>
        </div>
        <label v-if="textOpen || draft[spec.text] || !draft[spec.ids].length" class="block">
          <span class="field-label">其他域名或 IP</span>
          <textarea ref="textarea" v-model="draft[spec.text]" rows="4" class="form-input-base font-mono" :placeholder="spec.placeholder"></textarea>
          <span v-if="target === 'host'" class="note">{{ HOST_LIST_HINT }}</span>
        </label>
        <button v-else type="button" class="block text-[13px] text-ios-blue hover:underline" @click="openText">再加几条域名或 IP</button>
        <div v-if="ignored.length || excluded.length || unavailable.length" class="space-y-1.5">
          <p v-if="ignored.length" class="note !text-amber-700">{{ ignored.join('、') }}不生效，这里只认完整域名和 IP。要按后缀或关键词选出口，请用代理流量的名单或节点出口名单。</p>
          <p v-if="excluded.length" class="note">未列出：{{ excluded.map(set => set.name).join('、') }}（含外部来源，这里不能引用）</p>
          <p v-for="set in unavailable" :key="set.id" class="note !text-amber-700">{{ set.name }}（不可用） <button type="button" class="ml-1 text-ios-blue hover:underline" @click="toggle(set.id)">移除引用</button></p>
        </div>
        <p v-if="usesDefault" class="note !text-amber-700">选的就是默认出口，名单里外的流量都会用它</p>
      </template>
      <template v-if="target === 'core'">
        <NetworkSelect v-if="nicOpen || draft.outboundInterface" v-model="draft.outboundInterface" label="网卡" :options="options.outboundInterface" />
        <p v-else class="note">网卡：系统默认 <button type="button" class="ml-1.5 text-ios-blue hover:underline" @click="nicOpen = true">更改</button></p>
      </template>
      <p v-if="error" role="alert" class="text-[13px] text-ios-red">{{ error }}</p>
    </form>
    <template #footer>
      <button type="button" class="ios-dialog-btn-secondary" @click="open = false">取消</button>
      <button type="submit" form="egress-form" class="ios-dialog-btn-primary">确定</button>
    </template>
  </AppDialog>
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue';
import AppDialog from '../../../../components/AppDialog.vue';
import NetworkSelect from './NetworkSelect.vue';
import { HOST_LIST_HINT, hostListEligible, hostListIgnoredEntries } from '../../egressListModel';
import { EGRESS_TARGETS, checkEgress, type EgressTarget, type NetworkSnapshot } from '../../egressSettings';
import type { ServiceSet } from '../../../routing/api';

type Options = Record<'outboundSourceIp' | 'outboundInterface' | 'hostSourceIpv4' | 'hostSourceIpv6', { value: string; label: string }[]>;
const props = defineProps<{
  target: EgressTarget;
  value: NetworkSnapshot;
  options: Options;
  defaultIp?: string;
  sets: ServiceSet[];
  setsReady: boolean;
  setsError: string;
}>();
const emit = defineEmits<{ apply: [value: NetworkSnapshot]; reload: [] }>();
const open = defineModel<boolean>({ required: true });

const copy = (value: NetworkSnapshot): NetworkSnapshot => ({ ...value, outboundServiceIds: [...value.outboundServiceIds], hostServiceIds: [...value.hostServiceIds] });
// Edits stay in this copy until 确定, so 取消 leaves the page as it was.
const draft = reactive(copy(props.value));
const error = ref(''), textOpen = ref(false), nicOpen = ref(false);
const textarea = ref<HTMLTextAreaElement>();
watch(open, value => {
  if (!value) return;
  Object.assign(draft, copy(props.value));
  error.value = '';
  textOpen.value = nicOpen.value = false;
});
watch(draft, () => { error.value = ''; });

const spec = computed(() => EGRESS_TARGETS[props.target]);
const hasIp = computed(() => spec.value.ips.some(ip => draft[ip.key]));
const listed = computed(() => hasIp.value && !!draft[spec.value.mode]);
const usesDefault = computed(() => spec.value.ips.some(ip => draft[ip.key] && draft[ip.key] === props.defaultIp));
const selected = (id: string) => draft[spec.value.ids].includes(id);
// Enabled rule sets can be chosen; a disabled one stays listed only while it is
// selected, so the Owner can see and remove it.
const choices = computed(() => props.sets.filter(set => props.target === 'host' ? hostListEligible(set) : set.enabled || selected(set.id)));
const unavailable = computed(() => !props.setsReady ? [] : draft[spec.value.ids]
  .map(id => ({ id, set: props.sets.find(set => set.id === id) }))
  .filter(({ set }) => !set || props.target === 'host' && !hostListEligible(set))
  .map(({ id, set }) => ({ id, name: set?.name || '已删除的规则集' })));
const excluded = computed(() => props.target === 'core' ? [] : props.sets.filter(set => set.enabled && !hostListEligible(set) && !selected(set.id)));
const ignored = computed(() => props.target === 'core' ? [] : choices.value.filter(set => selected(set.id) && hostListIgnoredEntries(set)).map(set => `「${set.name}」的 ${hostListIgnoredEntries(set)}`));

function toggle(id: string) {
  const { ids } = spec.value;
  draft[ids] = selected(id) ? draft[ids].filter(item => item !== id) : [...draft[ids], id];
}
async function openText() {
  textOpen.value = true;
  await nextTick();
  textarea.value?.focus();
}
function apply() {
  try {
    checkEgress(draft, props.target);
  } catch (e) {
    error.value = (e as Error).message;
    return;
  }
  emit('apply', copy(draft));
  open.value = false;
}
</script>

<style scoped>
.field-label { @apply mb-1 block text-xs text-ios-secondary; }
.note { @apply mt-1 block text-xs text-ios-secondary; }
.set-chip { @apply rounded-lg border border-black/[0.14] bg-white px-2.5 py-1 text-[13px] text-ios-label transition-colors hover:border-black/30; }
.set-chip.selected { @apply border-ios-blue bg-ios-blue/[0.06] text-ios-blue; }
</style>
