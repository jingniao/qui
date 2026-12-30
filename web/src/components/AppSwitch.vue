<template>
  <button
    type="button"
    role="switch"
    :aria-checked="value"
    class="relative h-6 w-[42px] shrink-0 rounded-full transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ios-blue disabled:opacity-45"
    :class="value ? 'bg-ios-blue' : 'bg-black/20'"
    @click="value = !value"
  >
    <span class="absolute left-[3px] top-[3px] h-[18px] w-[18px] rounded-full bg-white shadow-sm transition-transform" :class="{ 'translate-x-[18px]': value }"></span>
  </button>
</template>

<script setup lang="ts">
const value = defineModel<boolean>({ required: true });
</script>
