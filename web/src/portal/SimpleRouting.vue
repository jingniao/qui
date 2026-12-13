<script setup lang="ts">
import { computed } from 'vue';
import type { RoutingCards } from './api';
const { data } = defineProps<{ data: RoutingCards }>();
const emit = defineEmits<{ edit:[id?:string]; warm:[]; subscribe:[id:string] }>();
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
    count:rules.filter(r=>r.type!=='MATCH').length,
    nodes:profile.endpoints?.length ? profile.endpoints.length+' 个节点' : '全部节点',
    exit:exit==='DIRECT'?'直连':exit==='REJECT'?'拦截':exit||'不可用'
  };
}));
</script>
<template>
  <section aria-label="个人订阅" class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
    <article v-for="{profile,count,nodes,exit} in cards" :class="{ 'defer-card': cards.length > 24 }" :key="profile.id" :aria-label="profile.name"
      class="panel-card min-w-0 p-5 flex flex-col gap-5">
      <header class="flex gap-3 items-center">
        <span class="rounded-xl bg-blue-50 p-2.5 text-ios-blue shrink-0" aria-hidden="true">
          <svg width="21" height="21" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M4 12h5c5 0 3-7 8-7h3m-3-3 3 3-3 3M9 12c5 0 3 7 8 7h3m-3-3 3 3-3 3"/>
          </svg>
        </span>
        <h2 class="font-semibold text-lg break-all leading-snug">{{profile.name}}</h2>
      </header>
      <dl class="text-sm space-y-2.5 mt-auto">
        <div class="flex justify-between items-center">
          <dt>{{nodes}}</dt><dd>{{count}} 条规则</dd>
        </div>
        <div class="flex items-center gap-4 justify-between">
          <dt class="text-ios-secondary shrink-0">默认出口</dt><dd class="truncate" :title="exit">{{exit}}</dd>
        </div>
      </dl>
      <footer class="grid grid-cols-2 gap-3 pt-4 border-t border-black/[.06]">
        <button class="ios-btn-secondary" :aria-label="'编辑 '+profile.name" @pointerenter="emit('warm')" @focus="emit('warm')" @click="emit('edit',profile.id)">编辑</button>
        <button class="ios-btn-primary" :aria-label="profile.name+' 订阅链接'" @click="emit('subscribe',profile.id)">订阅链接</button>
      </footer>
    </article>
    <button v-if="!cards.length" class="panel-card min-h-40 text-ios-blue font-semibold border-dashed" @pointerenter="emit('warm')" @focus="emit('warm')" @click="emit('edit')">＋ 新建订阅</button>
  </section>

</template>
