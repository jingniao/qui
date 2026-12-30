// Protocol identity colors live in tailwind.config.js; all badges use this map.
// New protocols receive an explicit assignment. Reserved colors stay unassigned.
export const PROTOCOL_BADGE_CLASSES: Readonly<Record<string, string>> = {
  vless: 'text-protocol-vless',
  vmess: 'text-protocol-vmess',
  trojan: 'text-protocol-trojan',
  shadowsocks: 'text-protocol-shadowsocks',
  wireguard: 'text-protocol-wireguard',
  socks5: 'text-protocol-socks5',
  http: 'text-protocol-http',
  hysteria2: 'text-protocol-hysteria2',
  tuic: 'text-protocol-tuic',
  forward: 'text-protocol-forward',
  direct: 'text-protocol-direct',
  block: 'text-protocol-block'
};

export const PROTOCOL_COLOR_ALIASES: Readonly<Record<string, string>> = {
  ss: 'shadowsocks',
  hy2: 'hysteria2',
  socks: 'socks5',
  'http connect': 'http',
  blackhole: 'block'
};

// Reserved colour slots not yet assigned to a protocol (docs/design-system.md §2.4):
// coral, mint, steel, ochre. Assign one only when a new protocol is registered.
