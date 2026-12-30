<template>
 <section class="panel-card p-6 space-y-3">
  <div class="flex justify-between gap-3"><LabelHelp :help="notes"><h3 class="text-base font-semibold leading-normal">存储占用</h3></LabelHelp><button class="ios-btn-secondary" :disabled="loading" @click="load">{{ loading ? '读取中…' : '读取' }}</button></div>
  <ErrorState v-if="error" :message="error" @retry="load" />
  <div v-if="sample" class="text-xs space-y-3">
   <p>观察时间：{{ formatTime(sample.observedAt) }}</p>
   <p>中央主数据库已分配：{{ bytes(sample.mainDatabaseAllocatedBytes) }}；其中可复用页：{{ bytes(sample.mainDatabaseReusableBytes) }}。</p>
   <p>空间回收方式：{{ reclaimModes[sample.mainDatabaseReclaimMode] || '尚未上报' }}。<span v-if="sample.mainDatabaseReclaimPending">仍有空闲页等待后台分批回收。</span></p>
   <p>容量告警：{{ warningLabels[sample.warningLevel] }}<span v-if="sample.warningBytes">（提示 {{ bytes(sample.warningBytes) }} / 严重 {{ bytes(sample.criticalBytes) }}，按主库已分配大小判断，不含 WAL 与磁盘剩余空间）</span>。</p>
   <div class="rounded-lg bg-gray-50 p-3 space-y-2">
    <p>最近维护记录：{{ maintenanceLabel(sample.maintenance) }}</p>
    <p>尝试 {{ sample.maintenance.attempts }} 次；已记录失败 {{ sample.maintenance.failures }} 次；前序未确认结束 {{ sample.maintenance.unconfirmedAttempts }} 次。</p>
    <p v-if="sample.maintenance.updatedAt">最近持久记录：{{ formatTime(sample.maintenance.updatedAt) }}</p>
    <p>上次增量维护完成：{{ sample.maintenance.lastSuccessAt ? formatTime(sample.maintenance.lastSuccessAt) : '尚无完成记录' }}。完成不证明实际文件缩小。</p>
    <p class="text-gray-500">计数、阶段或原时间关系矛盾时拒绝读取；成功标签不能替代完整记录。时钟倒退时保留原状态，需核对后接续。</p>
    <p v-if="sample.maintenance.errorCode" class="text-amber-700">空间维护或存储暂不可用，后台会重试；访问清理已提交进度保留。请核对数据库与磁盘，不删除收据或游标。</p>
   </div>
   <div class="rounded-lg bg-gray-50 p-3 space-y-2">
    <p>流量整理：已合并 {{ sample.trafficStorage.compactedSamples.toLocaleString() }} 条流量明细，已淘汰 {{ sample.trafficStorage.retiredReceipts.toLocaleString() }} 张流量收据。</p>
    <p>最近成功：{{ sample.trafficStorage.lastSuccessAt ? formatTime(sample.trafficStorage.lastSuccessAt) : '尚无成功记录' }}。</p>
    <p v-if="sample.trafficStorage.errorCode" class="text-amber-700">流量整理失败，原始数据和已提交进度保留，请查看服务日志。</p>
    <p v-for="queue in sample.trafficQueues" :key="queue.nodeId">{{ queue.name }}：{{ queueLabels[queue.status] }}；完成 {{ queue.completed }}，节点确认 {{ queue.confirmed }}，已封存 {{ queue.retired }}。</p>
    <p>原始流量保留至少 24 小时后合并为分钟，核心分钟保留至少 7 天后合并为小时；编号收据双方确认至少 24 小时后淘汰。无编号收据接收超过 7 天、记账完成且无待处理批次时淘汰；超过窗口的重发可能重复计入。</p>
   </div>
   <table class="w-full text-left"><thead><tr><th class="py-2">数据</th><th>行数</th><th>保留边界</th></tr></thead><tbody><tr v-for="item in sample.tables" :key="item.kind"><td class="py-2">{{ names[item.kind] || '待核对数据' }}</td><td>{{ item.atLeast ? '至少 ' : '' }}{{ item.rows.toLocaleString() }}</td><td>{{ retentionNames[item.retention] }}</td></tr></tbody></table>
  </div>
  <div class="-mx-6 divide-y divide-black/[0.05]">
   <SettingRow v-slot="{ id }" label="提示阈值" help="数据库主文件达到这个大小时，在上面显示提示。只用来提醒，不会自动删除数据或触发维护；没设置时显示“未配置”。请按实际的日增长来定，磁盘余量另行核对。"><input :id="id" v-model.number="warningMiB" class="form-input-base min-w-0 !w-28 text-right" type="number" min="1" step="1" placeholder="未设置" />MiB</SettingRow>
   <SettingRow v-slot="{ id }" label="严重阈值"><input :id="id" v-model.number="criticalMiB" class="form-input-base min-w-0 !w-28 text-right" type="number" min="1" step="1" placeholder="未设置" />MiB</SettingRow>
   <p v-if="thresholdError" role="alert" class="px-6 py-3 text-sm text-ios-red">{{ thresholdError }}</p>
   <SettingSave :dirty="thresholdDirty" :saving="savingThresholds" @save="confirmThresholds" @reset="fillThresholds" />
  </div>
  <ConfirmDialog v-model="thresholdConfirming" title="保存存储容量告警阈值" :message="`将以主库已分配大小为基准，把提示阈值设为 ${bytes(warningBytes)}、严重阈值设为 ${bytes(criticalBytes)}。仅影响展示级别，不执行任何删除或维护。`" confirm-text="确认保存" @confirm="saveThresholds" />
 </section>
