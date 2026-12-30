<template>
  <!-- Appears once something was changed, so an untouched form shows no buttons. -->
  <div v-if="dirty || saving" class="flex flex-wrap items-center justify-end gap-2.5 px-6 py-3 text-sm">
    <p v-if="error" role="alert" class="min-w-0 basis-full text-ios-red">{{ error }}</p>
    <button v-if="!saving" type="button" class="ios-btn-secondary" @click="$emit('reset')">放弃修改</button>
    <button type="button" class="ios-btn-primary" :disabled="saving" @click="$emit('save')">{{ saving ? '保存中…' : '保存' }}</button>
  </div>
</template>

<script setup lang="ts">
defineProps<{ dirty: boolean; saving: boolean; error?: string }>();
defineEmits<{ (e: 'save'): void; (e: 'reset'): void }>();
</script>
