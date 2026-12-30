<template>
  <!-- A name with its explanation behind a question mark, so the text only takes space when asked for. -->
  <div class="min-w-0">
    <div class="flex items-center gap-1.5">
      <slot></slot>
      <button
        v-if="help"
        type="button"
        aria-label="查看说明"
        :aria-expanded="open"
        class="h-5 w-5 shrink-0 rounded-full bg-black/[0.06] text-xs text-ios-secondary hover:bg-black/[0.1] hover:text-ios-label"
        @click="open = !open"
      >?</button>
    </div>
    <p v-if="open" class="mt-1 whitespace-pre-line text-xs font-normal leading-relaxed text-ios-secondary">{{ help }}</p>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue';

defineProps<{ help?: string }>();
const open = ref(false);
</script>
