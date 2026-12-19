<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { formatGroupMembers, parseGroupMembers, type ClientPolicyConfig, type ClientRule, type ClientRuleType } from '../modules/routing/api';
import type { RoutingData, RoutingLibrary } from './api';

const props = defineProps<{
  data: RoutingData;
  activeNodes: RoutingData['nodes'];
  config: ClientPolicyConfig;
  personalSets: RoutingLibrary['sets'];
  initialMode?: string;
  simple: boolean;
  metadata: Record<string,unknown>;
  categories: Record<string,'service'|'region'|'other'>;
}>();
const name = defineModel<string>('name', { required: true });
const emit = defineEmits<{ mode: [string] }>();
const modes = [{id:'smart',title:'智能分流'},{id:'global',title:'全局代理'},{id:'custom',title:'自定义'}] as const;
type Mode = typeof modes[number]['id'];
const mode = ref<Mode>(modes.find(m=>m.id===props.initialMode)?.id || 'custom');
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
function uniqueGroup(base:string){
  let label=base;
  let suffix=2;
  while(props.config.proxyGroups.some(g=>g.name===label)) {
    const tail=' '+suffix++;
    label=Array.from(base).slice(0,64-tail.length).join('')+tail;
  }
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
// Only groups owned by this editor may be replaced or removed.
const managed = computed(() => (props.metadata.simpleGroups || {}) as Record<string,string>);
const purposeNames = computed(() => new Set(Object.values(managed.value)));
const groupByName = computed(() => new Map(props.config.proxyGroups.map(g => [g.name, g])));
function purposeName(r:ClientRule) {
  if (r.type==='MATCH') return mode.value==='global' ? '全部流量' : '其他流量';
  if (r.type!=='RULE-SET') return '';
  if (r.payload.startsWith('personal:')) return props.personalSets.find(s=>'personal:'+s.id===r.payload)?.name || '';
  return sets.value.find(s=>s.id===r.payload)?.name || '';
}
function purposeGroup(r:ClientRule) {
  if (managed.value[r.id]===r.target) return groupByName.value.get(r.target);
}
function releaseGroup(r:ClientRule) {
  const group=purposeGroup(r);
  if (!group) return;
  delete managed.value[r.id];
  if (props.config.rules.some(other=>other.id!==r.id && other.target===group.name) ||
      props.config.proxyGroups.some(other=>parseGroupMembers(other.proxies).includes(group.name))) return;
  props.config.proxyGroups=props.config.proxyGroups.filter(g=>g.name!==group.name);
  delete props.categories[group.name];
}
const privateSetID = 'service:service-private';
const domesticSetID = 'service:service-cn';
function assignPurpose(r:ClientRule, value:string) {
  if (value === 'DIRECT' && r.type === 'RULE-SET' && r.payload === privateSetID) {
    releaseGroup(r);
    r.target = 'DIRECT';
    return true;
  }
  const name=purposeName(r);
  if (!name) return false;
  const first=value==='@auto' ? autoGroup() : value;
  const members=first==='REJECT' ? ['REJECT','DIRECT'] :
    [...new Set([first,autoGroup(),'@all','DIRECT'])];
  let group=purposeGroup(r);
  if (!group) {
    const base=/^(DIRECT|REJECT|REJECT-DROP|PASS|COMPATIBLE|GLOBAL)$/i.test(name) ? name+' 分流' : name;
    const label=uniqueGroup(base);
    group={name:label,type:'select',proxies:'',emptyPolicy:'reject'};
    props.config.proxyGroups.push(group);
    props.categories[label]='service';
    props.metadata.simpleGroups={...managed.value,[r.id]:label};
    r.target=label;
  }
  group.proxies=formatGroupMembers(members);
  return true;
}
function changeSet(r:ClientRule, payload:string) {
  const selected=targetValue(r.target);
  releaseGroup(r);
  r.payload=payload;
  r.noResolve=false;
  changeTarget(r,selected);
}
function initGroups() {
  for (const r of displayRows.value) {
    if (!purposeGroup(r)) assignPurpose(r,targetValue(r.target));
  }
}
const targets=computed(()=>[
  {id:'@auto',name:'自动选择'},
  ...props.activeNodes,
  {id:'DIRECT',name:'直连'},{id:'REJECT',name:'拦截'},
  ...props.config.proxyGroups.filter(g=>!purposeNames.value.has(g.name) && (g.name!=='自动选择' || g.type!=='url-test')).map(g=>({id:g.name,name:g.name}))
]);
const targetIds = computed(() => new Set(targets.value.map(t => t.id)));
const groupTargets = computed(() => new Map(props.config.proxyGroups.map(group => {
  const target = group.name;
  if(group.type==='url-test' && group.name==='自动选择') return [target, '@auto'] as const;
  const members=parseGroupMembers(group.proxies);
  const single = group.type==='select' && members.length===1 && members[0].startsWith('@endpoint:');
  return [target, single ? members[0] : target] as const;
})));
function targetValue(target:string) {
  const group=groupByName.value.get(target);
  if (group && purposeNames.value.has(target) && group.type==='select') {
    const first=parseGroupMembers(group.proxies)[0];
    if (first) return groupTargets.value.get(first) ?? first;
  }
  return groupTargets.value.get(target) ?? target;
}
function changeTarget(r:ClientRule,value:string){
  if(assignPurpose(r,value)) return;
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
  const row=rule(type,payload,autoGroup());
  assignPurpose(row,row.target);
  order([row,...displayRows.value]);
}
const ruleList = ref<HTMLElement>();
const drag = ref<{ pointer: number; from: number; to: number }>();
function moveRule(from: number, to: number) {
  const rows = [...displayRows.value];
  if (from === to || !rows[to] || rows[to].type === 'MATCH' || rows[from].type === 'MATCH') return;
  const [row] = rows.splice(from, 1);
  rows.splice(to, 0, row);
  order(rows);
}
function startDrag(event: PointerEvent, index: number) {
  if (!event.isPrimary || event.button !== 0 || drag.value) return;
  (event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
  drag.value = { pointer: event.pointerId, from: index, to: index };
}
function trackDrag(event: PointerEvent) {
  const state = drag.value;
  if (!state || state.pointer !== event.pointerId || !ruleList.value) return;
  const rows = Array.from(ruleList.value.children);
  let to = 0;
  for (const [i, row] of rows.entries()) {
    if (displayRows.value[i].type === 'MATCH') break;
    if (i === state.from) continue;
    const rect = row.getBoundingClientRect();
    if (event.clientY < rect.top + rect.height / 2) break;
    to++;
  }
  state.to = to;
}
function finishDrag(event: PointerEvent) {
  const state = drag.value;
  if (!state || state.pointer !== event.pointerId) return;
  drag.value = undefined;
  moveRule(state.from, state.to);
}
function remove(id:string){
  const row=displayRows.value.find(r=>r.id===id);
  if(row) releaseGroup(row);
  order(displayRows.value.filter(r=>r.id!==id));
}
function templateRules(mode: Mode, target: string): ClientRule[] {
  const fallback = rule('MATCH', '', target);
  if (mode === 'global') return [fallback];

  const services = props.data.services;
  const localNetwork = services.some(s => s.id === privateSetID)
    ? rule('RULE-SET', privateSetID, 'DIRECT')
    : rule('GEOIP', 'LAN', 'DIRECT');
  // Match IP destinations without resolving every domain before the service rules.
  localNetwork.noResolve = true;
  const rows = [
    localNetwork,
    ...['localhost', 'local', 'lan', 'home.arpa'].map(domain => rule('DOMAIN-SUFFIX', domain, 'DIRECT')),
  ];
  if (mode === 'smart') {
    for (const [match, exit] of [[/广告拦截/, 'REJECT'], [/^AI\s*服务$|^OpenAI/i, target],
      [/^Google$/i, target], [/^Telegram$/i, target]] as const) {
      const item = services.find(s => match.test(s.name));
      if (item) rows.push(rule('RULE-SET', item.id, exit));
    }
  }
  const domestic = services.some(s => s.id === domesticSetID)
    ? rule('RULE-SET', domesticSetID, 'DIRECT')
    : rule('GEOIP', 'CN', 'DIRECT');
  return [...rows, domestic, fallback];
}
type ModeDraft = Pick<ClientPolicyConfig,'rules'|'proxyGroups'> & {
  clientMode: string;
  managed: Record<string,string>;
  categories: typeof props.categories;
};
const drafts=new Map<Mode,ModeDraft>();
function applyMode(next:Mode,initial=false){
  if(!initial && mode.value===next) return;
  if(!initial) {
    drafts.set(mode.value, {rules:props.config.rules,clientMode:props.config.settings.mode,
      proxyGroups:props.config.proxyGroups,managed:{...managed.value},categories:{...props.categories}});
  }
  const previous=drafts.get(next);
  mode.value=next;
  props.config.settings.mode=previous?.clientMode || 'rule';
  if(previous) {
    props.config.rules=previous.rules;
    props.config.proxyGroups=previous.proxyGroups;
    props.metadata.simpleGroups=previous.managed;
    for(const name of Object.keys(props.categories)) delete props.categories[name];
    Object.assign(props.categories,previous.categories);
  } else {
    const keep = props.config.proxyGroups.filter(g=>!purposeNames.value.has(g.name) ||
      props.config.proxyGroups.some(other=>!purposeNames.value.has(other.name) && parseGroupMembers(other.proxies).includes(g.name)));
    props.config.proxyGroups=JSON.parse(JSON.stringify(keep));
    props.metadata.simpleGroups={};
    order(templateRules(next, autoGroup()));
    initGroups();
  }
  emit('mode',next);
}
onMounted(()=>{
  if (props.simple && props.metadata.simpleMode && !props.metadata.simpleGroups) initGroups();
});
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
        <section class="space-y-3">
          <div class="flex flex-wrap justify-between items-center gap-2">
            <h3>{{mode==='global'?'代理出口':'分流规则'}}</h3>
            <div v-if="mode!=='global'" class="flex gap-3 text-ios-blue font-medium">
              <button :disabled="!availableSet" @click="add('RULE-SET')">＋ 规则集</button>
              <button @click="add('DOMAIN-SUFFIX')">＋ 自定义规则</button>
            </div>
          </div>
          <div ref="ruleList" class="divide-y">
            <div v-for="(r,i) in displayRows" :key="r.id" :class="{'opacity-60': !r.enabled, 'fallback': r.type==='MATCH',
              'dragging': drag?.from===i, 'drop-before': drag?.to===i && i<drag.from,
              'drop-after': drag?.to===i && i>drag.from}" class="rule" role="group" :aria-label="r.type==='MATCH'?'默认出口':'规则 '+(i+1)">
              <button v-if="r.type!=='MATCH'" type="button" class="grip"
                :aria-label="'拖动规则 '+(i+1)+' 排序'" aria-keyshortcuts="ArrowUp ArrowDown"
                :disabled="displayRows.length<3"
                @pointerdown="startDrag($event,i)" @pointermove="trackDrag" @pointerup="finishDrag"
                @lostpointercapture="drag=undefined" @pointercancel="drag=undefined"
                @keydown.up.prevent="moveRule(i,i-1)" @keydown.down.prevent="moveRule(i,i+1)">
                <svg width="16" height="20" viewBox="0 0 16 20" fill="currentColor" aria-hidden="true">
                  <g v-for="y in [4,10,16]" :key="y"><circle cx="5" :cy="y" r="1.6"/><circle cx="11" :cy="y" r="1.6"/></g>
                </svg>
              </button>
              <strong v-if="r.type==='MATCH'" class="text-sm">{{mode==='global'?'全部流量':'其他流量'}}</strong>
              <select v-else-if="r.type==='RULE-SET'" :value="r.payload" @change="changeSet(r,($event.target as HTMLSelectElement).value)" aria-label="网站或规则集">
                <option v-if="!setIds.has(r.payload)" :value="r.payload">已失效，请更换</option>
                <option v-for="s in sets" :key="s.id" :value="s.id">{{s.name}}</option>
              </select>
              <div v-else class="grid gap-1 min-w-0">
                <select v-model="r.type" @change="r.noResolve=false" aria-label="匹配方式"><option v-for="[v,label] in manualTypes" :key="v" :value="v">{{label}}</option></select>
                <input v-model.trim="r.payload" class="form-input-base" aria-label="匹配内容" :placeholder="r.type==='GEOIP'?'CN':r.type==='IP-CIDR'?'192.168.0.0/16':r.type==='IP-CIDR6'?'2001:db8::/32':'example.com'"/>
              </div>
              <select :value="targetValue(r.target)" @change="changeTarget(r,($event.target as HTMLSelectElement).value)" aria-label="默认出口">
                <option v-if="!targetIds.has(targetValue(r.target))" :value="targetValue(r.target)" disabled>请重新选择</option>
                <option v-for="t in targets" :key="t.id" :value="t.id">{{t.name}}</option>
              </select>
              <div v-if="r.type!=='MATCH'" class="flex items-center justify-end gap-1">
                <button v-if="!r.enabled" @click="r.enabled=true" class="text-xs text-ios-blue shrink-0">启用</button>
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
.option[aria-pressed=true]{background:#eef6ff;border-color:#89bdff;color:#065ebc;font-weight:600}
.rule{display:grid;grid-template-columns:30px minmax(0,1fr) minmax(0,1fr) auto;gap:10px;align-items:center;padding:9px 6px}
.fallback{background:#f8fafc}
.fallback strong{grid-column:span 2}
.fallback::after{content:"";width:30px}
.grip{display:grid;place-items:center;height:38px;color:#8290a6;cursor:grab;touch-action:none;user-select:none;border-radius:7px}
.grip:disabled{cursor:default}
.grip:enabled:hover,.grip:focus-visible,.dragging .grip{background:#e8f1ff;color:#2563eb}
.dragging{background:#f1f6ff}
.dragging .grip{cursor:grabbing}
.drop-before{box-shadow:inset 0 2px #3478f6}
.drop-after{box-shadow:inset 0 -2px #3478f6}
select{padding:8px;width:100%}
.icon{color:#526179;font-size:18px;width:30px;height:34px}
button:disabled{opacity:.35}
@media(max-width:550px){.rule{gap:5px;padding:8px 0;grid-template-columns:26px minmax(0,1fr) minmax(0,1fr) auto}select{font-size:13px;padding:8px 2px}.option{padding:9px 5px}}
</style>
