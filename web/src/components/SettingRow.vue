<template>
  <!-- One setting per line: the name on the left, its value or control on the right. -->
  <div class="flex min-h-[3.25rem] items-center justify-between gap-5 px-6 py-2 text-sm">
    <LabelHelp :help="help" class="min-w-[4.5rem] flex-1">
      <label v-if="$slots.default" :for="id" class="text-ios-label">{{ label }}</label>
      <span v-else class="text-ios-label">{{ label }}</span>
    </LabelHelp>
    <div v-if="$slots.default" class="flex max-w-[65%] shrink-0 items-center justify-end gap-2 whitespace-nowrap text-ios-secondary"><slot :id="id"></slot></div>
    <span v-else class="max-w-[65%] break-words text-right" :class="warn ? 'text-ios-orange' : 'text-ios-secondary'">{{ value }}</span>
  </div>
</template>

<script setup lang="ts">
import { useId } from 'vue';
import LabelHelp from './LabelHelp.vue';

defineProps<{
  label: string;
  /** Shown as plain text when the row has no control. */
  value?: string;
  help?: string;
  /** Marks a value the user has to act on. */
  warn?: boolean;
}>();
const id = useId();
</script>
