import { APIError } from '../../app/apiClient';
import { followOperationJob, OPERATION_BACKGROUND_NOTE, operationActive, operationJobsAPI, type OperationJob } from '../system/operationJobs';
import { tunnelAPI, type PublishPlan, type PublishResult, type PublishSelection, type TunnelApplyResult } from './api';
import { resultLabels } from './model';

// Saving, deleting or rotating a tunnel or rule applies it at once; there is no
// separate publish step. The server plans the change, installs GOST where a
// server lacks it, orders the change exit to entry and reverts every server
// when one fails. All of that runs on the panel: closing the page does not stop
// it, and reopening the tunnel page shows the job again.

type Progress = (text: string) => void;
export type TunnelApplyJob = OperationJob<TunnelApplyResult>;

function planProblem(plan: PublishPlan): string {
  const conflicts = plan.conflicts.map(c => `${plan.servers.find(s => s.nodeId === c.nodeId)?.nodeName || c.nodeId}:${c.port} 已被 ${c.usedBy} 占用`);
  return [plan.message || '配置检查未通过', ...conflicts].join('；');
}

// tunnelJobProgress describes what the job is doing now.
export function tunnelJobProgress(job: TunnelApplyJob): string {
  const step = job.steps.find(s => s.status === 'running' || s.status === 'waiting');
  if (!step) return `正在应用…${OPERATION_BACKGROUND_NOTE}`;
  if (step.action === 'baseline') return `正在为 ${step.nodeName} 发布基础配置…${OPERATION_BACKGROUND_NOTE}`;
  if (step.action === 'core_install') return `正在为 ${step.nodeName} 安装 GOST…${OPERATION_BACKGROUND_NOTE}`;
  return `正在下发到服务器…${OPERATION_BACKGROUND_NOTE}`;
}

// tunnelJobResult turns a finished job into the publication result, or throws
// the error that stopped it. An unconfirmed publication reads as publishing.
export function tunnelJobResult(job: TunnelApplyJob): PublishResult {
  if (job.result?.publish) return job.result.publish;
  if (job.result?.error) throw new APIError(409, job.result.error.code, job.result.error.message, job.result.error.details || {});
  if (job.status === 'finished_with_errors') return { status: 'publishing', servers: [], gostRemovable: [] };
  throw new Error(job.message || '应用未完成');
}

// followTunnelJob follows a job until it ends. alive() turning false (the page
// closed) stops following; the panel continues and the result reads as
// publishing.
export async function followTunnelJob(job: TunnelApplyJob, progress: Progress, alive: () => boolean = () => true): Promise<PublishResult> {
  const finished = await followOperationJob(job, current => progress(tunnelJobProgress(current)), alive);
  if (!finished) return { status: 'publishing', servers: [], gostRemovable: [] };
  return tunnelJobResult(finished);
}

export async function applyTunnelChanges(selection: PublishSelection, progress: Progress = () => {}, alive: () => boolean = () => true): Promise<PublishResult> {
  progress('正在检查配置…');
  const created = await tunnelAPI.apply(selection);
  if (!created.job) throw new Error(planProblem(created.plan));
  return followTunnelJob(created.job, progress, alive);
}

// activeTunnelJob answers the tunnel job still running on the panel, if any.
export async function activeTunnelJob(): Promise<TunnelApplyJob | null> {
  const job = await operationJobsAPI.current<TunnelApplyResult>('tunnel_apply');
  return operationActive(job) ? job : null;
}

// applyProblem is empty when every server applied the change (or had nothing to change).
export function applyProblem(result: PublishResult): string {
  if (result.status === 'publishing') return '已提交，服务器仍在应用，稍后刷新查看状态。';
  const bad = result.servers.filter(s => s.status !== 'applied' && s.status !== 'unchanged');
  return bad.map(s => `${s.nodeName}：${s.message || resultLabels[s.status]}`).join('；');
}

export function rollbackFailure(result: PublishResult): string {
  const nodes = result.servers.filter(s => s.status === 'rollback_failed' || s.status === 'applied');
  return `自动回滚失败，以下服务器可能仍运行新配置：${nodes.map(s => s.nodeName).join('、')}。`;
}

/** Drops a message's own closing punctuation so the banner can append its own sentence. */
export function clause(text: string): string {
  return text.replace(/[。．.！!]+$/u, '');
}
