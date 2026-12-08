import type { NodeView } from '../nodes/api';

export function confirmedRevision(node: NodeView): number {
  return node.heartbeat?.successful_revision || node.heartbeat?.current_revision || 0;
}

// A server that never confirmed a configuration gets its baseline from the
// panel before an upgrade (the baseline_upgrade operation job).
export function needsBaseline(node: NodeView): boolean { return confirmedRevision(node) === 0; }
