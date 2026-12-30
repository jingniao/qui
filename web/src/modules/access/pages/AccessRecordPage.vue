<template>
  <div class="space-y-6">
    <PageHeader title="访问记录" description="仅保存域名级元数据，不记录正文、完整 URL 或凭据。"><template #lead><div class="ios-segmented-container inline-flex"><button v-for="tab in tabs" :key="tab.key" @click="switchTab(tab.key)" :class="['ios-segmented-item',activeTab===tab.key?'active':'']">{{ tab.label }}</button></div></template><template #actions><PageSettings v-if="isOwner" title="访问记录设置" :panels="settingsPanels" /><button @click="load" class="ios-btn-secondary">刷新</button></template></PageHeader>
    <form @submit.prevent="search" class="panel-card p-5 grid sm:grid-cols-2 lg:grid-cols-3 gap-4 text-sm">
      <label class="block text-xs font-medium text-ios-secondary">域名<input v-model="filters.domain" placeholder="example.com，不包含 URL" class="form-input-base mt-1.5" /></label>
      <label class="block text-xs font-medium text-ios-secondary">用户<select v-model="filters.userId" class="form-input-base mt-1.5"><option value="">全部用户</option><option v-for="user in users" :key="user.id" :value="user.id">{{ user.username }}</option></select></label>
      <label class="block text-xs font-medium text-ios-secondary">入口节点<select v-model="filters.nodeId" class="form-input-base mt-1.5"><option value="">全部节点</option><option v-for="node in nodes" :key="node.id" :value="node.id">{{ node.name }}</option></select></label>
      <label class="block text-xs font-medium text-ios-secondary">开始时间（{{ authState.timezone }}）<input v-model="fromLocal" type="datetime-local" class="form-input-base mt-1.5" /></label>
      <label class="block text-xs font-medium text-ios-secondary">结束时间（{{ authState.timezone }}）<input v-model="toLocal" type="datetime-local" class="form-input-base mt-1.5" /></label>
      <div class="flex items-end"><button :disabled="loading" class="ios-btn-primary disabled:opacity-40">查询</button></div>
    </form>
    <div v-if="summary" class="grid sm:grid-cols-4 gap-4">
      <div class="panel-card p-4"><p class="text-xs font-medium text-ios-tertiary">所选时间连接数</p><p class="font-bold text-2xl mt-1 text-ios-label font-mono tabular-nums">{{ summary.connections }}</p></div>
      <div class="panel-card p-4"><p class="text-xs font-medium text-ios-tertiary">阻断次数</p><p class="font-bold text-2xl mt-1 text-ios-label font-mono tabular-nums">{{ summary.blocked }}</p></div>
      <div class="panel-card p-4"><p class="text-xs font-medium text-ios-tertiary">已测量上传</p><div class="mt-1"><TrafficValue :bytes="summary.uploadBytes" class="text-xl font-bold" /></div><p v-if="summary.unknownTrafficConnections" class="text-xs text-amber-600 font-medium mt-1">含 {{ summary.unknownTrafficConnections }} 个流量未知连接</p></div>
      <div class="panel-card p-4"><p class="text-xs font-medium text-ios-tertiary">已测量下载</p><div class="mt-1"><TrafficValue :bytes="summary.downloadBytes" class="text-xl font-bold" /></div></div>
    </div>
    <div v-if="accountSummary" class="panel-card p-5 text-sm">
      <h2 class="text-ios-label mb-2 text-base font-semibold leading-normal">{{ accountSummaryUserId ? '已采样账户流量' : '节点核心流量（含端口转发）' }}</h2>
      <p v-if="accountSummary.observations" class="text-sm font-medium"><TrafficValue :bytes="accountSummary.uploadBytes" /> 上传 / <TrafficValue :bytes="accountSummary.downloadBytes" /> 下载</p>
      <p v-else class="text-ios-tertiary text-sm">{{ accountSummaryUserId ? '尚无账户计数样本' : '尚无核心计数样本' }}</p>
      <p v-if="accountSummaryUserId" class="text-xs text-ios-tertiary leading-relaxed mt-2">上传/下载来自入口核心的账户累计计数差额；Xray WireGuard 使用设备专属路由标签，其他已认证账户使用用户计数。按凭据归属用户，内部中转不重复计入。此处只沿用时间、用户和入口节点筛选，与域名及放行/阻断筛选独立；字节无法分配到域名，不代表完整节点网卡流量，尚未采样部分保持未知。</p>
      <p v-else class="text-xs text-ios-tertiary leading-relaxed mt-2">上传和下载来自所选时间与节点范围内已采样的核心总计，包含端口转发流量。</p>
    </div><ErrorState v-if="error" :message="error" @retry="load" /><div v-if="loading && !display.ready" class="space-y-6"><LoadingSkeleton variant="cards" :rows="4" grid-class="sm:grid-cols-4 !gap-4" card-class="h-[86px]" /><LoadingSkeleton variant="table" :rows="8" :columns="activeTab === 'stats' ? 5 : 8" /></div><EmptyState v-else-if="display.ready && !total" title="没有匹配的访问记录" description="请检查时间、节点和用户筛选；尚未上报的数据不会显示。" />
    <DataTable v-else-if="display.ready && activeTab !== 'stats'" min-width="min-w-[1250px]"><template #header><th>时间 / 版本</th><th>用户</th><th>入口 / 协议</th><th>域名或目标 IP</th><th>结果 / 规则</th><th>配置出口</th><th>连接数</th><th>流量</th></template><template #body><tr v-for="record in records" :key="record.id" class="row-link" tabindex="0" @click="selected = record; drawer = true" @keydown.enter="selected = record; drawer = true">
      <td class="p-4 text-xs font-mono tabular-nums">{{ formatTime(record.bucket) }}<p class="text-ios-tertiary mt-0.5">#{{ record.revision }}</p></td><td class="text-xs">{{ userName(record.user_id) }}</td><td class="text-xs">{{ nodeName(record.node_id) }}<p class="text-ios-tertiary mt-0.5"><ProtocolBadge :protocol="record.inbound_protocol" compact /> · {{ record.network }}</p></td>
      <td class="font-mono text-xs max-w-56 break-all">{{ record.domain || record.target_ip }}<p class="text-ios-tertiary mt-0.5">:{{ record.target_port }}</p></td><td class="text-xs"><StatusBadge :status="record.allowed ? 'active' : 'error'" :label="record.allowed ? '放行' : '已阻断'" /><p class="text-ios-secondary mt-0.5">{{ actionNames[record.action] }} · {{ ruleName(record.rule_id) }}</p></td>
      <td class="text-xs"><ProtocolBadge v-if="record.outbound_protocol" :protocol="record.outbound_protocol" compact /><span v-else>未知</span><p class="text-ios-tertiary mt-0.5">{{ exitLabel(record) }}</p></td><td class="text-xs font-mono tabular-nums">{{ record.connections }}</td><td class="text-xs"><template v-if="record.upload_bytes !== null && record.download_bytes !== null"><TrafficValue :bytes="record.upload_bytes" /> / <TrafficValue :bytes="record.download_bytes" /></template><span v-else class="text-ios-tertiary">—</span></td>
    </tr></template><template #footer><Pagination :total="total" :current-page="page" :page-size="20" @update:page="changePage" /></template></DataTable>
    <DataTable v-else-if="display.ready"><template #header><th>域名或 IP</th><th>连接数</th><th>阻断次数</th><th>已测量流量</th><th>测量状态</th></template><template #body><tr v-for="domain in domains" :key="domain.domain+'|'+domain.targetIp"><td class="p-4 font-mono text-sm">{{ domain.domain || domain.targetIp }}</td><td class="text-xs font-mono tabular-nums">{{ domain.connections }}</td><td class="text-xs font-mono tabular-nums">{{ domain.blocked }}</td><td><template v-if="domain.uploadBytes !== null && domain.downloadBytes !== null"><TrafficValue :bytes="domain.uploadBytes" /> / <TrafficValue :bytes="domain.downloadBytes" /></template><span v-else class="text-ios-tertiary">—</span></td><td class="text-xs text-ios-secondary">{{ domain.unknownTrafficConnections ? domain.unknownTrafficConnections + ' 个连接流量未知' : '上报记录包含流量测量' }}</td></tr></template><template #footer><Pagination :total="total" :current-page="page" :page-size="20" @update:page="changePage" /></template></DataTable>
    <FormDrawer v-model="drawer" title="访问记录详情" :show-footer="false"><dl v-if="selected" class="grid grid-cols-2 gap-4 text-sm"><dt class="text-xs font-medium text-ios-tertiary">分钟时间桶</dt><dd class="text-xs font-mono tabular-nums">{{ formatTime(selected.bucket) }}</dd><dt class="text-xs font-medium text-ios-tertiary">用户</dt><dd>{{ userName(selected.user_id) }}</dd><dt class="text-xs font-medium text-ios-tertiary">入口节点</dt><dd>{{ nodeName(selected.node_id) }}</dd><dt class="text-xs font-medium text-ios-tertiary">入站协议</dt><dd><ProtocolBadge :protocol="selected.inbound_protocol" compact /></dd><dt class="text-xs font-medium text-ios-tertiary">域名</dt><dd class="break-all font-mono text-xs">{{ selected.domain || '未知，使用目标 IP' }}</dd><dt class="text-xs font-medium text-ios-tertiary">目标地址</dt><dd class="break-all font-mono text-xs">{{ selected.target_ip || '未上报 IP' }} :{{ selected.target_port }}</dd><dt class="text-xs font-medium text-ios-tertiary">动作</dt><dd>{{ actionNames[selected.action] }}</dd><dt class="text-xs font-medium text-ios-tertiary">规则</dt><dd>{{ ruleName(selected.rule_id) }}</dd><dt class="text-xs font-medium text-ios-tertiary">代理链</dt><dd>{{ chainName(selected.chain_id) }}</dd><dt class="text-xs font-medium text-ios-tertiary">配置出口</dt><dd>{{ outboundName(selected.outbound_id) }}<span v-if="selected.outbound_protocol"> · <ProtocolBadge :protocol="selected.outbound_protocol" compact /></span></dd><dt class="text-xs font-medium text-ios-tertiary">配置出口说明</dt><dd class="text-xs text-ios-secondary">{{ exitLabel(selected) }}；{{ exitSource(selected) }}</dd><dt class="text-xs font-medium text-ios-tertiary">连接数</dt><dd class="text-xs font-mono tabular-nums">{{ selected.connections }}</dd><dt class="text-xs font-medium text-ios-tertiary">上传 / 下载</dt><dd><template v-if="selected.upload_bytes !== null && selected.download_bytes !== null"><TrafficValue :bytes="selected.upload_bytes" /> / <TrafficValue :bytes="selected.download_bytes" /></template><span v-else class="text-ios-tertiary">—</span></dd></dl></FormDrawer>
  </div>
