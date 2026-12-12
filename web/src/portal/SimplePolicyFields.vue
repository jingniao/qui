<script setup lang="ts">
import { computed, ref } from 'vue';
import { formatGroupMembers, parseGroupMembers, type ClientPolicyConfig, type ClientRule, type ClientRuleType } from '../modules/routing/api';
import type { RoutingData, RoutingLibrary } from './api';

const props = defineProps<{
  data: RoutingData;
  config: ClientPolicyConfig;
  personalSets: RoutingLibrary['sets'];
  initialMode?: string;
}>();
const name = defineModel<string>('name', { required: true });
const all = defineModel<boolean>('all', { required: true });
const selected = defineModel<string[]>('selected', { required: true });
const emit = defineEmits<{ mode: [string] }>();
const modes = [{id:'smart',title:'智能分流'},{id:'global',title:'全局代理'},{id:'custom',title:'自定义'}] as const;
type Mode = typeof modes[number]['id'];
const mode = ref<Mode>(modes.find(m=>m.id===props.initialMode)?.id || 'custom');
const query = ref('');
const selectedIds = computed(() => new Set(selected.value));
const activeNodes = computed(() => all.value ? props.data.nodes : props.data.nodes.filter(n => selectedIds.value.has(n.id)));
const filtered = computed(() => {
  const key = query.value.trim().toLowerCase();
  return key ? props.data.nodes.filter(n => n.name.toLowerCase().includes(key)) : props.data.nodes;
});
const sets = computed(()=>[
  ...props.personalSets.map(s=>({id:'personal:'+s.id,name:s.name+' · 个人'})),
  ...props.data.services,
  ...props.config.extra.providers.map(p=>({id:p.name,name:p.name}))
]);
const manualTypes = [['DOMAIN-SUFFIX','域名及子域名'],['DOMAIN','完整域名'],['DOMAIN-KEYWORD','域名关键词'],['IP-CIDR','IPv4 网段'],['IP-CIDR6','IPv6 网段'],['GEOIP','国家代码'],['GEOSITE','GEOSITE'],['DST-PORT','目标端口']];
const displayRows = computed(()=>[...props.config.rules].sort((a,b)=>a.priority-b.priority));
const setIds = computed(() => new Set(sets.value.map(s => s.id)));
const availableSet = computed(() => {
  const used = new Set(props.config.rules.map(r => r.payload));
  return sets.value.find(s => !used.has(s.id));
});
function toggle(key:string){
  const next=new Set(activeNodes.value.map(n=>n.id));
  if(next.has(key)) next.delete(key); else next.add(key);
  all.value=false;
  selected.value=[...next];
}
function toggleAll(){
  all.value=!all.value;
  selected.value=[];
}
function uniqueGroup(base:string){
  let label=base;
  let suffix=2;
  while(props.config.proxyGroups.some(g=>g.name===label)) label=base+' '+suffix++;
  return label;
}
function autoGroup(){
  const groups=props.config.proxyGroups;
  const group=groups.find(g=>g.type==='url-test' && g.proxies==='@all' &&
    !g.includeKeywords?.length && !g.excludeKeywords?.length && !g.excludeEndpoints?.length);
  if(group) return group.name;
  const label=uniqueGroup('自动选择');
  groups.push({name:label,type:'url-test',proxies:'@all',interval:300,url:'https://www.gstatic.com/generate_204',emptyPolicy:'reject'});
  return label;
}
const targets=computed(()=>[
  {id:'@auto',name:'自动选择'},
  ...activeNodes.value,
  {id:'DIRECT',name:'直连'},{id:'REJECT',name:'拦截'},
  ...props.config.proxyGroups.filter(g=>g.name!=='自动选择' || g.type!=='url-test').map(g=>({id:g.name,name:g.name}))
]);
const targetIds = computed(() => new Set(targets.value.map(t => t.id)));
const groupTargets = computed(() => new Map(props.config.proxyGroups.map(group => {
  const target = group.name;
  if(group.type==='url-test' && group.name==='自动选择') return [target, '@auto'] as const;
  const members=parseGroupMembers(group.proxies);
  const single = group.type==='select' && members.length===1 && members[0].startsWith('@endpoint:');
  return [target, single ? members[0] : target] as const;
})));
function targetValue(target:string) { return groupTargets.value.get(target) ?? target; }
function changeTarget(r:ClientRule,value:string){
  if(value==='@auto'){r.target=autoGroup(); return}
  if(!value.startsWith('@endpoint:')){r.target=value;return}
  const groups=props.config.proxyGroups;
  const existing=groups.find(g=>g.type==='select' && g.proxies===formatGroupMembers([value]) &&
    !g.includeKeywords?.length && !g.excludeKeywords?.length && !g.excludeEndpoints?.length);
  if(existing){r.target=existing.name;return}
  const label=uniqueGroup('指定节点');
  groups.push({name:label,type:'select',proxies:formatGroupMembers([value]),emptyPolicy:'reject'});
  r.target=label;
}
function rule(type:ClientRuleType,payload:string,target:string):ClientRule {
  const id=Array.from(crypto.getRandomValues(new Uint8Array(16)),n=>n.toString(16).padStart(2,'0')).join('');
  return {id,type,payload,target,priority:1,enabled:true,noResolve:false,description:''};
}
function order(rows:ClientRule[]){
  rows.forEach((r,i)=>r.priority=i+1);
  props.config.rules=rows;
}
function add(type:ClientRuleType){
  const payload=type==='RULE-SET'?availableSet.value?.id:'';
  if(payload===undefined) return;
  order([rule(type,payload,autoGroup()),...displayRows.value]);
}
function moveUp(i:number){
  const rows=[...displayRows.value];
  const [row]=rows.splice(i,1);
  rows.splice(i-1,0,row);
  order(rows);
}
function remove(id:string){
  order(displayRows.value.filter(r=>r.id!==id));
}
function smart(target:string){
  const list:ClientRule[]=[];
  for(const [match,exit] of [[/广告拦截/,'REJECT'],[/^AI\s*服务$|^OpenAI/i,target],[/^Google$/i,target],[/^Telegram$/i,target],[/^国内$/,'DIRECT']] as const){
    const item=props.data.services.find(s=>match.test(s.name));
    if(item)list.push(rule('RULE-SET',item.id,exit));
  }
  if(!props.data.services.some(s=>s.name==='国内'))list.push(rule('GEOIP','CN','DIRECT'));
  return list;
}
const drafts=new Map<Mode,{rules:ClientRule[],clientMode:string}>();
function applyMode(next:Mode,initial=false){
  if(!initial && mode.value===next) return;
  if(!initial)drafts.set(mode.value,{rules:props.config.rules,clientMode:props.config.settings.mode});
  const previous=drafts.get(next);
  mode.value=next;
  props.config.settings.mode=previous?.clientMode || 'rule';
  if(previous)props.config.rules=previous.rules;
  else {
    const target=autoGroup();
    order([...(next==='smart'?smart(target):[]),rule('MATCH','',target)]);
  }
  emit('mode',next);
}
defineExpose({start:()=>applyMode('smart',true)});
</script>
<template>
      <div class="content space-y-5 text-sm">
        <input class="form-input-base" v-model="name" maxlength="64" placeholder="订阅名称" aria-label="订阅名称"/>
        <div class="grid grid-cols-3 gap-2" role="group" aria-label="分流模板">
          <button v-for="m in modes" :key="m.id" class="option" :aria-pressed="mode===m.id" @click="applyMode(m.id)">{{m.title}}</button>
        </div>
        <label v-if="config.settings.mode!=='rule'" class="flex gap-2 items-center">运行模式
          <select v-model="config.settings.mode"><option value="rule">按规则</option><option value="global">全局代理</option><option value="direct">全部直连</option></select>
        </label>
        <section class="space-y-2">
          <div class="flex justify-between items-center gap-3">
            <h3>节点</h3>
            <label class="flex items-center gap-2"><input type="checkbox" :checked="all" @change="toggleAll"/>全部节点</label>
          </div>
          <input v-if="data.nodes.length>6" class="form-input-base" v-model="query" type="search" placeholder="搜索节点" aria-label="搜索节点"/>
          <div class="grid grid-cols-2 sm:grid-cols-3 gap-2 max-h-40 overflow-auto">
            <label v-for="n in filtered" :key="n.id" class="option flex gap-2 items-center cursor-pointer">
              <input type="checkbox" :checked="all || selectedIds.has(n.id)" @change="toggle(n.id)"/>
              <span class="truncate" :title="n.name">{{n.name}}</span>
            </label>
            <p v-if="!filtered.length">暂无匹配节点</p>
          </div>
        </section>
        <section class="space-y-3">
          <div class="flex flex-wrap justify-between items-center gap-2">
            <h3>{{mode==='global'?'代理出口':'分流规则'}}</h3>
            <div v-if="mode!=='global'" class="flex gap-3 text-ios-blue font-medium">
              <button :disabled="!availableSet" @click="add('RULE-SET')">＋ 规则集</button>
              <button @click="add('DOMAIN-SUFFIX')">＋ 自定义规则</button>
            </div>
          </div>
          <div class="divide-y">
            <div v-for="(r,i) in displayRows" :key="r.id" :class="{'opacity-60': !r.enabled, 'bg-slate-50': r.type==='MATCH'}" class="rule" role="group" :aria-label="r.type==='MATCH'?'默认出口':'规则 '+(i+1)">
              <strong v-if="r.type==='MATCH'" class="text-sm">{{mode==='global'?'全部流量':'其他流量'}}</strong>
              <select v-else-if="r.type==='RULE-SET'" v-model="r.payload" @change="r.noResolve=false" aria-label="网站或规则集">
                <option v-if="!setIds.has(r.payload)" :value="r.payload">已失效，请更换</option>
                <option v-for="s in sets" :key="s.id" :value="s.id">{{s.name}}</option>
              </select>
              <div v-else class="grid gap-1 min-w-0">
                <select v-model="r.type" @change="r.noResolve=false" aria-label="匹配方式"><option v-for="[v,label] in manualTypes" :key="v" :value="v">{{label}}</option></select>
                <input v-model.trim="r.payload" class="form-input-base" aria-label="匹配内容" :placeholder="r.type==='GEOIP'?'CN':r.type==='IP-CIDR'?'192.168.0.0/16':r.type==='IP-CIDR6'?'2001:db8::/32':'example.com'"/>
              </div>
              <select :value="targetValue(r.target)" @change="changeTarget(r,($event.target as HTMLSelectElement).value)" aria-label="使用节点">
                <option v-if="!targetIds.has(targetValue(r.target))" :value="r.target" disabled>请重新选择</option>
                <option v-for="t in targets" :key="t.id" :value="t.id">{{t.name}}</option>
              </select>
              <div v-if="r.type!=='MATCH'" class="flex items-center justify-end gap-1">
                <button v-if="!r.enabled" @click="r.enabled=true" class="text-xs text-ios-blue shrink-0">启用</button>
                <button class="icon" :disabled="!i" aria-label="上移"  @click="moveUp(i)">↑</button>
                <button class="icon hover:text-red-600"  aria-label="移除" @click="remove(r.id)">×</button>
              </div>
            </div>
          </div>
        </section>
      </div>
</template>
<style scoped>
h3{font-size:15px;font-weight:600}
.option,select{border:1px solid #dce1e8;border-radius:10px;background:white;min-width:0;padding:10px}
.option[aria-pressed=true],.option:has(input:checked){background:#eef6ff;border-color:#89bdff;color:#065ebc}
.option[aria-pressed=true]{font-weight:600}
.rule{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr) minmax(60px,auto);gap:10px;align-items:center;padding:9px 6px}
select{padding:8px;width:100%}
.icon{color:#526179;font-size:18px;width:30px;height:34px}
button:disabled{opacity:.35}
input[type=checkbox]{accent-color:#087cf0;width:16px;height:16px;flex-shrink:0}
@media(max-width:550px){.rule{gap:5px;padding:8px 0;grid-template-columns:minmax(0,1fr) minmax(0,1fr) auto}select{font-size:13px;padding:8px 2px}.option{padding:9px 5px}}
</style>
