<template>
  <span class="inline-flex flex-wrap items-baseline gap-x-3 gap-y-1">
    <button v-if="eligible && !pending" type="button" class="text-ios-blue hover:underline" :disabled="busy" @click="capture">重启核心</button>
    <span v-else class="text-ios-secondary">{{ pending ? '正在重启核心，等待节点结果' : `不能重启核心：${blockedReason}` }}</span>
    <span v-if="latest && !pending" :class="latest.status === 'failed' ? 'text-ios-red' : 'text-ios-secondary'">
      {{ latest.status === 'failed' ? '上次重启失败，保护状态保持' : '上次重启已完成' }} · 配置 #{{ latest.revision }} · {{ formatTime(latest.createdAt) }}{{ latest.code ? ` · ${latest.code}` : '' }}
    </span>
    <span v-if="error" role="alert" class="text-ios-red">{{ error }} <button type="button" class="ml-1 text-ios-blue hover:underline" :disabled="loading" @click="load">重试</button></span>
    <ConfirmDialog v-model="confirm" title="重启当前代理核心" :message="`服务器 ${node.name}，配置 #${capturedRevision}。现有连接会中断，重新加载当前成功配置。`" warning-details="任务受理不等于执行成功，请等待节点回执确认。" confirm-text="确认重启" @confirm="restart" />
  </span>
</template>
<script setup lang="ts">
import {computed,onMounted,onUnmounted,ref,watch} from 'vue';import {nodeAPI,type NodeView,type RestartTask} from '../api';import {formatTime} from '../../../app/auth';import {showToast} from '../../../app/api';import ConfirmDialog from '../../../components/ConfirmDialog.vue';
const props=defineProps<{node:NodeView}>();const items=ref<RestartTask[]>([]),error=ref(''),loading=ref(false),busy=ref(false),confirm=ref(false),capturedRevision=ref(0);let timer:ReturnType<typeof setTimeout>|null=null;let generation=0;let stopped=false;
const now=ref(Date.now());let freshnessTimer:ReturnType<typeof setInterval>|undefined;
const fresh=computed(()=>{const age=now.value-Date.parse(props.node.lastHeartbeat);return age>=-5000&&age<45000;});
const pending=computed(()=>items.value.some(item=>item.status==='pending'));const eligible=computed(()=>fresh.value&&props.node.enabled&&['online','degraded'].includes(props.node.status)&&(props.node.heartbeat.current_revision??0)>0);
// The API returns the newest task first.
const latest=computed(()=>items.value[0]);
const blockedReason=computed(()=>!fresh.value?'心跳已过期，等待服务器上线':!props.node.enabled?'控制连接已关闭':!(props.node.heartbeat.current_revision??0)?'尚无运行配置':'当前服务器状态不允许');
function capture(){if(!eligible.value||pending.value||busy.value)return;capturedRevision.value=props.node.heartbeat.current_revision??0;confirm.value=true;}
async function load(){if(loading.value||stopped||document.visibilityState !== 'visible')return;const current=++generation;loading.value=true;try{const result=await nodeAPI.restartTasks(props.node.id);if(current===generation){items.value=result.items;error.value='';}}catch(e){if(current===generation)error.value=(e as Error).message;}finally{if(current===generation){loading.value=false;if(timer)clearTimeout(timer);timer=null;if(pending.value&&!stopped)timer=setTimeout(()=>{timer=null;void load();},2500);}}}
async function restart(){if(busy.value||!eligible.value||pending.value)return;busy.value=true;try{await nodeAPI.restartCore(props.node.id,capturedRevision.value);showToast('重启任务已受理，等待节点结果');await load();}catch(e){error.value=(e as Error).message;}finally{busy.value=false;}}
function visibilityChanged(){if(document.visibilityState === 'visible')void load();else if(timer){clearTimeout(timer);timer=null;}}
document.addEventListener('visibilitychange', visibilityChanged);
watch(()=>props.node.id,()=>{generation++;loading.value=false;confirm.value=false;items.value=[];void load();});onMounted(()=>{void load();freshnessTimer=setInterval(()=>{now.value=Date.now();},5000);});onUnmounted(()=>{document.removeEventListener('visibilitychange', visibilityChanged);if(freshnessTimer)clearInterval(freshnessTimer);stopped=true;generation++;if(timer)clearTimeout(timer);});
</script>
