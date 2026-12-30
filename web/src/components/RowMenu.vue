<template>
  <button ref="trigger" type="button" v-bind="$attrs" aria-haspopup="menu" :aria-expanded="open" @click.stop="toggle">{{ label }}</button>
  <!-- Outside the table, so that its scroll area cannot cut the menu off. -->
  <Teleport to="body">
    <div v-if="open" ref="menu" role="menu" :style="place" class="row-menu fixed z-40 w-40 rounded-xl border border-black/[0.08] bg-white py-1 text-sm shadow-ios-lg" @click="close">
      <slot></slot>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref } from 'vue';

defineOptions({ inheritAttrs: false });
withDefaults(defineProps<{ label?: string }>(), { label: '更多' });

const open = ref(false), place = ref({ left: '0px', top: '0px' });
const trigger = ref<HTMLElement>(), menu = ref<HTMLElement>();

function outside(event: Event) {
  if (event instanceof KeyboardEvent ? event.key === 'Escape' : !menu.value?.contains(event.target as Node) && !trigger.value?.contains(event.target as Node)) close();
}
const events = [['pointerdown', outside], ['keydown', outside], ['scroll', close], ['resize', close]] as const;

async function toggle() {
  if (open.value) { close(); return; }
  open.value = true;
  for (const [name, listener] of events) window.addEventListener(name, listener, true);
  await nextTick();
  if (!trigger.value || !menu.value) return;
  const button = trigger.value.getBoundingClientRect(), { offsetWidth: width, offsetHeight: height } = menu.value;
  const below = button.bottom + 6;
  place.value = {
    left: `${Math.max(8, button.right - width)}px`,
    top: `${below + height > window.innerHeight - 8 ? Math.max(8, button.top - 6 - height) : below}px`
  };
}
function close() {
  open.value = false;
  for (const [name, listener] of events) window.removeEventListener(name, listener, true);
}
onBeforeUnmount(close);
</script>

<style scoped>
.row-menu :slotted(button) {
  display: block;
  width: 100%;
  padding: 0.5rem 0.875rem;
  text-align: left;
}
.row-menu :slotted(button:hover) { background-color: rgba(0, 0, 0, 0.04); }
</style>
