// What switching the Reality "防偷流量" guard does on one server. The switch is
// always shown (Owner rule, 2026-11-29): a missing Nginx core is installed after
// a confirmation, an Agent that cannot install it is told to upgrade first.
export type SniGuardAction = 'set' | 'confirm-install' | 'upgrade-agent';

export function sniGuardAction(on: boolean, server: { installed: boolean; supported: boolean; installing: boolean }): SniGuardAction {
  if (!on || server.installed || server.installing) return 'set';
  return server.supported ? 'confirm-install' : 'upgrade-agent';
}
