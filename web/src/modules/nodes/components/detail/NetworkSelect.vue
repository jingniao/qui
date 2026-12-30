<script setup lang="ts">
import { computed, ref } from 'vue';

const props = withDefaults(defineProps<{
  label: string;
  options: { value: string; label: string }[];
  /** What an empty value means. */
  defaultLabel?: string;
  edited?: boolean;
}>(), { defaultLabel: '系统默认' });
const value = defineModel<string>();
const manual = ref(false);
const unlisted = computed(() => value.value && !props.options.some(option => option.value === value.value));
function choose(event: Event) {
  const selected = (event.target as HTMLSelectElement).value;
  manual.value = selected === '@manual';
  if (!manual.value) value.value = selected;
}
</script>

<template>
  <div class="min-w-0">
    <label class="block">
      <span class="mb-1 block text-xs text-ios-secondary">{{ label }}</span>
      <select class="form-input-base truncate" :class="{ '!border-ios-blue !bg-ios-blue/[0.04]': edited }" :value="manual ? '@manual' : value || ''" @change="choose">
        <option value="">{{ defaultLabel }}</option>
        <option v-if="unlisted" :value="value">{{ value }} · 未上报</option>
        <option v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</option>
        <option value="@manual">手动填写</option>
      </select>
    </label>
    <input v-if="manual" v-model.trim="value" :aria-label="'手动填写' + label"
      class="form-input-base mt-1.5 font-mono" :placeholder="label" />
  </div>
</template>