</template>
<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { readTogether } from '../../../app/readTogether';
import { retainedQuery } from '../../../app/retainedQuery';
import ProtocolBadge from '../../../components/ProtocolBadge.vue';
import { showToast } from '../../../app/api';
import { pageMemory } from '../../../app/pageMemory'; import { ref, reactive, onMounted, watch } from 'vue'; import { useRoute } from 'vue-router'; import { accessAPI, type AccessRecord, type DomainRecord, type TrafficSummary, type AccessFilter, type AccountSummary } from '../api'; import { request, type Page } from '../../../app/apiClient'; import { authState, formatTime, isOwner } from '../../../app/auth'; import { utcInput, localInput } from '../../../app/time'; import { userAPI, type UserChoice } from '../../users/api'; import { type NodeView } from '../../nodes/api'; import { proxyAPI, choices, type ProxyChain, type Outbound } from '../../proxy/api'; import { policyAPI, type PolicyRecord } from '../../routing/api'; import PageHeader from '../../../components/PageHeader.vue'; import PageSettings from '../../../components/PageSettings.vue'; import RetentionPolicyPanel from '../../system/components/RetentionPolicyPanel.vue'; import RetentionJobPanel from '../../system/components/RetentionJobPanel.vue'; import StorageObservationPanel from '../../system/components/StorageObservationPanel.vue'; import DataTable from '../../../components/DataTable.vue'; import Pagination from '../../../components/Pagination.vue'; import StatusBadge from '../../../components/StatusBadge.vue'; import TrafficValue from '../../../components/TrafficValue.vue'; import FormDrawer from '../../../components/FormDrawer.vue'; import ErrorState from '../../../components/ErrorState.vue'; import LoadingSkeleton from '../../../components/LoadingSkeleton.vue'; import EmptyState from '../../../components/EmptyState.vue';