</template>
<script setup lang="ts">
import { formatBytes } from '../../../app/bytes';
import { computed,onMounted,onUnmounted,ref } from 'vue';
import { saveStorageThresholdsAPI,storageObservationAPI,storageThresholdsAPI,type StorageObservation,type SpaceMaintenanceJob,type StorageThresholds } from '../storageObservationApi';
import { invalidatesRead } from '../../../app/apiClient';
import { formatTime } from '../../../app/auth';
import ErrorState from '../../../components/ErrorState.vue';
import LabelHelp from '../../../components/LabelHelp.vue';
import SettingRow from '../../../components/SettingRow.vue';
import SettingSave from '../../../components/SettingSave.vue';
import { showToast } from '../../../app/api';
import ConfirmDialog from '../../../components/ConfirmDialog.vue';
const emit=defineEmits<{(e:'settled'):void}>();
const notes='点“读取”才统计，每类只读有限行数，达到上限时显示“至少”，不是实际总量。\n数据库主文件还包含其他业务数据，不是访问记录单独占用，也不含 WAL、备份和磁盘剩余空间。\n清理访问记录时保留日汇总和累计消费；清理完成后每次最多回收 32 个空闲页，文件不一定马上变小。';
const sample=ref<StorageObservation|null>(null),loading=ref(false),error=ref('');let generation=0,stopped=false;
const queueLabels:Record<string,string>={recovery_pending:'旧队列已封存，等待恢复节点',legacy:'旧协议，按 7 天完成记账窗口整理收据',gap:'有未完成编号，暂缓淘汰',confirmation_pending:'等待节点确认',ready:'已确认，按窗口整理'};
const names:Record<string,string>={domain_minutes:'访问分钟记录',domain_hours:'访问记录小时流量',account_hours:'账户小时流量',account_samples:'账户采样明细',domain_days:'访问记录日流量',account_days:'账户日汇总',access_receipts:'访问批次原收据',account_receipts:'流量批次原收据',account_cursors:'账户累计游标',core_samples:'核心流量明细',core_minutes:'核心分钟用量',account_minutes:'账户分钟用量',core_hours:'核心历史小时用量'};
const retentionNames={policy:'按保留策略清理',long_term:'长期保留',one_day:'原始样本至少 24 小时，之后分批合并为分钟',seven_days:'分钟明细至少 7 天，之后分批合并为小时',confirmed_window:'编号确认后至少 24 小时；无编号已完成收据至少 7 天且无待处理批次',replay_protection:'幂等与消费保护，保留'};
const reclaimModes={none:'旧格式不支持在线增量回收，保留空闲页供复用',full:'数据库原生自动回收，实际文件缩小仍需观察',incremental:'默认后台分批回收空闲页，独立于流量整理重试；实际文件缩小仍需观察'};
const warningLabels={unknown:'未配置，不判断安全或超限',ok:'低于提示阈值',warning:'已达到提示阈值',critical:'已达到严重阈值'};
const thresholds=ref<StorageThresholds|null>(null),thresholdError=ref('');
const warningMiB=ref<number|null>(null),criticalMiB=ref<number|null>(null);
const savingThresholds=ref(false),thresholdConfirming=ref(false);
const MiB=1024*1024;
const warningBytes=computed(()=>Math.round((warningMiB.value||0)*MiB));
const criticalBytes=computed(()=>Math.round((criticalMiB.value||0)*MiB));
const thresholdInputValid=computed(()=>{const w=warningBytes.value,c=criticalBytes.value;return w>=MiB && c>w;});
const storedMiB=(value?:number)=>value?Math.round(value/MiB):null;
const thresholdDirty=computed(()=>(warningMiB.value||null)!==storedMiB(thresholds.value?.warningBytes)||(criticalMiB.value||null)!==storedMiB(thresholds.value?.criticalBytes));
function fillThresholds(){warningMiB.value=storedMiB(thresholds.value?.warningBytes);criticalMiB.value=storedMiB(thresholds.value?.criticalBytes);}
function confirmThresholds(){if(!thresholdInputValid.value){showToast('提示阈值至少 1 MiB，严重阈值须大于提示阈值','error');return;}thresholdConfirming.value=true;}
function bytes(value:number){return formatBytes(value, 1, 'MiB');}
function maintenanceLabel(value:SpaceMaintenanceJob){return {idle:'尚无维护尝试',running:'开始已记录，结束结果尚未确认；不能据此判断当前仍在执行',skipped:'本轮未执行增量操作，保留原数据库模式',success:'本轮增量维护流程已完成，不代表全库缩减',error:'本轮维护失败，保留原清理结果'}[value.status] || '记录需核对';}
async function load() {
  if (loading.value) return;
  const current = ++generation;
  loading.value = true;
  error.value = '';
  try {
    const result = await storageObservationAPI();
    if (current === generation) sample.value = result;
  } catch (e) {
    if (current !== generation) return;
    if (invalidatesRead(e)) sample.value = null;
    error.value = (e as Error).message;
  } finally {
    if (current === generation) loading.value = false;
  }
}
async function loadThresholds(){thresholdError.value='';try{const result=await storageThresholdsAPI();if(stopped)return;thresholds.value=result;fillThresholds();}catch(e){if(!stopped){thresholdError.value=(e as Error).message;thresholds.value=null;}}finally{emit('settled');}}
async function saveThresholds(){thresholdConfirming.value=false;if(savingThresholds.value||!thresholdInputValid.value)return;savingThresholds.value=true;thresholdError.value='';try{const current=thresholds.value;const result=await saveStorageThresholdsAPI({warningBytes:warningBytes.value,criticalBytes:criticalBytes.value,expectedRevision:current?current.revision:0});if(stopped)return;thresholds.value=result;fillThresholds();showToast('存储提醒阈值已保存');if(sample.value)void load();}catch(e){if(!stopped){thresholdError.value=(e as Error).message+'。结果未确认，请重新打开后核对。';}}finally{if(!stopped)savingThresholds.value=false;}}
onMounted(()=>{void loadThresholds();});
onUnmounted(()=>{stopped=true;generation++;});
</script>
