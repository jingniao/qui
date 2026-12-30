<template>
  <div class="border-t border-black/[0.06] first:border-t-0">
    <button
      type="button"
      class="flex min-h-[3rem] w-full items-center gap-4 rounded-lg py-2 text-left text-sm transition-colors hover:bg-black/[0.02]"
      :aria-expanded="open"
      @click="$emit('toggle')"
    >
      <span :class="['shrink-0', open ? 'font-semibold text-ios-label' : 'text-ios-secondary']">{{ label }}</span>
      <span class="ml-auto min-w-0 truncate text-ios-label"><slot name="value"></slot></span>
      <svg :class="['h-3.5 w-3.5 shrink-0 text-ios-quaternary transition-transform', open ? 'rotate-90' : '']" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M9 5l7 7-7 7" />
      </svg>
    </button>
    <div v-if="open" class="mb-4 mt-1 rounded-2xl bg-ios-bg p-4"><slot></slot></div>
  </div>
</template>

<script setup lang="ts">
defineProps<{ label: string; open: boolean }>();
defineEmits<{ (e: 'toggle'): void }>();
</script>
