<template>
  <!-- On wide screens the list and the panel fill the window and scroll on their own. -->
  <div class="lg:flex lg:h-[calc(100dvh-4rem)] lg:flex-col">
    <div :class="{ 'hidden lg:block': openedId }">
      <PageHeader title="用户管理" parent="用户管理">
        <template #lead>
          <form class="relative w-full lg:max-w-sm" role="search" @submit.prevent="searchNow">
            <svg class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ios-tertiary" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
            </svg>
            <input v-model="keyword" class="ios-search-input" aria-label="搜索用户" placeholder="搜索用户名或显示名称" />
            <button v-if="keyword" type="button" class="absolute right-2 top-1/2 -translate-y-1/2 px-1.5 text-base text-ios-tertiary hover:text-ios-label" aria-label="清空搜索" @click="keyword = ''; searchNow()">×</button>
          </form>
        </template>
        <template #actions>
          <button type="button" class="ios-btn-secondary" @click="adminsVisible = true">管理员<span v-if="admins.length" class="tabular-nums">{{ admins.length }}</span></button>
          <button v-if="isOwner" type="button" class="ios-btn-primary" @click="openCreate">
            <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.2" d="M12 4v16m8-8H4" /></svg>
            新增用户
          </button>
        </template>
      </PageHeader>
    </div>
    <!-- The navigation button floats at the top left on small screens. -->
    <button v-if="openedId" type="button" class="-ml-2 mb-3 flex h-9 w-9 items-center justify-center rounded-full text-ios-label hover:bg-black/[0.05] lg:hidden" aria-label="返回用户列表" @click="closePanel">
      <svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 5l-7 7 7 7" /></svg>
    </button>

    <div class="grid grid-cols-1 gap-4 lg:min-h-0 lg:flex-1 lg:grid-cols-[16rem_minmax(0,1fr)] lg:grid-rows-1 xl:grid-cols-[19rem_minmax(0,1fr)]">
      <div :class="['panel-card min-h-0 flex-col overflow-hidden', openedId ? 'hidden lg:flex' : 'flex']">
        <div class="min-h-0 flex-1 scrollbar-thin lg:overflow-y-auto">
          <ErrorState v-if="error" class="!m-3" :message="error" @retry="load()" />
          <LoadingSkeleton v-if="loading && !display.ready" :rows="6" row-class="h-[4.25rem] px-4" />
          <p v-else-if="display.ready && !users.length" class="px-4 py-14 text-center text-sm text-ios-tertiary">{{ keyword ? `没有找到“${keyword}”` : '还没有用户' }}</p>
          <button
            v-for="user in users"
            :key="user.id"
            type="button"
            :data-href="`/users?user=${user.id}`"
            :aria-current="user.id === shownId ? 'true' : undefined"
            :class="['flex h-[4.25rem] w-full items-center gap-3 border-b border-black/[0.05] px-4 text-left transition-colors', user.id === shownId ? 'lg:bg-ios-blue/10' : 'hover:bg-black/[0.02]']"
            @click="select(user.id)"
          >
            <span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-ios-blue/10 text-sm font-semibold text-ios-blue" aria-hidden="true">{{ Array.from(user.displayName || user.username)[0]?.toUpperCase() }}</span>
            <span class="min-w-0 flex-1">
              <span class="block truncate text-sm font-semibold text-ios-label">{{ user.displayName || user.username }}</span>
              <span class="block truncate text-xs text-ios-tertiary">@{{ user.username }}</span>
            </span>
            <span class="shrink-0 text-right text-sm">
              <TrafficValue :bytes="user.usedTraffic" />
              <span v-if="userNotice(user)" :class="['block text-xs', noticeClass[userNotice(user)!.tone]]">{{ userNotice(user)!.text }}</span>
            </span>
          </button>
        </div>
        <div v-if="display.ready" class="shrink-0 border-t border-black/[0.06] px-4 py-2.5 text-xs text-ios-tertiary">
          <Pagination v-if="total > pageSize" :total="total" :current-page="page" :page-size="pageSize" @update:page="changePage" />
          <template v-else>{{ keyword ? `找到 ${total} 个用户` : `共 ${total} 个用户` }}</template>
        </div>
      </div>

      <UserPanel
        v-if="shownId"
        ref="panel"
        :class="{ 'hidden lg:flex': !openedId }"
        :user-id="shownId"
        :listed="users.find(user => user.id === shownId)"
        @updated="showUpdated"
        @removed="removed"
      />
      <div v-else-if="!display.ready && !error" class="panel-card hidden min-h-0 overflow-hidden px-6 py-5 lg:block"><UserPanelSkeleton /></div>
    </div>

    <!-- 新增用户 -->
    <FormDrawer v-model="drawer" width="xl" title="新增用户" :loading="saving" confirm-text="保存用户" @confirm="save">
      <div class="space-y-4 text-xs">
        <div class="grid gap-4 sm:grid-cols-2">
          <label class="block font-medium text-ios-secondary">
            用户名
            <input v-model="form.username" class="form-input-base mt-1.5" maxlength="64" placeholder="代理凭据与用户门户登录使用的名称" />
          </label>
          <label class="block font-medium text-ios-secondary">
            显示名称
            <input v-model="form.displayName" class="form-input-base mt-1.5" maxlength="80" placeholder="用户别名 / 备注名" />
          </label>
          <label class="block font-medium text-ios-secondary">
            状态
            <select v-model="form.status" class="form-input-base mt-1.5">
              <option value="active">启用</option>
              <option value="disabled">禁用</option>
            </select>
          </label>
          <label class="block font-medium text-ios-secondary">
            到期时间（{{ authState.timezone }}）
            <input v-model="expiresLocal" class="form-input-base mt-1.5" type="datetime-local" />
          </label>
          <label class="block font-medium text-ios-secondary">
            流量额度（GiB，0 为不限）
            <input v-model.number="trafficGiB" class="form-input-base mt-1.5" type="number" min="0" max="1000000" />
          </label>
          <label class="block font-medium text-ios-secondary">
            同时在线设备上限（0 为不限）
            <input v-model.number="form.deviceLimit" class="form-input-base mt-1.5" type="number" min="0" max="100" step="1" />
          </label>
        </div>
        <details class="leading-relaxed text-ios-tertiary"><summary class="cursor-pointer">同时在线设备上限的限制与隐私</summary><p v-for="help in deviceLimitHelp" :key="help" class="mt-1.5">{{ help }}</p></details>

        <div class="space-y-3 rounded-2xl border border-black/[0.06] bg-ios-bg p-4">
          <label class="flex items-center gap-2 text-sm font-medium text-ios-label"><input v-model="portalEnabled" type="checkbox" />允许登录用户门户</label>
          <template v-if="portalEnabled">
            <div class="grid gap-4 sm:grid-cols-2">
              <label class="block font-medium text-ios-secondary">
                初始登录密码（12～128 个字符）
                <input v-model="portalPassword" class="form-input-base mt-1.5" type="password" autocomplete="new-password" maxlength="128" />
              </label>
              <label class="block font-medium text-ios-secondary">
                确认密码
                <input v-model="portalPasswordConfirm" class="form-input-base mt-1.5" type="password" autocomplete="new-password" maxlength="128" />
              </label>
            </div>
            <p class="text-ios-tertiary">用户在面板根地址用上面的用户名和这个密码登录门户。</p>
          </template>
        </div>

        <label class="block font-medium text-ios-secondary">
          备注
          <textarea v-model="form.remark" class="form-input-base mt-1.5" maxlength="300" rows="2" placeholder="可选填写用户相关备忘信息…"></textarea>
        </label>
      </div>
    </FormDrawer>

    <!-- 管理员 -->
    <FormDrawer v-model="adminsVisible" width="lg" title="管理员" :show-footer="false">
      <ErrorState v-if="adminError" class="!my-0" :message="adminError" @retry="load()" />
      <LoadingSkeleton v-if="optionsLoading && !admins.length" :rows="2" row-class="h-16" />
      <div v-for="admin in admins" :key="admin.id" class="flex min-h-[4rem] items-center gap-3 border-b border-black/[0.06] last:border-b-0">
        <span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-ios-blue/10 text-sm font-semibold text-ios-blue" aria-hidden="true">{{ (admin.displayName || admin.username).slice(0, 1).toUpperCase() }}</span>
        <div class="min-w-0 flex-1">
          <p class="truncate text-sm font-semibold">{{ admin.displayName || admin.username }}<span v-if="admin.status !== 'active'" class="ml-2 text-xs font-normal text-ios-tertiary">已禁用</span></p>
          <p class="truncate text-xs text-ios-tertiary">@{{ admin.username }}，{{ admin.role === 'Owner' ? '系统管理员，不能删除' : '审计管理员，只能查看' }}</p>
        </div>
        <RowMenu v-if="admin.role === 'Viewer' && isOwner" label="•••" class="h-8 w-9 shrink-0 rounded-lg text-ios-secondary hover:bg-black/[0.05]" :aria-label="`${admin.username}的操作`">
          <button type="button" role="menuitem" @click="openResetAdmin(admin)">重置密码</button>
          <button type="button" role="menuitem" @click="confirmAdminAction(admin, 'status')">{{ admin.status === 'active' ? '禁用' : '启用' }}</button>
          <button type="button" role="menuitem" @click="confirmAdminAction(admin, 'revoke')">撤销会话</button>
          <button type="button" role="menuitem" class="text-ios-red" @click="confirmAdminAction(admin, 'delete')">删除</button>
        </RowMenu>
      </div>
      <button v-if="isOwner" type="button" class="ios-btn-secondary" @click="openCreateAdmin">创建管理员</button>
    </FormDrawer>

    <!-- 创建 / 重置管理员 (Viewer) -->
    <FormDrawer
      v-model="adminDrawer"
      :title="resetAdminTarget ? '重置管理员密码' : '创建平台管理员 (Viewer)'"
      :description="resetAdminTarget ? '重置密码后，该管理员现有会话将立即失效。' : 'Viewer 仅具备查看系统总览、服务器状态与审计记录权限。'"
      :loading="adminSaving"
      @confirm="saveAdmin"
    >
      <div class="space-y-4 text-xs">
        <label v-if="!resetAdminTarget" class="block font-medium text-ios-secondary">
          <span>管理员用户名</span>
          <input v-model="adminForm.username" class="form-input-base mt-1.5" maxlength="64" placeholder="例如 ops_viewer" />
        </label>
        <label v-if="!resetAdminTarget" class="block font-medium text-ios-secondary">
          <span>显示名称</span>
          <input v-model="adminForm.displayName" class="form-input-base mt-1.5" maxlength="40" placeholder="例如 运维只读" />
        </label>
        <label class="block font-medium text-ios-secondary">
          <span>密码（12～128 个字符）</span>
          <input v-model="adminForm.password" class="form-input-base mt-1.5" type="password" autocomplete="new-password" maxlength="128" placeholder="填写安全登录密码" />
        </label>
      </div>
    </FormDrawer>

    <ConfirmDialog v-model="adminConfirmVisible" title="确认管理员操作" :message="adminConfirmationMessage" @confirm="executeAdminAction" />
  </div>
