<script setup lang="ts">
defineProps<{ name: string }>();
</script>
<template>
  <button type="button" class="ios-btn-primary" :aria-label="name + ' 订阅链接'">
    <svg aria-hidden="true" width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round">
      <path d="M10 13a5 5 0 0 0 7 0l3-3a5 5 0 0 0-7-7l-2 2M14 11a5 5 0 0 0-7 0l-3 3a5 5 0 0 0 7 7l2-2"/>
    </svg>
    订阅链接
  </button>
</template>
