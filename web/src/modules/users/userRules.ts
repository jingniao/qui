import type { ProxyUser, UserInput } from './api';

export const GiB = 1073741824;
const day = 86400000;

export interface UserNotice { text: string; tone: 'danger' | 'warning' | 'muted' }

// What someone has to act on. Undefined while the account works normally.
export function userNotice(user: ProxyUser, now = Date.now()): UserNotice | undefined {
  if (user.status !== 'active') return { text: '已禁用', tone: 'muted' };
  // Same precedence as the backend's inactivity reason: quota before expiry.
  if (user.trafficLimit > 0 && user.usedTraffic >= user.trafficLimit) return { text: '额度已用完', tone: 'danger' };
  if (user.expiresAt) {
    const left = Date.parse(user.expiresAt) - now, days = Math.floor(Math.abs(left) / day);
    if (left <= 0) return { text: days ? `已到期 ${days} 天` : '已到期', tone: 'danger' };
    if (left <= 7 * day) return { text: days ? `剩 ${days} 天到期` : '不到 1 天到期', tone: 'warning' };
  }
  const used = quotaPercent(user);
  return used >= 90 ? { text: `额度用了 ${Math.floor(used)}%`, tone: 'warning' } : undefined;
}

export function quotaPercent(user: ProxyUser) {
  return user.trafficLimit > 0 ? Math.min(100, (user.usedTraffic / user.trafficLimit) * 100) : 0;
}

// The panel saves a user as a whole, so one change is sent with everything else unchanged.
export function userInput(user: ProxyUser, change: Partial<UserInput>): UserInput {
  const cycle = change.trafficResetCycle ?? user.trafficResetCycle;
  return {
    username: user.username,
    displayName: user.displayName,
    status: user.status,
    expiresAt: user.expiresAt,
    trafficLimit: user.trafficLimit,
    deviceLimit: user.deviceLimit,
    nodeGroupIds: [...user.nodeGroupIds],
    remark: user.remark,
    // A new cycle starts from a new anchor.
    trafficResetAnchor: cycle === user.trafficResetCycle ? user.trafficResetAnchor : '',
    ...change,
    trafficResetCycle: cycle
  };
}

// Calendar months on a "YYYY-MM-DDTHH:mm" value; 31 January plus one month is the last day of February.
export function addMonths(local: string, months: number): string {
  const [date, time] = local.split('T'), [year, month, dayOfMonth] = date.split('-').map(Number);
  const last = new Date(Date.UTC(year, month + months, 0));
  return `${last.toISOString().slice(0, 8)}${String(Math.min(dayOfMonth, last.getUTCDate())).padStart(2, '0')}T${time}`;
}
