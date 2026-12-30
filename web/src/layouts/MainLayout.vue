<template>
  <div class="flex h-screen w-screen overflow-hidden bg-ios-bg"
    @pointerover="onIntent" @pointerout="cancelIntent" @focusin="onIntent" @pointerdown="onIntent">
    <!-- Desktop & Tablet Sidebar -->
    <div :class="['hidden lg:block shrink-0 transition-all duration-300', sidebarCollapsed ? 'w-20' : 'w-56']">
      <AppSidebar :collapsed="sidebarCollapsed" @toggle="sidebarCollapsed = !sidebarCollapsed" />
    </div>

    <!-- Mobile Drawer Sidebar -->
    <div
      v-if="mobileSidebarOpen"
      class="fixed inset-0 z-50 lg:hidden flex"
    >
      <div class="fixed inset-0 bg-black/30 backdrop-blur-md transition-opacity" @click="mobileSidebarOpen = false"></div>
      <div class="relative z-10 w-72 h-full bg-[#F8F8FA]/95 backdrop-blur-2xl shadow-2xl border-r border-black/[0.06]">
        <AppSidebar :collapsed="false" />
      </div>
    </div>

    <!-- Main Content Area (Top bar removed as requested) -->
    <div class="flex-1 flex flex-col h-full min-w-0 overflow-hidden relative">
      <div v-if="navigating" role="progressbar" aria-label="正在打开页面" class="nav-progress absolute inset-x-0 top-0 z-40 h-0.5 overflow-hidden"></div>
      <!-- Mobile Sidebar Toggle (Floating button on mobile when topbar is removed) -->
      <button
        v-if="!mobileSidebarOpen"
        type="button"
        @click="mobileSidebarOpen = true"
        aria-label="打开导航"
        class="lg:hidden fixed top-3 left-3 z-30 w-9 h-9 rounded-xl bg-white/90 backdrop-blur-md border border-black/10 shadow-sm flex items-center justify-center text-ios-label"
      >
        <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h16M4 18h16" />
        </svg>
      </button>

      <!-- Scrollable Main View (Edge-to-edge flush for Canvas Studio, padded for normal pages) -->
      <main
        :class="[
          'flex-1 min-w-0 bg-ios-bg relative',
          isFluidPage
            ? 'h-full overflow-hidden flex flex-col px-0 pb-0 pt-16 lg:pt-0'
            : 'overflow-y-auto px-4 sm:px-6 lg:px-8 pb-6 sm:pb-8 pt-16 lg:pt-8'
        ]"
      >
        <!-- Full-height pages have no page header, so their tabs sit here. -->
        <SectionTabs v-if="isFluidPage && fluidTabs" :pages="fluidTabs" class="shrink-0 border-b border-black/[0.08] px-4 lg:px-8 lg:pt-8" />
        <div :class="isFluidPage ? 'flex-1 min-h-0 w-full' : 'max-w-[1536px] mx-auto w-full'">
          <!-- Keyed by path (not fullPath) so a different :id always gets a fresh
               instance, while query-only changes such as ?tab= keep the page. -->
          <router-view v-slot="{ Component, route: viewRoute }">
            <transition name="fade-fast">
              <component :is="Component" :key="viewRoute.path" />
            </transition>
          </router-view>
        </div>
      </main>
    </div>

    <!-- Global Toast Container -->
    <ToastContainer />
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch } from 'vue';
import { useRoute, useRouter, loadRouteLocation } from 'vue-router';
import { allowPreload, preloadWhenIdle } from '../app/preload';
import { changeCount, hasPendingReads } from '../app/apiClient';
import { pageId, warmReads } from '../app/instantLoad';
import { viewerCanOpen } from '../app/guards';
import { isViewer } from '../app/auth';
import { navigating } from '../app/navigationProgress';
import { pageTabs } from '../app/adminNav';
import AppSidebar from '../components/AppSidebar.vue';
import SectionTabs from '../components/SectionTabs.vue';
import ToastContainer from '../components/ToastContainer.vue';