const settingsPanels = [RetentionPolicyPanel, RetentionJobPanel, StorageObservationPanel];
const accountSummary=ref<AccountSummary|null>(null); const route=useRoute(); const tabs=[{key:'all',label:'全部访问'},{key:'blocked',label:'已阻断'},{key:'stats',label:'域名统计'}]; const activeTab=ref(typeof route.query.tab==='string'&&tabs.some(tab=>tab.key===route.query.tab)?route.query.tab:'all');
const records=ref<AccessRecord[]>([]); const domains=ref<DomainRecord[]>([]); const users=ref<UserChoice[]>([]); const nodes=ref<NodeView[]>([]); const rules=ref<PolicyRecord[]>([]); const chains=ref<ProxyChain[]>([]); const outbounds=ref<Outbound[]>([]); const summary=ref<TrafficSummary|null>(null); const filters=reactive({domain:'',userId:'',nodeId:''}); const fromLocal=ref(''); const toLocal=ref(''); const page=ref(1); const total=ref(0); const loading=ref(false); const error=ref(''); const drawer=ref(false); const selected=ref<AccessRecord|null>(null); const actionNames:Record<string,string>={Direct:'直连',Proxy:'代理',Block:'阻断'};
function nodeName(id?:string){return id?nodes.value.find(item=>item.id===id)?.name||id:'未知';} function userName(id?:string){return id?users.value.find(item=>item.id===id)?.username||id:'身份未知';} function ruleName(id?:string){return id?rules.value.find(item=>item.id===id)?.name||id:'未报告规则';} function chainName(id?:string){return id?chains.value.find(item=>item.id===id)?.name||id:'无代理链或未报告';} function outboundName(id?:string){return id?outbounds.value.find(item=>item.id===id)?.name||id:'未报告';}
function localDirectExit(record:AccessRecord){return record.allowed && record.action==='Direct' && record.outbound_protocol==='direct' && record.egress_known && record.final_egress_node_id===record.node_id && !record.chain_id;}
function exitLabel(record:AccessRecord){if(localDirectExit(record))return '本节点直连出网';if(record.action==='Block')return '阻断';if(record.outbound_protocol==='blackhole')return '黑洞丢弃';return '配置出口';}
function exitSource(record:AccessRecord){if(localDirectExit(record))return '经本节点确认直接访问公网';return '按该节点路由规则与出口配置解析，跨节点中转不保证已抵达公网出口';}
function switchTab(key:string){activeTab.value=key;page.value=1;load();}
function selectedFilter():AccessFilter{return {...filters,from:fromLocal.value?utcInput(fromLocal.value):undefined,to:toLocal.value?utcInput(toLocal.value):undefined};}
let generation = 0;
const accountSummaryUserId = ref<string>();
const display = retainedQuery(() => { records.value = []; domains.value = []; total.value = 0; summary.value = null; accountSummary.value = null; selected.value = null; drawer.value = false; }, {
  name: 'access',
  read: () => ({ records: records.value, domains: domains.value, count: total.value, summary: summary.value, accounts: accountSummary.value, userId: accountSummaryUserId.value }),
  show: saved => { records.value = saved.records; domains.value = saved.domains; total.value = saved.count; summary.value = saved.summary; accountSummary.value = saved.accounts; accountSummaryUserId.value = saved.userId; }
});
// The names shown beside the records and in the filters.
const names = pageMemory(() => 'access-names', () => ({ users: users.value, nodes: nodes.value, rules: rules.value, chains: chains.value, outbounds: outbounds.value }),
  saved => { users.value = saved.users; nodes.value = saved.nodes; rules.value = saved.rules; chains.value = saved.chains; outbounds.value = saved.outbounds; });