</template>

<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { invalidatesRead, request, type Page } from '../../../app/apiClient';
import { retainedQuery, removePageItem } from '../../../app/retainedQuery';
import { throttleTrailing } from '../../../app/nodeStatusEvents';
import { deviceLimitHelp } from '../../../app/deviceLimit';
import { ref, reactive, computed, watch, onMounted, onUnmounted } from 'vue';
import { onBeforeRouteLeave, onBeforeRouteUpdate, useRoute, useRouter } from 'vue-router';
import { userAPI, type ProxyUser, type UserInput } from '../api';
import { createUserWithPortalLogin, portalLoginFailureMessage, portalPasswordError } from '../portalLogin';
import { GiB, userNotice, type UserNotice } from '../userRules';
import type { AdminUser } from '../../../types';
import { authState, isOwner } from '../../../app/auth';
import { utcInput } from '../../../app/time';
import { showToast } from '../../../app/api';
import PageHeader from '../../../components/PageHeader.vue';
import Pagination from '../../../components/Pagination.vue';
import TrafficValue from '../../../components/TrafficValue.vue';
import FormDrawer from '../../../components/FormDrawer.vue';
import ConfirmDialog from '../../../components/ConfirmDialog.vue';
import ErrorState from '../../../components/ErrorState.vue';
import LoadingSkeleton from '../../../components/LoadingSkeleton.vue';
import RowMenu from '../../../components/RowMenu.vue';
import UserPanel from '../components/UserPanel.vue';
import UserPanelSkeleton from '../components/UserPanelSkeleton.vue';

