<template>
  <!-- A menu page is named by the sidebar and its tab, so its title is only for screen readers. -->
  <div v-if="tabs" class="mb-4 sm:mb-5">
    <h1 class="sr-only">{{ title }}</h1>
    <div :class="['flex flex-col gap-3 xl:flex-row xl:justify-between', hasTabs ? 'xl:items-end xl:gap-6 xl:border-b xl:border-black/[0.08]' : 'xl:items-center']">
      <SectionTabs v-if="hasTabs" :pages="tabs" class="border-b border-black/[0.08] xl:border-b-0 xl:-mb-px" />
      <div v-else class="min-w-0 flex-1"><slot name="lead"></slot></div>
      <div v-if="$slots.actions || $slots.badge" :class="['flex flex-wrap items-center gap-2.5', hasTabs ? 'xl:pb-2.5' : '']">
        <slot name="badge"></slot>
        <slot name="actions"></slot>
      </div>
    </div>
    <p v-if="description" class="text-xs text-ios-secondary mt-3 max-w-2xl leading-normal font-normal">{{ description }}</p>
  </div>

  <div v-else class="mb-4 sm:mb-5 flex flex-col md:flex-row md:items-center justify-between gap-3">
    <div>
      <h1 class="text-ios-label tracking-normal flex items-center gap-2.5 text-xl font-bold leading-snug">
        <span>{{ title }}</span>
        <slot name="badge"></slot>
      </h1>
      <p v-if="description" class="text-xs text-ios-secondary mt-1 max-w-2xl leading-normal font-normal">
        {{ description }}
      </p>
    </div>

    <!-- Right Header Actions -->
    <div class="flex items-center gap-2.5 shrink-0">
      <slot name="actions"></slot>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import { useRoute } from 'vue-router';
import { pageTabs } from '../app/adminNav';
import SectionTabs from './SectionTabs.vue';

defineProps<{
  title: string;
  parent?: string;
  description?: string;
}>();

const route = useRoute();
const tabs = computed(() => pageTabs(route.path));
const hasTabs = computed(() => (tabs.value?.length ?? 0) > 1);
</script>
