<template>
  <AppDialog v-model="open" :title="preview?.mode === 'cancel' ? '取消服务器登记' : '删除服务器'" :show-footer="false">
    <div class="space-y-4 text-sm text-ios-secondary">
      <p v-if="loading">正在检查服务器引用与发布状态…</p>
      <p v-else-if="preview?.mode === 'cancel'">确认取消服务器 {{ target?.name }} 的登记？记录将直接移除。</p>
      <p v-else-if="preview">确认删除服务器 {{ target?.name }}？证书将立即吊销，退出所有节点分组，历史流量与访问记录保留。</p>
      <DeletionDetails v-if="preview" :preview="preview" />
      <p v-if="batchOnly" role="status" class="text-ios-orange">{{ waiting ? '正在结束发布批次，完成后自动删除…' : '还有发布批次没结束。选「结束批次后删除」：这台服务器上没完成的下发会取消，其他已应用的服务器回滚到发布前，完成后自动删除。' }}</p>
      <p v-if="error" role="alert" class="text-ios-red">{{ error }}</p>
      <div class="flex justify-end gap-3">
        <button class="ios-dialog-btn-secondary" :disabled="deleting" @click="open = false">取消</button>
        <button v-if="batchOnly && !waiting" class="ios-dialog-btn-danger" :disabled="loading || deleting" @click="waitThenRemove">结束批次后删除</button>
        <button v-if="preview && !preview.blockers.length && preview.mode !== 'deleted'" class="ios-dialog-btn-danger" :disabled="loading || deleting" @click="remove">{{ deleting ? '处理中…' : preview.mode === 'cancel' ? '确认取消登记' : '确认删除' }}</button>
      </div>
    </div>
  </AppDialog>
</template>
<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { nodeAPI, type NodeView, type DeletionPreview, type DeletionBlocker } from '../api';
import { APIError } from '../../../app/apiClient';
import { showToast } from '../../../app/api';
import AppDialog from '../../../components/AppDialog.vue';
import DeletionDetails from '../../../components/DeletionDetails.vue';
import { pendingCleanupMessage } from '../../../app/deletion';
const emit = defineEmits<{ changed: [] }>();
const open = ref(false), loading = ref(false), deleting = ref(false), error = ref('');
const target = ref<NodeView | null>(null), preview = ref<DeletionPreview | null>(null);
let generation = 0;
// A batch still deploying or rolling back is the only thing a server deletion
// waits for; everything else that references the server is removed or rewritten.
const waiting = ref(false);
const batchOnly = computed(() => !!preview.value?.blockers.length && preview.value.mode !== 'deleted' && preview.value.blockers.every(item => item.kind === 'deployment_batch'));
watch(open, value => { if (!value) waiting.value = false; });
async function prompt(node: NodeView) {
  const current = ++generation;
  target.value = node; preview.value = null; error.value = ''; open.value = true; loading.value = true;
  try { const result = await nodeAPI.deletionPreview(node.id); if (current === generation) preview.value = result; }
  catch (e) { if (current === generation) error.value = (e as Error).message; }
  finally { if (current === generation) loading.value = false; }
}
async function remove() {
  if (!target.value || !preview.value || preview.value.blockers.length || deleting.value) return;
  deleting.value = true; error.value = '';
  try {
    const result = await nodeAPI.deleteNode(target.value.id);
    showToast((preview.value.mode === 'cancel' ? '服务器登记已取消' : '服务器已删除') + pendingCleanupMessage(result?.pendingNodes));
    open.value = false; emit('changed');
  } catch (e) {
    error.value = (e as Error).message;
    const blockers = (e as APIError).details?.blockers;
    if (Array.isArray(blockers)) preview.value = { ...preview.value, blockers: blockers as DeletionBlocker[] };
  } finally { deleting.value = false; }
}
// Each attempt lets the panel end this server's share of the batches (its
// unanswered deployment is cancelled and the servers that applied it roll
// back); the deletion succeeds once those rollbacks finished.
async function waitThenRemove() {
  if (!target.value || waiting.value) return;
  const current = generation, id = target.value.id;
  waiting.value = true; error.value = '';
  try {
    while (open.value && current === generation) {
      try {
        const result = await nodeAPI.deleteNode(id);
        if (current !== generation) return;
        showToast('服务器已删除' + pendingCleanupMessage(result?.pendingNodes));
        open.value = false; emit('changed');
        return;
      } catch (e) {
        const blockers = (e as APIError).details?.blockers;
        if (!Array.isArray(blockers) || !blockers.length || !blockers.every(item => item.kind === 'deployment_batch')) throw e;
        if (current === generation && preview.value) preview.value = { ...preview.value, blockers: blockers as DeletionBlocker[] };
      }
      await new Promise(resolve => setTimeout(resolve, 3000));
    }
  } catch (e) {
    if (current !== generation) return;
    error.value = (e as Error).message;
    const blockers = (e as APIError).details?.blockers;
    if (Array.isArray(blockers) && preview.value) preview.value = { ...preview.value, blockers: blockers as DeletionBlocker[] };
  } finally {
    if (current === generation) waiting.value = false;
  }
}
defineExpose({ prompt });
</script>
