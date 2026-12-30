<template>
  <nav aria-label="同类页面" class="flex gap-6 overflow-x-auto [scrollbar-width:none]">
    <router-link
      v-for="page in pages"
      :key="page.path"
      :to="page.path"
      :aria-current="isPage(page, route.path) ? 'page' : undefined"
      :class="[
        'shrink-0 whitespace-nowrap border-b-2 pb-3 text-base transition-colors',
        isPage(page, route.path)
          ? 'border-ios-blue font-semibold text-ios-label'
          : 'border-transparent text-ios-secondary hover:text-ios-label'
      ]"
    >{{ page.label }}</router-link>
  </nav>
</template>

<script setup lang="ts">
import { useRoute } from 'vue-router';
import { isPage, type NavPage } from '../app/adminNav';

defineProps<{ pages: NavPage[] }>();
const route = useRoute();
</script>
