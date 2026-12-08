<template>
  <div class="space-y-1">
    <label class="block text-xs">
      <input type="checkbox" :checked="modelValue" @change="toggle(($event.target as HTMLInputElement).checked, $event)" />
      防偷流量（SNI 守卫）
    </label>
    <p class="text-xs">握手只放行本入站的伪装域名，防止节点被当作 CDN 中转。握手目标使用开启了 CDN 的自有域名时建议开启。</p>
    <p v-if="installState === 'queued' || installState === 'running'" role="status" class="text-xs text-ios-blue">Nginx（Reality 防偷守卫）安装中…安装完成后才能发布。安装在服务器上进行，关闭页面不影响。</p>
    <p v-else-if="installState === 'success'" role="status" class="text-xs text-ios-green">Nginx（Reality 防偷守卫）已安装。</p>
    <p v-else-if="installState === 'failed'" role="alert" class="text-xs text-ios-orange">
      Nginx 安装失败：{{ installError }}
      <button type="button" class="text-ios-blue hover:underline ml-1" @click="startInstall">重试</button>
    </p>
    <p v-if="outdated" role="alert" class="text-xs text-ios-orange">
      该节点 Agent 版本过旧，需先升级 Agent 才能安装 Nginx
      <RouterLink to="/nodes/versions" class="text-ios-blue hover:underline ml-1">去升级</RouterLink>
    </p>
    <ConfirmDialog
      v-model="confirmVisible"
      title="安装 Nginx"
      message="开启防偷流量需要在该节点安装 Nginx（Reality 防偷守卫）"
      warning-details="安装由节点 Agent 下载 qui 发布的固定版本并校验摘要；安装完成前该入站可以保存，但不能发布。"
      confirm-text="安装并开启"
      :is-danger="false"
      @confirm="confirmInstall"
    />
  </div>
</template>
<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue';
import { RouterLink } from 'vue-router';
import ConfirmDialog from '../../../../components/ConfirmDialog.vue';
import type { NodeView } from '../../../nodes/api';
import { followOperationJob, operationActive, operationJobsAPI, type OperationJob } from '../../../system/operationJobs';
import { sniGuardAction } from './sniGuardModel';

// The switch is always shown for a Reality inbound (Owner rule, 2026-11-29): a
// missing Nginx core is a prerequisite that can be installed from here, so the
// switch asks to install it instead of being hidden.
const props = defineProps<{ modelValue: boolean; server?: NodeView }>();
const emit = defineEmits<{ (e: 'update:modelValue', value: boolean): void }>();

const installed = computed(() => Boolean(props.server?.capabilities?.cores?.some(core => core.name === 'nginx')));
const supported = computed(() => Boolean(props.server?.nginxCoreSupported));
const confirmVisible = ref(false);
const outdated = ref(false);
const installState = ref<'' | 'queued' | 'running' | 'success' | 'failed'>('');
const installError = ref('');

function toggle(on: boolean, event?: Event) {
  outdated.value = false;
  const installing = installState.value === 'queued' || installState.value === 'running' || installState.value === 'success';
  const action = sniGuardAction(on, { installed: installed.value, supported: supported.value, installing });
  if (action === 'set') {
    emit('update:modelValue', on);
    return;
  }
  // Not installed: keep the switch off until the Owner confirms the install.
  if (event) (event.target as HTMLInputElement).checked = false;
  emit('update:modelValue', false);
  if (action === 'confirm-install') confirmVisible.value = true;
  else outdated.value = true;
}

// A Reality preset that switches the guard on asks through the same path. The
// editor calls this explicitly: a stored value loaded into the form is shown as
// it is, even when the node lost its Nginx core.
defineExpose({ request: (on: boolean) => toggle(on) });

function confirmInstall() {
  emit('update:modelValue', true);
  void startInstall();
}

// The panel installs Nginx in the background (baseline first where the server
// never confirmed a configuration). Closing the editor only stops following;
// reopening it shows the running installation again.
let mounted = true;
onUnmounted(() => { mounted = false; });

function showJob(job: OperationJob) {
  if (operationActive(job)) {
    installState.value = job.steps.some(step => step.action === 'core_install' && step.status === 'waiting') ? 'running' : 'queued';
    return;
  }
  installState.value = job.status === 'succeeded' ? 'success' : 'failed';
  installError.value = job.status === 'succeeded' ? '' : job.message || job.steps.find(step => step.status === 'failed')?.message || '安装未完成';
}

async function follow(job: OperationJob) {
  const finished = await followOperationJob(job, showJob, () => mounted);
  if (finished) showJob(finished);
}

async function startInstall() {
  const server = props.server;
  if (!server) return;
  installState.value = 'queued';
  installError.value = '';
  try {
    await follow(await operationJobsAPI.coreInstall(server.id, 'nginx'));
  } catch (e) {
    installState.value = 'failed';
    installError.value = (e as Error).message;
  }
}

// The server may arrive after the editor opens.
watch(() => props.server?.id, async () => {
  const server = props.server;
  if (!server || installed.value) return;
  try {
    const job = await operationJobsAPI.current('core_install');
    if (mounted && operationActive(job) && job!.steps.some(step => step.nodeId === server.id)) await follow(job!);
  } catch (e) {
    installState.value = 'failed';
    installError.value = `无法读取安装进度：${(e as Error).message}`;
  }
}, { immediate: true });
</script>
