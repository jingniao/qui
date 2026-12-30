import { requestScope } from '../../app/apiClient';
import type { NodeView } from './api';

// The last inventory this session displayed. Pages show it at once and replace
// it with their own read; it never stands in for a read that failed.
export interface InventorySnapshot {
  nodes: NodeView[];
  // Absent when another page, not the server list, displayed the nodes.
  order?: { ids: string[]; revision: number };
  // Clock the nodes were displayed with, so their status does not age unread.
  at: number;
}
const inventoryLifetime = 5 * 60 * 1000;
// Detail pages use a running clock, so only a just-displayed node qualifies.
const nodeLifetime = 10 * 1000;
let snapshot: InventorySnapshot | undefined, scope = requestScope();

function current() {
  if (scope !== requestScope()) { snapshot = undefined; scope = requestScope(); }
  return snapshot;
}
export function rememberInventory(value: InventorySnapshot) { current(); snapshot = value; }
export function forgetInventory() { snapshot = undefined; }
// Keep the saved order of the list when a page without one was left last.
export function rememberNodes(nodes: NodeView[], at: number) { rememberInventory({ nodes, order: current()?.order, at }); }
export function recallInventory(): Required<InventorySnapshot> | undefined {
  const value = current();
  return value?.order && Date.now() - value.at < inventoryLifetime ? { ...value, order: value.order } : undefined;
}
export function recallNode(id: string): NodeView | undefined {
  const value = current();
  return value && Date.now() - value.at < nodeLifetime ? value.nodes.find(node => node.id === id) : undefined;
}
// Keep a renamed or changed server current for the way back to the list.
export function updateRemembered(node: NodeView) {
  const value = current();
  if (value) value.nodes = value.nodes.map(item => item.id === node.id ? node : item);
}
