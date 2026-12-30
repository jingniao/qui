<template>
  <aside
    :class="[
      'h-full bg-[#F8F8FA]/95 backdrop-blur-xl text-ios-label flex flex-col border-r border-black/[0.06] transition-all duration-300 select-none w-full relative',
      isCollapsed ? 'z-50' : 'z-40'
    ]"
  >
    <!-- Brand Logo & Title -->
    <div :class="['h-16 flex items-center border-b border-black/[0.05] shrink-0 transition-all', isCollapsed ? 'justify-center px-0' : 'justify-between px-3']">
      <router-link
        v-if="!isCollapsed"
        to="/dashboard"
        :class="['flex items-center min-w-0 overflow-hidden group gap-2.5 flex-1']"
      >
        <div class="w-9 h-9 rounded-[10px] bg-gradient-to-tr from-[#0071E3] to-[#5856D6] flex items-center justify-center text-white shrink-0 shadow-[0_3px_10px_rgba(0,113,227,0.25)] group-hover:scale-105 transition-transform">
          <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.2" d="M13 10V3L4 14h7v7l9-11h-7z" />
          </svg>
        </div>
        <div class="flex flex-col min-w-0 truncate">
          <span class="font-semibold text-ios-label text-sm tracking-normal truncate leading-snug">{{ authState.platformName || 'Proxy Control' }}</span>
        </div>
      </router-link>

      <div v-if="isCollapsed" class="flex items-center justify-center">
        <NotificationBell :collapsed="true" />
      </div>

      <div v-if="!isCollapsed" class="flex items-center gap-1 shrink-0 ml-1.5">
        <NotificationBell :collapsed="false" />
        <button
          type="button"
          @click="toggleCollapse"
          class="hidden lg:flex w-7 h-7 rounded-lg text-ios-tertiary hover:text-ios-label hover:bg-black/[0.05] items-center justify-center transition-colors shrink-0"
          title="折叠导航栏"
        >
          <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <rect x="3" y="4" width="18" height="16" rx="2.5" stroke-width="1.8" />
            <path d="M9 4v16" stroke-width="1.8" />
            <path d="M16 9.5L13.5 12l2.5 2.5" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
        </button>
      </div>
    </div>

    <!-- One entry per section; the pages inside a section are tabs at the top of the page. -->
    <nav aria-label="主导航" :class="['flex-1 min-h-0 px-3 py-3', isCollapsed ? 'overflow-visible' : 'overflow-y-auto scrollbar-thin']">
      <div v-for="(group, index) in groups" :key="index" class="space-y-1">
        <template v-if="group.label">
          <div v-if="isCollapsed" class="mx-3 !my-2.5 h-px bg-black/[0.08]"></div>
          <p v-else class="px-3.5 pt-5 pb-1 text-xs font-semibold text-ios-tertiary">{{ group.label }}</p>
        </template>
        <div v-for="section in group.sections" :key="section.base" class="relative group/item">
          <router-link
            :to="section.pages[0].path"
            :aria-label="section.label"
            :aria-current="inSection(section, route.path) ? 'true' : undefined"
            :class="[
              'flex items-center h-11 rounded-2xl border text-base transition-colors select-none',
              isCollapsed ? 'w-11 mx-auto justify-center' : 'gap-3.5 px-3.5',
              inSection(section, route.path)
                ? 'bg-ios-blue/10 border-ios-blue/25 text-ios-label font-semibold'
                : 'border-transparent text-ios-secondary font-medium hover:text-ios-label hover:bg-black/[0.04]'
            ]"
          >
            <svg
              :class="['w-5 h-5 shrink-0', inSection(section, route.path) ? 'text-ios-blue' : '']"
              fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true"
            >
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" :d="section.iconPath" />
            </svg>
            <span v-if="!isCollapsed" class="truncate">{{ section.label }}</span>
          </router-link>
          <div
            v-if="isCollapsed"
            class="absolute left-full top-1/2 -translate-y-1/2 ml-2.5 hidden group-hover/item:flex items-center px-2.5 py-1 rounded-lg bg-neutral-900/90 text-white text-xs font-medium whitespace-nowrap shadow-lg backdrop-blur-md z-50 pointer-events-none"
          >
            {{ section.label }}
          </div>
        </div>
      </div>
    </nav>

    <div v-if="isOwner" class="shrink-0 border-t border-black/[0.05] px-3 pt-3">
      <button type="button" class="w-full flex items-center justify-center gap-2 rounded-xl text-sm font-medium text-ios-blue bg-ios-blue/[0.07] hover:bg-ios-blue/[0.13] transition-colors h-10"
        title="切换到用户端" aria-label="切换到用户端" :aria-busy="switchingPortal" :disabled="switchingPortal" @click="switchPortal">
        <svg aria-hidden="true" class="w-4 h-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M3 7h17l-4-4M21 17H4l4 4" />
        </svg>
        <span v-if="!isCollapsed">{{ switchingPortal ? '切换中…' : '切换到用户端' }}</span>
      </button>
    </div>
    <div v-if="!isCollapsed" class="p-3 space-y-2 shrink-0">
      <!-- User Card with Profile & Logout -->
      <div class="flex items-center justify-between gap-2 p-2 rounded-2xl bg-white border border-black/[0.06] shadow-2xs">
        <button
          type="button"
          @click="userCenterOpen = true"
          class="flex items-center gap-2.5 min-w-0 flex-1 text-left group transition-opacity"
          title="点击打开用户中心"
        >
          <div class="w-8 h-8 rounded-full bg-gradient-to-tr from-[#0071E3] to-[#5856D6] text-white font-semibold flex items-center justify-center shrink-0 text-xs shadow-sm group-hover:scale-105 transition-transform">
            {{ userInitial }}
          </div>
          <div class="min-w-0 flex-1 truncate">
            <div class="text-xs font-medium text-ios-label truncate group-hover:text-ios-blue transition-colors">
              {{ authState.currentUser?.displayName || authState.currentUser?.username || '用户' }}
            </div>
            <div class="text-xs text-ios-tertiary mt-0.5 group-hover:text-ios-blue transition-colors">用户中心 &rsaquo;</div>
          </div>
        </button>

        <button
          type="button"
          @click="handleLogout"
          class="flex items-center gap-1 px-2 py-1.5 text-xs text-ios-secondary hover:text-ios-red hover:bg-ios-red/10 rounded-xl transition-colors shrink-0 font-medium"
          title="退出登录"
        >
          <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M17 16l4-4m0 0l-4-4m4 4H7m6 4v1a3 3 0 01-3 3H6a3 3 0 01-3-3V7a3 3 0 013-3h4a3 3 0 013 3v1" />
          </svg>
          <span>退出</span>
        </button>
      </div>
    </div>

    <!-- Collapsed mode User Profile & Logout -->
    <div v-else class="p-2 flex flex-col items-center space-y-2 shrink-0">
      <!-- User Center Avatar Button -->
      <div class="relative group/user">
        <button
          type="button"
          @click="userCenterOpen = true"
          class="w-10 h-10 rounded-xl bg-gradient-to-tr from-[#0071E3] to-[#5856D6] text-white font-semibold flex items-center justify-center text-xs shadow-sm hover:scale-105 transition-transform"
          title="用户中心"
        >
          {{ userInitial }}
        </button>
        <div class="absolute left-full top-1/2 -translate-y-1/2 ml-2.5 hidden group-hover/user:flex items-center px-2.5 py-1 rounded-lg bg-neutral-900/90 text-white text-xs font-medium whitespace-nowrap shadow-lg backdrop-blur-md z-50 pointer-events-none">
          用户中心 ({{ authState.currentUser?.displayName || authState.currentUser?.username }})
        </div>
      </div>

      <!-- Logout Button -->
      <div class="relative group/logout">
        <button
          type="button"
          @click="handleLogout"
          class="w-10 h-10 rounded-xl bg-white border border-black/[0.08] shadow-2xs text-ios-tertiary hover:text-ios-red hover:border-ios-red/30 hover:bg-ios-red/5 flex items-center justify-center transition-colors"
          title="退出登录"
        >
          <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M17 16l4-4m0 0l-4-4m4 4H7m6 4v1a3 3 0 01-3 3H6a3 3 0 01-3-3V7a3 3 0 013-3h4a3 3 0 013 3v1" />
          </svg>
        </button>
        <div class="absolute left-full top-1/2 -translate-y-1/2 ml-2.5 hidden group-hover/logout:flex items-center px-2.5 py-1 rounded-lg bg-neutral-900/90 text-white text-xs font-medium whitespace-nowrap shadow-lg backdrop-blur-md z-50 pointer-events-none">
          退出登录
        </div>
      </div>
    </div>

    <!-- Sidebar Footer Toggle -->
    <div v-if="isCollapsed" :class="['border-t border-black/[0.05] flex items-center shrink-0 transition-all', isCollapsed ? 'justify-center p-2.5' : 'justify-between p-3 text-xs text-ios-tertiary']">
      <div :class="['relative group/expand', isCollapsed ? 'flex justify-center' : '']">
        <button
          type="button"
          @click="toggleCollapse"
          :class="[
            'flex items-center justify-center transition-all font-medium active:scale-95',
            isCollapsed
              ? 'w-10 h-10 rounded-xl bg-white border border-black/[0.08] shadow-2xs text-ios-secondary hover:text-ios-label hover:bg-[#F5F5F7]'
              : 'gap-1.5 px-2.5 py-1.5 rounded-lg text-xs text-ios-tertiary hover:text-ios-label hover:bg-black/[0.05]'
          ]"
          :title="!isCollapsed ? '收起侧栏' : undefined"
        >
          <svg
            :class="['shrink-0 transition-colors', isCollapsed ? 'w-4 h-4' : 'w-3.5 h-3.5']"
            fill="none"
            viewBox="0 0 24 24"
            stroke="currentColor"
          >
            <!-- macOS Sidebar Toggle Icon -->
            <rect x="3" y="4" width="18" height="16" rx="2.5" stroke-width="1.8" />
            <path d="M9 4v16" stroke-width="1.8" />
            <path v-if="isCollapsed" d="M14 9.5l2.5 2.5-2.5 2.5" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
            <path v-else d="M16 9.5L13.5 12l2.5 2.5" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
          <span v-if="!isCollapsed">收起侧栏</span>
        </button>

        <!-- Tooltip for collapsed footer button -->
        <div
          v-if="isCollapsed"
          class="absolute left-full top-1/2 -translate-y-1/2 ml-2.5 hidden group-hover/expand:flex items-center px-2.5 py-1 rounded-lg bg-neutral-900/90 text-white text-xs font-medium whitespace-nowrap shadow-lg backdrop-blur-md z-50 pointer-events-none"
        >
          展开侧栏
        </div>
      </div>
    </div>
  </aside>

  <!-- User Center Modal / Drawer -->
  <FormDrawer
    v-model="userCenterOpen"
    title="用户中心"
    width="lg"
    :showFooter="false"
  >
    <div class="space-y-6">
      <!-- Profile Information Card -->
      <div class="p-4 rounded-2xl bg-[#F5F5F7] border border-black/[0.05] flex items-center justify-between">
        <div class="flex items-center gap-3.5">
          <div class="w-12 h-12 rounded-full bg-gradient-to-tr from-[#0071E3] to-[#5856D6] text-white text-base font-semibold flex items-center justify-center shadow-md">
            {{ userInitial }}
          </div>
          <div>
            <div class="flex items-center gap-2">
              <span class="text-sm font-semibold text-ios-label">{{ authState.currentUser?.displayName || authState.currentUser?.username }}</span>
              <span class="text-xs text-ios-secondary">
                {{ authState.currentUser?.role }}
              </span>
            </div>
            <div class="text-xs text-ios-tertiary mt-0.5">
              用户名: {{ authState.currentUser?.username }}
            </div>
          </div>
        </div>

        <router-link
          v-if="isOwner"
          to="/portal-preview"
          @click="userCenterOpen = false"
          class="ios-btn-secondary text-xs"
        >
          前台预览
        </router-link>
      </div>

      <!-- Password Change Section -->
      <div class="p-4 rounded-2xl bg-white border border-black/[0.08] shadow-2xs space-y-4">
        <div class="border-b border-black/[0.06] pb-2.5">
          <h4 class="text-xs font-semibold text-ios-label uppercase tracking-wider">修改登录密码</h4>
          <p class="text-xs text-ios-tertiary mt-0.5">修改后所有设备的活跃会话将失效，需使用新密码重新登录。</p>
        </div>

        <form @submit.prevent="submitPassword" class="space-y-3">
          <div>
            <label class="block text-xs font-medium text-ios-secondary mb-1">当前密码</label>
            <input
              v-model="currentPassword"
              type="password"
              placeholder="请输入当前登录密码"
              class="form-input-base"
              autocomplete="current-password"
            />
          </div>
          <div>
            <label class="block text-xs font-medium text-ios-secondary mb-1">新密码</label>
            <input
              v-model="newPassword" minlength="12" maxlength="128"
              type="password"
              placeholder="请输入新密码（12–128 位）"
              class="form-input-base"
              autocomplete="new-password"
            />
          </div>
          <div>
            <label class="block text-xs font-medium text-ios-secondary mb-1">确认新密码</label>
            <input
              v-model="confirmPassword"
              type="password"
              placeholder="请再次输入新密码"
              class="form-input-base"
              autocomplete="new-password"
            />
          </div>

          <div class="pt-2 flex justify-end">
            <button
              type="submit"
              :disabled="passwordBusy"
              class="ios-dialog-btn-primary"
            >
              <svg v-if="passwordBusy" class="animate-spin -ml-0.5 h-3.5 w-3.5 text-white" fill="none" viewBox="0 0 24 24">
                <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
              </svg>
              <span>{{ passwordBusy ? '正在更新...' : '保存新密码' }}</span>
            </button>
          </div>
        </form>
      </div>

      <!-- Quick Actions / Logout in Drawer -->
      <div class="pt-1 flex items-center justify-between border-t border-black/[0.06]">
        <span class="text-xs text-ios-tertiary">当前已安全连接到平台</span>
        <button
          type="button"
          @click="handleLogout"
          class="ios-btn-danger text-xs flex items-center gap-1.5"
        >
          <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M17 16l4-4m0 0l-4-4m4 4H7m6 4v1a3 3 0 01-3 3H6a3 3 0 01-3-3V7a3 3 0 013-3h4a3 3 0 013 3v1" />
          </svg>
          <span>退出当前账号</span>
        </button>
      </div>
    </div>
  </FormDrawer>
