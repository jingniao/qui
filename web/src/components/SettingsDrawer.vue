<template>
  <Teleport to="body">
    <Transition name="settings-drawer">
      <div v-if="modelValue" class="fixed inset-0 z-50 flex justify-end bg-black/30" @click.self="close">
        <div role="dialog" aria-modal="true" :aria-label="title" class="settings-drawer-panel flex h-full w-full max-w-2xl flex-col bg-white shadow-ios-lg">
          <header class="flex h-16 shrink-0 items-center justify-between gap-4 border-b border-black/[0.08] px-6">
            <h2 class="text-lg font-semibold leading-snug text-ios-label">{{ title }}</h2>
            <button type="button" aria-label="关闭" class="flex h-8 w-8 items-center justify-center rounded-full bg-black/[0.05] text-ios-tertiary hover:bg-black/[0.1] hover:text-ios-label" @click="close">
              <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M6 18L18 6M6 6l12 12" /></svg>
            </button>
          </header>
          <div class="flex-1 overflow-y-auto overscroll-contain">
            <LoadingSkeleton v-if="!ready" variant="list" :rows="6" class="px-6 py-2" />
            <div v-show="ready" class="settings-panels divide-y divide-black/[0.08] py-2">
              <component :is="panel" v-for="(panel, index) in panels" :key="index" @settled="settled.add(index)" />
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, reactive, watch, type Component } from 'vue';
import LoadingSkeleton from './LoadingSkeleton.vue';

const props = defineProps<{
  modelValue: boolean;
  title: string;
  /** Each panel emits `settled` once its first read has answered or failed. */
  panels: Component[];
}>();
const emit = defineEmits<{ (e: 'update:modelValue', value: boolean): void }>();

// The panels appear together; they are mounted again, and so read again, on every opening.
const settled = reactive(new Set<number>());
const ready = computed(() => settled.size >= props.panels.length);
watch(() => props.modelValue, open => { if (open) settled.clear(); });
function close() { emit('update:modelValue', false); }
</script>

<style scoped>
/* A panel fills the drawer instead of being a card inside it. */
.settings-panels > :deep(.panel-card) {
  border-width: 0;
  border-radius: 0;
  box-shadow: none;
}
.settings-panels > :deep(.panel-card + .panel-card) { border-top-width: 1px; }
@media (prefers-reduced-motion: no-preference) {
  .settings-drawer-enter-active { transition: opacity 0.2s ease-out; }
  .settings-drawer-leave-active { transition: opacity 0.15s ease-in; }
  .settings-drawer-enter-active .settings-drawer-panel { transition: transform 0.22s cubic-bezier(0.16, 1, 0.3, 1); }
  .settings-drawer-leave-active .settings-drawer-panel { transition: transform 0.15s ease-in; }
  .settings-drawer-enter-from, .settings-drawer-leave-to { opacity: 0; }
  .settings-drawer-enter-from .settings-drawer-panel, .settings-drawer-leave-to .settings-drawer-panel { transform: translateX(2.5rem); }
}
</style>
