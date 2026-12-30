<template>
 <section class="panel-card p-6 space-y-3">
  <div class="flex justify-between gap-3"><LabelHelp :help="notes"><h3 class="text-base font-semibold leading-normal">清理进度</h3></LabelHelp><button class="ios-btn-secondary" :disabled="loading" @click="load">刷新</button></div>
  <ErrorState v-if="error" :message="error" @retry="load" />
  <div v-if="job" class="space-y-2 text-xs">
   <p :class="job.errorCode ? 'text-amber-700' : 'text-gray-600'">{{ state(job) }}</p>
   <p v-if="job.generation">第 {{ job.generation }} 轮 · {{ phase(job.phase) }} · 每批最多 {{ job.batchRows }} 行</p>
   <p>本轮已提交删除 {{ job.deletedRun }} 行；累计 {{ job.deletedTotal }} 行；失败尝试 {{ job.failures }} 次。</p>
   <p v-if="job.generation">本轮期限：允许 {{ job.policy.allowedDays }} 天，阻断 {{ job.policy.blockedDays }} 天，小时流量和账户明细 {{ job.policy.hourlyDays }} 天。</p>
   <p v-if="job.updatedAt">最近持久记录：{{ formatTime(job.updatedAt) }}</p>
   <p>上次整轮完成：{{ job.lastSuccessAt ? formatTime(job.lastSuccessAt) : '尚无完成记录' }}</p>
   <p v-if="job.errorCode" class="text-amber-700">存储或清理暂不可用，后台会重试；请核对磁盘、数据库和迁移。不能据失败记录认为超期数据已清除。</p>
  </div>
 </section>
</template>
<script setup lang="ts">
import { onMounted,onUnmounted,ref } from 'vue';
import { retentionJobAPI,type RetentionJob } from '../retentionJobApi';
import { invalidatesRead } from '../../../app/apiClient';
import { formatTime } from '../../../app/auth';
import ErrorState from '../../../components/ErrorState.vue';
import LabelHelp from '../../../components/LabelHelp.vue';
const emit=defineEmits<{(e:'settled'):void}>();
const notes='中断后从原断点继续，保留时间变化后按新期限重新开始。\n这里是已保存的记录，不代表服务此刻正在运行；磁盘故障时失败状态也可能存不下来。\n失败只记到当时读取的断点上，不会覆盖之后的新结果。记录互相矛盾时会拒绝读取，不会当作已完成。';
const job=ref<RetentionJob|null>(null),loading=ref(false),error=ref('');let generation=0,stopped=false;
async function load() {
  if (loading.value) return;
  const current = ++generation;
  loading.value = true;
  error.value = '';
  try {
    const result = await retentionJobAPI();
    if (current === generation) job.value = result;
  } catch (e) {
    if (current !== generation) return;
    if (invalidatesRead(e)) job.value = null;
    error.value = (e as Error).message;
  } finally {
    if (current === generation) loading.value = false;
    emit('settled');
  }
}
function state(value:RetentionJob){if(value.errorCode)return '最近清理尝试失败，保留已提交进度';return ({idle:'尚未开始清理',running:'本轮清理未完成，等待后台接续',error:'本轮清理失败，等待后台重试',success:'上次整轮清理已提交'} as Record<string,string>)[value.status] || '记录状态需核对';}
function phase(value:number){return ['允许访问记录','阻断访问记录','域名小时流量','账户小时流量','账户流量明细','本轮已完成'][value] || '阶段需核对';}
onMounted(load);onUnmounted(()=>{stopped=true;generation++;});
</script>
