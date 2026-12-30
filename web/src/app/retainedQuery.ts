import { reactive, type Ref } from 'vue';
import { invalidatesRead } from './apiClient';
import { pageMemory } from './pageMemory';

// A deletion may finish after navigation. Only adjust the visible query if it
// still contains that row, then read the last remaining page if necessary.
export function removePageItem<T extends { id: string }>(rows: Ref<T[]>, total: Ref<number>, page: Ref<number>, id: string, pageSize: number) {
  const index = rows.value.findIndex(row => row.id === id);
  if (index < 0) return;
  rows.value.splice(index, 1);
  total.value--;
  page.value = Math.min(page.value, Math.max(1, Math.ceil(total.value / pageSize)));
}

// The caller owns its request generation. Only the latest read confirms or
// rejects the result. A different query immediately releases the previous rows.
// With `remembered`, a query shown earlier reappears until its new read arrives.
export function retainedQuery<T = undefined>(clearRows: () => void, remembered?: { name: string; read: () => T; show: (value: T) => void }) {
  let key = '', ready = false, restoring = false;
  const memory = remembered && pageMemory(() => remembered.name + key, remembered.read, remembered.show);
  const state = reactive({
    get ready() { return ready; },
    set ready(value: boolean) { ready = value; if (value && !restoring) memory?.confirm(); },
    begin(...parts: unknown[]) {
      const next = JSON.stringify(parts);
      if (key === next) return;
      if (state.ready) memory?.save();
      memory?.release();
      key = next;
      state.ready = false;
      clearRows();
      if (memory?.restore()) { restoring = true; state.ready = true; restoring = false; }
    },
    reject(error: unknown) {
      if (invalidatesRead(error)) { state.ready = false; memory?.forget(); clearRows(); }
    }
  });
  return state;
}
