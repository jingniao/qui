<script setup lang="ts">
import { computed, ref } from 'vue';

const props = defineProps<{ label: string; options: { value: string; label: string }[] }>();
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
  <div class="min-w-0 space-y-1">
    <label class="block space-y-1">
      <span class="font-medium text-neutral-600 text-xs">{{ label }}</span>
      <select class="form-input-base w-full truncate" :value="manual ? '@manual' : value || ''" @change="choose">
        <option value="">系统默认</option>
        <option v-if="unlisted" :value="value">{{ value }} · 未上报</option>
        <option v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</option>
        <option value="@manual">手动填写</option>
      </select>
    </label>
    <input v-if="manual" v-model.trim="value" :aria-label="'手动填写' + label"
      class="form-input-base font-mono" :placeholder="label" />
  </div>
</template>
