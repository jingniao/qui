import { request } from '../../app/apiClient';

// Background operations run on the panel: node policy publication, tunnel
// application with GOST installation, baseline before an upgrade and the Nginx
// guard installation. Closing the page never stops them; pages only read
// progress and offer resume or cancel.
export type OperationKind = 'node_publish' | 'tunnel_apply' | 'baseline_upgrade' | 'core_install';
export type OperationStatus = 'running' | 'paused' | 'succeeded' | 'finished_with_errors' | 'failed' | 'canceled';
export type OperationStepStatus = 'queued' | 'running' | 'waiting' | 'success' | 'unchanged' | 'failed' | 'unconfirmed' | 'not_submitted';
export type OperationAction = 'publish_changed' | 'baseline' | 'core_install' | 'agent_update' | 'tunnel_publish';

export interface OperationStep {
  position: number;
  nodeId: string;
  nodeName: string;
  action: OperationAction;
  status: OperationStepStatus;
  revision?: number;
  batchId?: string;
  taskId?: string;
  resultCode?: string;
  message: string;
  submittedAt?: string;
  updatedAt: string;
}

export interface OperationJob<R = unknown> {
  id: string;
  kind: OperationKind;
  status: OperationStatus;
  message: string;
  result?: R;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
  steps: OperationStep[];
}

export interface BaselineUpgradeItem {
  nodeId: string;
  action: 'agent_update' | 'core_install';
  component?: string;
  version: string;
  url?: string;
  sha256?: string;
}

export const operationJobsAPI = {
  // undefined when this kind never ran.
  current: <R = unknown>(kind: OperationKind) => request<OperationJob<R> | undefined>(`/operation-jobs/current?kind=${kind}`),
  get: <R = unknown>(id: string) => request<OperationJob<R>>(`/operation-jobs/${encodeURIComponent(id)}`),
  nodePublish: (nodeIds: string[], summary: string) => request<OperationJob>('/operation-jobs/node-publish', 'POST', { nodeIds, summary }),
  baselineUpgrade: (items: BaselineUpgradeItem[]) => request<OperationJob>('/operation-jobs/baseline-upgrade', 'POST', { items }),
  coreInstall: (nodeId: string, component: 'nginx') => request<OperationJob>('/operation-jobs/core-install', 'POST', { nodeId, component }),
  resume: (id: string, skipCurrent: boolean) => request<OperationJob>(`/operation-jobs/${encodeURIComponent(id)}/resume`, 'POST', { skipCurrent }),
  cancel: (id: string) => request<OperationJob>(`/operation-jobs/${encodeURIComponent(id)}/cancel`, 'POST', {}),
};

// A job is active while it is unfinished or still follows a submitted step.
export function operationActive(job: OperationJob | null | undefined): boolean {
  return !!job && (job.status === 'running' || job.status === 'paused' || job.steps.some(step => step.status === 'running' || step.status === 'waiting'));
}

// followOperationJob polls a job until it ends or pauses, reporting every read.
// It stops early (answering null) once alive() turns false, e.g. when the page
// closes; the job itself keeps running on the panel.
export async function followOperationJob<R>(
  job: OperationJob<R>,
  onUpdate: (job: OperationJob<R>) => void,
  alive: () => boolean,
  interval = 3000
): Promise<OperationJob<R> | null> {
  let current = job;
  onUpdate(current);
  // A paused job waits for the Owner, so polling stops there too.
  while (operationActive(current) && current.status !== 'paused') {
    await new Promise(resolve => setTimeout(resolve, interval));
    if (!alive()) return null;
    current = await operationJobsAPI.get<R>(current.id);
    if (!alive()) return null;
    onUpdate(current);
  }
  return current;
}

export const OPERATION_STEP_TONE: Record<OperationStepStatus, string> = {
  queued: 'text-ios-secondary',
  running: 'text-ios-secondary',
  waiting: 'text-ios-secondary',
  success: 'text-ios-green',
  unchanged: 'text-ios-secondary',
  failed: 'text-ios-red',
  unconfirmed: 'text-ios-orange',
  not_submitted: 'text-ios-secondary'
};

const STEP_STATUS_LABELS: Record<OperationStepStatus, string> = {
  queued: '排队中',
  running: '提交中',
  waiting: '等待确认',
  success: '已完成',
  unchanged: '无变化',
  failed: '失败',
  unconfirmed: '未确认',
  not_submitted: '未提交'
};

const ACTION_LABELS: Record<OperationAction, string> = {
  publish_changed: '发布',
  baseline: '基础配置',
  core_install: '安装内核',
  agent_update: '升级 Agent',
  tunnel_publish: '下发'
};

// The text shown for one step: its own message, else its status label.
export function operationStepText(step: OperationStep): string {
  if (step.message) return step.message;
  if (step.status === 'queued' && step.action !== 'publish_changed') return `${ACTION_LABELS[step.action]}：${STEP_STATUS_LABELS.queued}`;
  if (step.status === 'queued') return '等待前面的节点完成';
  return STEP_STATUS_LABELS[step.status];
}

export const OPERATION_BACKGROUND_NOTE = '操作在服务器上进行，关闭页面不影响。';
