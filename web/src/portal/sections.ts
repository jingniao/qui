import { allowPreload } from '../app/preload';

export const sections = {
  overview: () => import('./PortalOverview.vue'),
  subscription: () => import('./PortalSubscription.vue'),
  routing: () => import('./PortalRouting.vue'),
  nodes: () => import('./PortalNodes.vue'),
  traffic: () => import('./PortalTraffic.vue'),
  account: () => import('./PortalAccount.vue'),
};

export function warmSection(id: string, speculative = false) {
  if (speculative && !allowPreload()) return;
  const load = sections[id as keyof typeof sections];
  if (load) void load().catch(error => console.warn('门户页面预加载失败', error));
}