</template>

<script setup lang="ts">
import { ref, computed } from 'vue';
import { useRoute } from 'vue-router';
import { authState, isOwner, logout, clearSession } from '../app/auth';
import { goToAdminLogin } from '../app/adminEntry';
import { inSection, visibleNavGroups } from '../app/adminNav';
import { request } from '../app/apiClient';
import { showToast } from '../app/api';
import FormDrawer from './FormDrawer.vue';
import NotificationBell from './NotificationBell.vue';

interface Props {
  collapsed?: boolean;
}

const props = withDefaults(defineProps<Props>(), {
  collapsed: false
});

const emit = defineEmits<{
  (e: 'toggle'): void;
}>();

const route = useRoute();
const internalCollapsed = ref(false);

const isCollapsed = computed(() => {
  return props.collapsed ?? internalCollapsed.value;
});

function toggleCollapse() {
  internalCollapsed.value = !internalCollapsed.value;
  emit('toggle');
}

// User Center state
const userCenterOpen = ref(false);
const switchingPortal = ref(false);
async function switchPortal() {
  if (switchingPortal.value) return;
  switchingPortal.value = true;
  try {
    await request<void>('/auth/switch-portal', 'POST');
    // Drop any previous portal identity and its cached data before rendering.
    window.location.assign('/portal/overview');
  } catch (error) {
    switchingPortal.value = false;
    showToast((error as Error).message, 'error');
  }
}
const currentPassword = ref('');
const newPassword = ref('');
const confirmPassword = ref('');
const passwordBusy = ref(false);

