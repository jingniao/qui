import { nodeAPI, type CoreName, type NodeView } from '../nodes/api';
import { confirmedRevision, needsBaseline, publishBaselineAndWait } from './nodeBaseline';
import { gostInstallRelease, nginxInstallRelease } from './coreReleases';
import { coreUpdatesAPI, type CoreUpdateTask } from './coreUpdatesApi';

// installCore queues a pinned core (GOST, or the qui Nginx guard) on one server
// with the release information filled in automatically: a server that never had
// a configuration first gets its baseline revision, exactly like the 代理核心
// page does before a core task. The task is answered by the Agent; follow it
// with watchCoreTask.
export async function installCore(node: NodeView, component: Extract<CoreName, 'gost' | 'nginx'>): Promise<CoreUpdateTask> {
  if (needsBaseline(node)) await publishBaselineAndWait(node);
  const release = component === 'nginx' ? await nginxInstallRelease(node) : await gostInstallRelease(node);
  return coreUpdatesAPI.queue({ nodeId: node.id, revision: confirmedRevision(node), component, ...release });
}

export type CoreTaskState = { status: 'queued' | 'running' | 'success' | 'failed'; code: string };

const TASK_LABELS: Record<string, string> = {
  rejected: '节点拒绝', rolled_back: '已回退', failed_closed: '未确认已关闭', cleared: '已清除', superseded: '已由重装接替'
};

// findCoreTask pages through the core tasks (newest first) until it finds one
// task. null means the task no longer exists.
async function findCoreTask(id: string): Promise<CoreUpdateTask | null> {
  const pageSize = 50;
  for (let page = 1; ; page++) {
    const result = await coreUpdatesAPI.tasks(page, pageSize);
    const row = result.items.find(item => item.id === id);
    if (row) return row;
    if (page * pageSize >= result.total || result.items.length === 0) return null;
  }
}

// watchCoreTask follows one install task until the server reports the core in
// its capabilities (success) or the task ends without it. It never assumes
// success from the task row alone: the core must be reported enabled.
export async function watchCoreTask(task: CoreUpdateTask, onChange: (state: CoreTaskState) => void, timeoutMs = 300_000): Promise<CoreTaskState> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const node = await nodeAPI.get(task.nodeId);
    if (node.capabilities?.cores?.some(core => core.name === task.component)) {
      const done: CoreTaskState = { status: 'success', code: '' };
      onChange(done);
      return done;
    }
    const row = await findCoreTask(task.id);
    if (!row) {
      const missing: CoreTaskState = { status: 'failed', code: '安装任务记录已不存在' };
      onChange(missing);
      return missing;
    }
    if (row.status !== 'queued' && row.status !== 'running' && row.status !== 'success') {
      const failed: CoreTaskState = { status: 'failed', code: `${TASK_LABELS[row.status] || row.status}${row.result?.code ? `（${row.result.code}）` : ''}` };
      onChange(failed);
      return failed;
    }
    onChange({ status: row.status === 'running' ? 'running' : 'queued', code: '' });
    if (Date.now() >= deadline) {
      const timedOut: CoreTaskState = { status: 'failed', code: '等待安装超时（5 分钟）' };
      onChange(timedOut);
      return timedOut;
    }
    await new Promise(resolve => setTimeout(resolve, 3000));
  }
}
