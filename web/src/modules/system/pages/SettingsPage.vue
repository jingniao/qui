<template>
  <div class="space-y-5">
    <PageHeader title="系统设置" parent="系统" />
    <!-- Two columns on wide screens; every card holds its place until all of them are read. -->
    <div class="grid grid-cols-1 items-start gap-x-5 gap-y-6 xl:grid-cols-2">
      <div class="space-y-6">
        <section>
          <h2 class="mb-2 px-1 text-base font-semibold leading-normal">平台</h2>
          <div class="panel-card overflow-hidden">
            <LoadingSkeleton v-if="!ready" :rows="2" row-class="h-[3.25rem]" class="px-6" />
            <BaseSettingsPanel v-show="ready" @settled="settled.add('base')" />
          </div>
        </section>
        <section v-if="isOwner">
          <h2 class="mb-2 px-1 text-base font-semibold leading-normal">通知</h2>
          <div class="panel-card overflow-hidden">
            <LoadingSkeleton v-if="!ready" :rows="2" row-class="h-[3.25rem]" class="px-6" />
            <NotificationSummaryPanel v-show="ready" @settled="settled.add('notifications')" />
          </div>
        </section>
        <section>
          <h2 class="mb-2 px-1 text-base font-semibold leading-normal">登录安全</h2>
          <div class="panel-card overflow-hidden">
            <LoadingSkeleton v-if="!ready" :rows="6" row-class="h-[3.25rem]" class="px-6" />
            <div v-show="ready" class="divide-y divide-black/[0.05]">
              <AdminEntryPanel v-if="isOwner" @settled="settled.add('adminEntry')" />
              <LoginSecurityPanel @settled="settled.add('security')" />
            </div>
          </div>
        </section>
      </div>
      <section>
        <h2 class="mb-2 px-1 text-base font-semibold leading-normal">系统信息</h2>
        <div class="panel-card overflow-hidden">
          <LoadingSkeleton v-if="!ready" :rows="10" row-class="h-[3.25rem]" class="px-6" />
          <div v-show="ready" class="divide-y divide-black/[0.05]">
            <!-- The panel updates itself from the web UI; only the Owner sees it. -->
            <PanelUpdatePanel v-if="isOwner" @settled="settled.add('panelUpdate')" />
            <SystemInfoPanel @settled="settled.add('info')" />
          </div>
        </div>
        <!-- CC BY 4.0 attribution for the offline IP-to-country table behind server flags. -->
        <p class="mt-3 px-1 text-xs leading-relaxed text-ios-secondary">
          服务器国旗按公网 IP 在面板本地识别，不向外部服务发送地址。IP Geolocation by
          <a href="https://db-ip.com" target="_blank" rel="noopener noreferrer" class="text-ios-blue hover:underline">DB-IP</a>（CC BY 4.0）。
        </p>
      </section>
    </div>
    <nav v-if="isOwner" aria-label="其他设置" class="panel-card flex flex-wrap items-center gap-x-6 gap-y-2 px-6 py-4 text-sm">
      <span class="text-ios-secondary">这些设置在各自的页面里</span>
      <router-link v-for="link in elsewhere" :key="link.to" :to="link.to" class="text-ios-blue hover:underline">{{ link.label }}<span class="text-ios-tertiary"> · {{ link.page }}</span></router-link>
    </nav>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive } from 'vue';
import { isOwner } from '../../../app/auth';
import PageHeader from '../../../components/PageHeader.vue';
import LoadingSkeleton from '../../../components/LoadingSkeleton.vue';
import AdminEntryPanel from '../components/AdminEntryPanel.vue';
import BaseSettingsPanel from '../components/BaseSettingsPanel.vue';
import LoginSecurityPanel from '../components/LoginSecurityPanel.vue';
import NotificationSummaryPanel from '../components/NotificationSummaryPanel.vue';
import PanelUpdatePanel from '../components/PanelUpdatePanel.vue';
import SystemInfoPanel from '../components/SystemInfoPanel.vue';

// The cards appear together once each has answered or failed.
const settled = reactive(new Set<string>());
const ready = computed(() => settled.size >= (isOwner.value ? 6 : 3));
// Settings that belong to one feature open on that feature's page.
const elsewhere = [
  { label: '服务器接入', page: '服务器', to: '/nodes?settings=1' },
  { label: '证书与预设', page: '节点', to: '/proxy/nodes?settings=1' },
  { label: '订阅', page: '分流', to: '/routing/client?settings=1' },
  { label: '访问记录', page: '审计', to: '/access?settings=1' },
  { label: '自动备份', page: '备份恢复', to: '/system/backups?settings=1' }
];
</script>