const route = useRoute();
const router = useRouter();
let intentTimer: ReturnType<typeof setTimeout> | undefined;
let pendingLink: Element | null = null;
const warming = new Set<string>();

function cancelIntent(event?: PointerEvent) {
  if (event?.relatedTarget instanceof Node && pendingLink?.contains(event.relatedTarget)) return;
  clearTimeout(intentTimer);
  pendingLink = null;
}
function onIntent(event: PointerEvent | FocusEvent) {
  if (!allowPreload() || !(event.target instanceof Element)) return;
  // data-href marks cards and rows that open a page without being a link.
  const link = event.target.closest('a[href^="/"], [data-href]');
  if (!link || link.hasAttribute('download')) return;
  const url = new URL(link.getAttribute('data-href') ?? link.getAttribute('href')!, location.origin);
  if (url.origin !== location.origin) return;
  if (event.type === 'pointerover' && (pendingLink === link || (event as PointerEvent).pointerType === 'touch')) return;
  cancelIntent();
  const target = router.resolve(url.pathname + url.search);
  if (!target.meta.adminPage || (target.path === route.path && pageId(target.fullPath) === pageId(route.fullPath)) || warming.has(target.fullPath)) return;
  pendingLink = link;
  const start = () => {
    pendingLink = null;
    warming.add(target.fullPath);
    // Neither mounts the page nor passes its guard.
    if (canOpen(target.path)) void warmReads(target.fullPath, 10000);
    void loadRouteLocation(target).catch(error => console.warn('页面预加载失败', error))
      .finally(() => warming.delete(target.fullPath));
  };
  if (event.type === 'pointerover') intentTimer = setTimeout(start, 100);
  else start();
}
watch(() => route.fullPath, () => { cancelIntent(); mobileSidebarOpen.value = false; });
onUnmounted(() => cancelIntent());

// Most visited first.
const pages = ['/nodes', '/nodes/_', '/users', '/dashboard', '/proxy/nodes', '/routing/client', '/proxy/tunnels', '/proxy/groups', '/proxy/relay',
  '/routing/rules', '/routing/services', '/nodes/versions', '/system/tasks', '/system/backups', '/system/operations', '/system/settings', '/access'];
function canOpen(path: string) { return !isViewer.value || viewerCanOpen(path); }
let stopPreload: (() => void) | undefined, rewarmTimer: ReturnType<typeof setInterval> | undefined;
let preparedAt = -1, seenAt = -1;
function prepare() {
  stopPreload?.();
  preparedAt = changeCount();
  stopPreload = preloadWhenIdle(pages.filter(canOpen)
    .map(path => () => Promise.all([loadRouteLocation(router.resolve(path)), warmReads(path)])), hasPendingReads);
}
onMounted(() => {
  if (!allowPreload()) return;
  prepare();
  // A write makes the prepared data outdated; read it again once edits have paused.
  rewarmTimer = setInterval(() => {
    const now = changeCount();
    if (now !== preparedAt && now === seenAt && !document.hidden) prepare();
    seenAt = now;
  }, 5000);
});
onUnmounted(() => { stopPreload?.(); clearInterval(rewarmTimer); });
const sidebarCollapsed = ref(false);
const mobileSidebarOpen = ref(false);

const isFluidPage = computed(() => {
  return route.meta?.fluid === true || route.path.startsWith('/proxy/relay');
});
const fluidTabs = computed(() => pageTabs(route.path));
</script>

<style scoped>
@media (prefers-reduced-motion: no-preference) {
  .fade-fast-enter-active { transition: opacity 90ms ease-out; }
  .fade-fast-enter-from { opacity: 0.65; }
}
.fade-fast-leave-active { display: none; }
.nav-progress::before {
  content: '';
  position: absolute;
  inset: 0;
  width: 40%;
  background: #007AFF;
  animation: nav-progress 1s ease-in-out infinite;
}
@keyframes nav-progress {
  from { transform: translateX(-100%); }
  to { transform: translateX(250%); }
}
@media (prefers-reduced-motion: reduce) {
  .nav-progress::before { width: 100%; animation: none; }
}
</style>
