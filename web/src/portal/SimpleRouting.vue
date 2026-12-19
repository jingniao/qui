<script setup lang="ts">
import { computed, ref } from 'vue';
import { formatTime } from '../app/time';
import SubscriptionLinkButton from './SubscriptionLinkButton.vue';
import ConfirmDialog from '../components/ConfirmDialog.vue';
import { showToast } from '../app/api';
import { removeProfile } from './personalEditor';
import type { RoutingCards } from './api';
const { data, advanced } = defineProps<{ data: RoutingCards; advanced: boolean }>();
const modes: Record<string, string> = { rule: '规则分流', global: '全局代理', direct: '全局直连' };
const emit = defineEmits<{ edit:[id:string]; copy:[id:string]; warm:[]; subscribe:[id:string] }>();
const pendingId = ref('');
const pending = computed(() => data.library.profiles.find(p => p.id === pendingId.value));
const deleting = ref(false);
async function confirmDelete() {
  const profile = pending.value;
  if (!profile || deleting.value) return;
  deleting.value = true;
  try {
    await removeProfile(data, profile.id);
    showToast('已删除订阅「' + profile.name + '」');
  } catch (error) {
    showToast((error as Error).message, 'error');
  } finally {
    deleting.value = false;
  }
}
const cards=computed(()=>data.library.profiles.map(profile=>{
  const rules=profile.template.rules.filter(r=>r.enabled);
  const match=rules.find(r=>r.type==='MATCH');
  const managed=profile.uiMetadata?.simpleGroups as Record<string,string> | undefined;
  const group=profile.template.groups.find(g=>g.name===match?.target);
  const target=group && match && managed?.[match.id]===group.name ? group.members[0] : match?.target;
  const fixed=profile.template.groups.find(g=>g.name===target && g.members.length===1)?.members[0] || target;
  const exit=fixed?.startsWith('@endpoint:') ? data.nodes.find(n=>n.id===fixed)?.name : target;
  return {
    profile,
    enabledCount: rules.length,
    count:rules.filter(r=>r.type!=='MATCH').length,
    nodes:profile.endpoints?.length ? profile.endpoints.length+' 个节点' : '全部节点',
    exit:exit==='DIRECT'?'直连':exit==='REJECT'?'拦截':exit||'不可用'
  };
}));
</script>
<template>
  <article v-for="{profile,count,enabledCount,nodes,exit} in cards" :class="{ 'defer-card': cards.length > 24 }" :key="profile.id" :aria-label="profile.name"
    class="panel-card min-w-0 p-5 flex flex-col gap-5">
    <header class="flex gap-3 items-center">
      <span class="rounded-xl bg-blue-50 p-2.5 text-ios-blue shrink-0" aria-hidden="true">
        <svg width="21" height="21" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
          <path d="M4 12h5c5 0 3-7 8-7h3m-3-3 3 3-3 3M9 12c5 0 3 7 8 7h3m-3-3 3 3-3 3"/>
        </svg>
      </span>
      <h2 class="font-semibold text-lg truncate flex-1" :title="profile.name">{{profile.name}}</h2>
      <button v-if="advanced" class="shrink-0 text-sm text-ios-blue" @click="emit('copy', profile.id)">复制配置</button>
    </header>
    <div v-if="advanced" class="space-y-2 mt-auto">
      <p v-if="profile.description" class="text-xs text-ios-secondary line-clamp-2">{{ profile.description }}</p>
      <dl class="grid grid-cols-3 gap-1 bg-black/[.025] rounded-xl px-2 py-3 text-center text-sm">
        <div><dt class="text-xs text-ios-secondary">运行模式</dt><dd class="font-semibold">{{ modes[profile.template.client.mode] || profile.template.client.mode }}</dd></div>
        <div><dt class="text-xs text-ios-secondary">代理组</dt><dd class="font-semibold">{{ profile.template.groups.length }} 个</dd></div>
        <div><dt class="text-xs text-ios-secondary">规则含兜底</dt><dd class="font-semibold">{{ enabledCount }} 条</dd></div>
      </dl>
      <div class="flex justify-between text-xs text-ios-secondary">
        <span>端口：{{ profile.template.client.mixedPort }}</span>
        <span>{{ profile.updatedAt ? formatTime(profile.updatedAt) : '已保存' }}</span>
      </div>
    </div>
    <dl v-else class="text-sm space-y-2.5 mt-auto">
      <div class="flex justify-between items-center">
        <dt>{{nodes}}</dt><dd>{{count}} 条规则</dd>
      </div>
      <div class="flex items-center gap-4 justify-between">
        <dt class="text-ios-secondary shrink-0">默认出口</dt><dd class="truncate" :title="exit">{{exit}}</dd>
      </div>
    </dl>
    <footer class="grid grid-cols-[2.5rem_auto_1fr] gap-2.5 pt-4 border-t border-black/[.06]">
      <button type="button" title="删除订阅" :aria-label="'删除订阅 ' + profile.name"
        class="grid place-items-center rounded-xl bg-black/[.035] text-ios-secondary transition-colors hover:bg-red-50 hover:text-ios-red focus-visible:bg-red-50 focus-visible:text-ios-red active:bg-red-100 disabled:opacity-50"
        :disabled="deleting" @click="pendingId = profile.id">
        <svg aria-hidden="true" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">
          <path d="M3 6h18M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2M5 6l1 13a2 2 0 0 0 2 2h8a2 2 0 0 0 2-2l1-13M10 10v7m4-7v7"/>
        </svg>
      </button>
      <button class="ios-btn-secondary" :aria-label="'编辑 '+profile.name" @pointerenter="emit('warm')" @focus="emit('warm')" @click="emit('edit',profile.id)">编辑</button>
      <SubscriptionLinkButton :name="profile.name" @click="emit('subscribe', profile.id)"/>
    </footer>
  </article>
  <ConfirmDialog :model-value="!!pending" title="删除订阅" confirm-text="确认删除" is-danger
    :message="'确定删除「' + (pending?.name || '') + '」吗？删除后无法恢复，使用此链接的设备将无法更新订阅。'"
    @update:model-value="pendingId = ''" @confirm="confirmDelete" />
</template>
