import { getCurrentScope, onScopeDispose } from 'vue';
import { changeCount, requestScope } from './apiClient';
import { readClock } from './instantLoad';

// What a page displayed when it was left, so that coming back shows it at once
// while the page reads again. Any change made in this session and any change of
// account drops it, and it never replaces the message of a failed read.
const lifetime = 5 * 60 * 1000, limit = 60;
const entries = new Map<string, { value: unknown; at: number }>();
let scope = requestScope(), changes = changeCount();

function current() {
  if (scope !== requestScope() || changes !== changeCount()) {
    entries.clear();
    scope = requestScope(); changes = changeCount();
  }
  return entries;
}

export function pageMemory<T>(key: () => string, read: () => T, show: (value: T) => void) {
  const owner = requestScope();
  let confirmed = -1, at = 0;
  const memory = {
    // When the displayed data was read; pages that judge heartbeats use it as their clock.
    get at() { return at; },
    restore(): boolean {
      const entry = current().get(key());
      if (!entry || Date.now() - entry.at > lifetime) return false;
      show(entry.value as T);
      confirmed = changeCount(); at = entry.at;
      return true;
    },
    // Nothing worth keeping is displayed any more.
    release() { confirmed = -1; },
    // The page has just shown a successful read.
    confirm() { confirmed = changeCount(); at = readClock(); },
    save() {
      // Data read before the latest change may be outdated.
      if (confirmed !== changeCount() || owner !== requestScope()) return;
      const saved = current();
      saved.delete(key());
      saved.set(key(), { value: read(), at });
      if (saved.size > limit) saved.delete(saved.keys().next().value!);
    },
    forget() { confirmed = -1; current().delete(key()); }
  };
  if (getCurrentScope()) onScopeDispose(memory.save);
  return memory;
}
