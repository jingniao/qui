import { request, type Page } from '../../app/apiClient';

export interface Revision {
  id: number; author: string; summary: string; status: string; createdAt: string;
  nodeId: string; resultCode: string; failureReason?: string; batchId?: string;
}
export interface RevisionChange {
  category: string; id: string; kind: 'added' | 'removed' | 'modified';
  field: string; before: string; after: string; hidden: boolean;
}
export interface RevisionDiff {
  nodeId: string; baseRevision: number; revision: number; changes: RevisionChange[];
  // The Nginx SNI guard whitelist this revision runs (name → handshake target); never the port or keys.
  guardRoutes?: { serverName: string; target: string }[];
}
export interface NodePublication {
  revision: number;
  status: string;
  batchId?: string;
}
export interface NodePublishCandidate { id: string; name: string; }
export interface NodePublishPreviewFailure extends NodePublishCandidate { error: string; }

export type InboundPublishState = 'effective' | 'modified' | 'pending' | 'unpublished';
export interface InboundStateItem { inboundId: string; state: InboundPublishState; failedAt?: string; failureReason?: string; code?: string; revision?: number; }

export const deploymentAPI = {
  inboundStatesBatch: (nodeIds: string[]) => request<{ items: { nodeId: string; items: InboundStateItem[]; error?: string }[] }>(`/nodes/inbound-states?nodeIds=${encodeURIComponent(nodeIds.join(','))}`),
  diff: (revision: number, baseRevision?: number) => request<RevisionDiff>(`/revisions/${revision}/diff${baseRevision === undefined ? '' : '?baseRevision=' + baseRevision}`),
  rollbackNode: (nodeId: string, revision: number) => request(`/nodes/${encodeURIComponent(nodeId)}/rollback`, 'POST', { revision }),
  rollbackBatch: (batchId: string) => request(`/deployment-batches/${encodeURIComponent(batchId)}/rollback`, 'POST'),
  batch: (batchId: string) => request<{ status: string }>(`/deployment-batches/${encodeURIComponent(batchId)}`),
  nodeRevisions: (nodeId: string, page = 1, pageSize = 20) => request<Page<Revision>>(`/revisions?nodeId=${encodeURIComponent(nodeId)}&page=${page}&pageSize=${pageSize}`),
  // Creates the node's revision from its business data and publishes it in one
  // step; a refused deploy still leaves the draft and names it in the error.
  publishNode: (nodeId: string, summary: string) => request<NodePublication>(`/nodes/${encodeURIComponent(nodeId)}/publish`, 'POST', { summary }),
  nodePublishPreview: () => request<{ items: NodePublishCandidate[]; unavailable: NodePublishPreviewFailure[] }>('/nodes/publish-preview'),
  deployRevision: (id: number) => request(`/revisions/${id}/deploy`, 'POST'),
};