const pageSize = 20;
const users = ref<ProxyUser[]>([]);
const admins = ref<AdminUser[]>([]);
const optionsLoading = ref(false);
const adminError = ref('');
const total = ref(0);
const page = ref(1);
const keyword = ref('');
const loading = ref(false);
const error = ref('');
const noticeClass: Record<UserNotice['tone'], string> = { danger: 'text-ios-red', warning: 'text-amber-700', muted: 'text-ios-tertiary' };

// The user in the address is open. On a wide screen there is always one open:
// without an address it is the first of the list.
const route = useRoute(), router = useRouter();
const panel = ref<InstanceType<typeof UserPanel>>();
const wideScreen = window.matchMedia('(min-width: 1024px)');
const wide = ref(wideScreen.matches);
const firstId = ref('');
const openedId = computed(() => typeof route.query.user === 'string' ? route.query.user : '');
const shownId = computed(() => openedId.value || (wide.value ? firstId.value : ''));
function screenChanged() { wide.value = wideScreen.matches; }
function select(id: string) {
  if (id === openedId.value || (wide.value && id === shownId.value)) return;
  const target = { path: '/users', query: { user: id } };
  void (wide.value ? router.replace(target) : router.push(target));
}
function closePanel() {
  if (history.state?.back === '/users') router.back();
  else void router.replace('/users');
}
const mayLeave = () => panel.value?.canLeave() ?? true;
onBeforeRouteUpdate(mayLeave);
onBeforeRouteLeave(mayLeave);
function showUpdated(user: ProxyUser) {
  const index = users.value.findIndex(row => row.id === user.id);
  if (index >= 0) users.value[index] = user;
}
async function removed(id: string) {
  removePageItem(users, total, page, id, pageSize);
  firstId.value = users.value[0]?.id ?? '';
  await router.replace('/users');
  await load();
}

