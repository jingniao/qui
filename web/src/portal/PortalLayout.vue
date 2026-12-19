<template>
  <div class="min-h-screen bg-[#F8F8FA] text-ios-label">
    <header class="bg-white border-b border-black/[0.08] px-4 sm:px-6 py-4 flex justify-between items-center gap-3">
      <span class="font-semibold truncate">{{ name }} <span v-if="preview" class="text-ios-blue text-xs">只读预览</span></span>
      <router-link v-if="preview" to="/users" class="ios-btn-secondary shrink-0">返回用户管理</router-link>
      <button v-else class="ios-btn-secondary shrink-0" :disabled="leaving" @click="logout">
        {{ portalState.session?.ownerPortal ? '返回后台' : '退出登录' }}
      </button>
    </header>
    <main class="max-w-6xl mx-auto p-4 sm:p-6 space-y-6">
      <p v-if="sessionError" role="status" class="text-sm text-ios-red">{{ sessionError }}</p>
      <nav class="flex gap-2 overflow-x-auto flex-nowrap -mx-1 px-1 pb-1">
        <button v-for="item in sections" :key="item.id" class="ios-btn-secondary portal-nav-item whitespace-nowrap" :aria-current="section === item.id ? 'page' : undefined"
          @pointerenter="warmSection(item.id, true)" @focus="warmSection(item.id, true)" @click="navigate(item.id)">{{ item.label }}</button>
      </nav>
      <PortalPage :section="section" :preview="preview" :snapshot="snapshot" />
    </main>
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { portalAPI, portalState, refreshPortalSession, type Snapshot } from './api';
import { warmSection } from './sections';
import PortalPage from './PortalPage.vue';
const props = defineProps<{ preview?: boolean; snapshot?: Snapshot }>();
const route = useRoute(), router = useRouter(), previewSection = ref('overview');
const sections = [{ id: 'overview', label: '概览' }, { id: 'subscription', label: '订阅' }, { id: 'nodes', label: '节点' }, { id: 'traffic', label: '流量' }, { id: 'account', label: '账号' }];
const section = computed(() => props.preview ? previewSection.value : String(route.params.section || 'overview'));
const name = computed(() => {
  const me = props.preview ? props.snapshot?.me : portalState.session?.currentUser;
  return me?.displayName || me?.username || '我的账号';
});
function navigate(id: string) { if (props.preview) previewSection.value = id; else void router.push('/portal/' + id); }
const sessionError = ref('');
async function visibilityChanged() {
  if (props.preview || document.visibilityState !== 'visible') return;
  try { await refreshPortalSession(); sessionError.value = ''; }
  catch (error) { sessionError.value = (error as Error).message; }
}
onMounted(() => document.addEventListener('visibilitychange', visibilityChanged));
onUnmounted(() => document.removeEventListener('visibilitychange', visibilityChanged));
const leaving = ref(false);
async function logout() {
  if (leaving.value) return;
  const returnToAdmin = portalState.session?.ownerPortal;
  leaving.value = true;
  try {
    await portalAPI.logout();
    if (returnToAdmin) window.location.replace('/dashboard');
    else await router.replace('/');
  } catch (e) {
    leaving.value = false;
    window.alert((e as Error).message);
  }
}
</script>
<style scoped>
.portal-nav-item[aria-current] {
  color: #0071e3;
  background: #edf5ff;
  border-color: #c7dffb;
  font-weight: 600;
}
@media (max-width: 639px) {
  .portal-nav-item { flex: 1; min-width: 0; padding: 0 6px; }
}
</style>