const userInitial = computed(() => {
  const name = authState.currentUser?.displayName || authState.currentUser?.username || 'U';
  return name.charAt(0).toUpperCase();
});

async function handleLogout() {
  try {
    await logout();
  } catch {
    // Ignore logout failures
  } finally {
    clearSession();
    userCenterOpen.value = false;
    goToAdminLogin();
  }
}

async function submitPassword() {
  if (!currentPassword.value || !newPassword.value) {
    showToast('请输入当前密码和新密码', 'error');
    return;
  }
  if (newPassword.value.length < 12 || newPassword.value.length > 128) {
    showToast('新密码长度必须为 12–128 位', 'error');
    return;
  }
  if (newPassword.value !== confirmPassword.value) {
    showToast('两次输入的新密码不一致', 'error');
    return;
  }
  passwordBusy.value = true;
  try {
    await request('/auth/password', 'PUT', { currentPassword: currentPassword.value, newPassword: newPassword.value });
    userCenterOpen.value = false;
    currentPassword.value = '';
    newPassword.value = '';
    confirmPassword.value = '';
    showToast('密码已修改，请重新登录');
    clearSession();
    goToAdminLogin();
  } catch (e) {
    showToast((e as Error).message, 'error');
  } finally {
    passwordBusy.value = false;
  }
}

const groups = computed(visibleNavGroups);
</script>