// 新增用户
const drawer = ref(false);
const saving = ref(false);
const expiresLocal = ref('');
const trafficGiB = ref(0);
const portalEnabled = ref(false), portalPassword = ref(''), portalPasswordConfirm = ref('');
function defaults(): UserInput {
  return {
    trafficResetCycle: 'none',
    trafficResetAnchor: '',
    username: '',
    displayName: '',
    status: 'active',
    expiresAt: '',
    trafficLimit: 0,
    deviceLimit: 0,
    nodeGroupIds: [],
    remark: ''
  };
}
const form = reactive<UserInput>(defaults());

// Admin Form & Actions State
const adminsVisible = ref(false);
const adminDrawer = ref(false);
const adminSaving = ref(false);
const resetAdminTarget = ref<AdminUser | null>(null);
const adminForm = reactive({ username: '', displayName: '', password: '' });
const adminConfirmVisible = ref(false);
const adminAction = ref('');
const adminTarget = ref<AdminUser | null>(null);

const adminConfirmationMessage = computed(() => {
  const map: Record<string, string> = {
    status: '切换启用状态',
    revoke: '撤销全部会话',
    delete: '删除管理员账号'
  };
  return `即将对管理员 ${adminTarget.value?.username || ''} 执行 ${map[adminAction.value] || '此操作'}。`;
});

function openCreateAdmin() {
  resetAdminTarget.value = null;
  Object.assign(adminForm, { username: '', displayName: '', password: '' });
  adminDrawer.value = true;
}

function openResetAdmin(admin: AdminUser) {
  resetAdminTarget.value = admin;
  adminForm.password = '';
  adminDrawer.value = true;
}

async function saveAdmin() {
  if (adminSaving.value) return;
  adminSaving.value = true;
  try {
    if (resetAdminTarget.value) {
      await request(`/admins/${resetAdminTarget.value.id}/password`, 'POST', { password: adminForm.password });
    } else {
      await request('/admins', 'POST', { ...adminForm, role: 'Viewer' });
    }
    adminDrawer.value = false;
    adminForm.password = '';
    showToast('管理员信息已保存');
    await load();
  } catch (e) {
    showToast((e as Error).message, 'error');
  } finally {
    adminSaving.value = false;
  }
}

function confirmAdminAction(admin: AdminUser, value: string) {
  adminTarget.value = admin;
  adminAction.value = value;
  adminConfirmVisible.value = true;
}

async function executeAdminAction() {
  const admin = adminTarget.value;
  if (!admin) return;
  try {
    if (adminAction.value === 'status') {
      await request(`/admins/${admin.id}`, 'PUT', {
        displayName: admin.displayName || '',
        status: admin.status === 'active' ? 'disabled' : 'active'
      });
    } else if (adminAction.value === 'revoke') {
      await request(`/admins/${admin.id}/revoke-sessions`, 'POST');
    } else {
      await request(`/admins/${admin.id}`, 'DELETE');
      admins.value = admins.value.filter(row => row.id !== admin.id);
    }
    showToast('操作完成');
    await load();
  } catch (e) {
    showToast((e as Error).message, 'error');
  }
}