async function load() {
  const current = ++generation;
  const tab = activeTab.value, currentPage = page.value, filter = selectedFilter();
  display.begin(tab, currentPage, filter);
  error.value = '';
  loading.value = true;
  try {
    const [result, totals, accounts] = await readTogether([
      tab === 'stats' ? accessAPI.domains(filter, currentPage) : accessAPI.list(filter, currentPage, tab === 'blocked'),
      accessAPI.summary(filter), accessAPI.accounts({ ...filter, domain: undefined })
    ]);
    if (current !== generation) return;
    if (tab === 'stats') { domains.value = result.items as DomainRecord[]; records.value = []; }
    else { records.value = result.items as AccessRecord[]; domains.value = []; }
    display.ready = true; total.value = result.total; summary.value = totals; accountSummary.value = accounts; accountSummaryUserId.value = filter.userId; error.value = '';
  } catch (e) { if (current === generation) { display.reject(e); error.value = (e as Error).message; } }
  finally { if (current === generation) loading.value = false; }
}
watch(() => route.query.tab, value => {
  const tab = typeof value === 'string' && tabs.some(item => item.key === value) ? value : 'all';
  if (tab !== activeTab.value) switchTab(tab);
});
function search(){page.value=1;load();} function changePage(value:number){page.value=value;load();}
async function loadNames(){try {const [u,n,r,c,o]=await Promise.all([userAPI.choices(1,'',100),choices((p,s)=>request<Page<NodeView>>(`/nodes/choices?page=${p}&pageSize=${s}&keyword=`)),policyAPI.list(1,'',100),choices((p,s)=>proxyAPI.chains('',p,s)),proxyAPI.outbounds('',1,100)]);users.value=u.items;nodes.value=n;rules.value=r.items;chains.value=c;outbounds.value=o.items;names.confirm();} catch(e) { showToast((e as Error).message, 'error'); }}
onMounted(()=>{names.restore();void instantLoad(()=>Promise.all([load(),loadNames()]));});
</script>
