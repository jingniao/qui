<template>
  <span
    :class="[
      'inline-flex items-center text-xs font-mono tabular-nums font-semibold',
      badgeClass
    ]"
  >
    <slot>{{ label || protocol }}</slot>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import { PROTOCOL_BADGE_CLASSES, PROTOCOL_COLOR_ALIASES } from './protocolColors';

const props = defineProps<{
  protocol: string;
  label?: string;
  compact?: boolean;
}>();

const badgeClass = computed(() => {
  const protocol = props.protocol.toLowerCase();
  return PROTOCOL_BADGE_CLASSES[PROTOCOL_COLOR_ALIASES[protocol] || protocol]
    || 'text-ios-secondary';
});
</script>