let generation = 0;
const display = retainedQuery(() => { users.value = []; total.value = 0; }, {
  name: 'users', read: () => ({ rows: users.value, count: total.value, admins: admins.value }),
  show: saved => { users.value = saved.rows; total.value = saved.count; if (!admins.value.length) admins.value = saved.admins; }
});
let optionsGeneration = 0;
async function load(silent = false) {
  const current = ++generation;
  display.begin(page.value, keyword.value);
  const currentOptions = silent ? optionsGeneration : ++optionsGeneration;
  if (!silent) loading.value = true;
  if (!silent) { optionsLoading.value = true; adminError.value = ''; }
  const options = silent ? Promise.resolve() : request<Page<AdminUser>>('/admins?page=1&pageSize=50').then(adminResult => {
    if (currentOptions !== optionsGeneration) return;
    admins.value = adminResult.items;
  }).catch(e => {
    if (currentOptions === optionsGeneration) {
      if (invalidatesRead(e)) admins.value = [];
      adminError.value = `管理员读取失败：${(e as Error).message}`;
    }
  }).finally(() => { if (currentOptions === optionsGeneration) optionsLoading.value = false; });
  try {
    const result = await userAPI.list(page.value, keyword.value);
    if (current !== generation) return;
    display.ready = true; users.value = result.items;
    total.value = result.total;
    error.value = '';
  } catch (e) {
    if (current === generation) { display.reject(e); error.value = (e as Error).message; }
  } finally {
    if (current === generation) loading.value = false;
  }
  await options;
}

function search() {
  page.value = 1;
  void load();
}
let searchTimer: ReturnType<typeof setTimeout> | undefined, searched = '';
function searchNow() {
  clearTimeout(searchTimer);
  if (searched === keyword.value) return;
  searched = keyword.value;
  search();
}
watch(keyword, () => { clearTimeout(searchTimer); searchTimer = setTimeout(searchNow, 250); });
// The panel keeps the user it shows while the list is searched or turned over.
watch(users, rows => { if (!firstId.value) firstId.value = rows[0]?.id ?? ''; });

function changePage(value: number) {
  page.value = value;
  void load();
}

function openCreate() {
  portalEnabled.value = false; portalPassword.value = ''; portalPasswordConfirm.value = '';
  Object.assign(form, defaults());
  expiresLocal.value = '';
  trafficGiB.value = 0;
  drawer.value = true;
}

async function save() {
  if (saving.value) return;
  saving.value = true;
  try {
    const input = { ...form, expiresAt: utcInput(expiresLocal.value), trafficLimit: Math.round(trafficGiB.value * GiB) };
    if (portalEnabled.value) {
      const problem = portalPasswordError(portalPassword.value, portalPasswordConfirm.value);
      if (problem) { showToast(problem, 'error'); return; }
    }
    const result = await createUserWithPortalLogin(
      { create: () => userAPI.save(null, input), setLogin: (userId, password) => userAPI.setLogin(userId, true, password) },
      portalEnabled.value ? portalPassword.value : null
    );
    drawer.value = false;
    portalPassword.value = ''; portalPasswordConfirm.value = '';
    if (result.loginError) showToast(portalLoginFailureMessage(result.loginError), 'error');
    else showToast(result.loginSet ? '用户已创建，门户登录已开启' : '用户已创建');
    select(result.user.id);
    await load();
  } catch (e) {
    showToast((e as Error).message, 'error');
  } finally {
    saving.value = false;
  }
}

const refreshUsers = throttleTrailing(() => { if (!document.hidden && !loading.value) void load(true); }, 5000);
function visibilityChanged() { if (!document.hidden) refreshUsers(); }
onMounted(() => {
  void instantLoad(load);
  wideScreen.addEventListener('change', screenChanged);
  document.addEventListener('visibilitychange', visibilityChanged);
  window.addEventListener('proxy-system-alert', refreshUsers);
});

onUnmounted(() => {
  generation++; optionsGeneration++; clearTimeout(searchTimer); refreshUsers.cancel();
  wideScreen.removeEventListener('change', screenChanged);
  document.removeEventListener('visibilitychange', visibilityChanged); window.removeEventListener('proxy-system-alert', refreshUsers);
});
</script>
