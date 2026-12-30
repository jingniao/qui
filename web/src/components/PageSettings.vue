<template>
  <button type="button" class="ios-btn-secondary" @click="setOpen(true)">{{ title }}</button>
  <SettingsDrawer :model-value="open" :title="title" :panels="panels" @update:model-value="setOpen" />
</template>

<script setup lang="ts">
import { computed, type Component } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import SettingsDrawer from './SettingsDrawer.vue';

// The settings of the page it sits on. `?settings=1` opens them, so other pages can link here.
defineProps<{ title: string; panels: Component[] }>();
const route = useRoute(), router = useRouter(), ownPath = route.path;
const open = computed(() => route.path === ownPath && route.query.settings === '1');
function setOpen(value: boolean) { void router.replace({ query: { ...route.query, settings: value ? '1' : undefined } }); }
</script>
