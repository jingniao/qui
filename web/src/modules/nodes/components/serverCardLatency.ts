import { onUnmounted, reactive, type ObjectDirective } from 'vue';
import { request } from '../../../app/apiClient';
import { pageMemory } from '../../../app/pageMemory';

interface Point { at: string; medianMs?: number | null; avgMs?: number | null; }
interface CardLatency {
  targets: { id: string; label: string }[];
  series: { targetId: string; points: Point[] }[];
}

export function useServerCardLatency() {
  const results = reactive<Record<string, CardLatency>>({});
  const memory = pageMemory(() => 'server-card-latency', () => ({ ...results }), saved => { Object.assign(results, saved); });
  memory.restore();
  const requested = new Set<string>();
  const observers = new Map<HTMLElement, IntersectionObserver>();
  let disposed = false;
  // A browser opens six connections to the panel. Leave some free, so the page
  // opened by a click does not queue behind one read per card.
  const waiting: string[] = [];
  let reading = 0;
  function load(id: string) {
    if (requested.has(id)) return;
    requested.add(id);
    waiting.push(id);
    void drain();
  }
  async function drain() {
    if (reading >= 3) return;
    reading++;
    for (let id = waiting.shift(); id !== undefined && !disposed; id = waiting.shift()) await read(id);
    reading--;
  }
  async function read(id: string) {
    try {
      const result = await request<CardLatency>(`/nodes/${encodeURIComponent(id)}/latency?hours=1`);
      if (disposed) return;
      results[id] = result;
      memory.confirm();
    } catch { /* A missing endpoint and unavailable samples show the placeholders. */ if (!disposed) delete results[id]; }
  }
  const vVisible: ObjectDirective<HTMLElement, string> = {
    mounted(el, binding) {
      if (typeof IntersectionObserver === 'undefined') { load(binding.value); return; }
      const observer = new IntersectionObserver(entries => {
        if (!entries.some(entry => entry.isIntersecting)) return;
        observer.disconnect(); observers.delete(el);
        load(binding.value);
      });
      observers.set(el, observer); observer.observe(el);
    },
    unmounted(el) { observers.get(el)?.disconnect(); observers.delete(el); }
  };
  function latencyTile(id: string, index: number) {
    const data = results[id], target = data?.targets?.[index];
    const fallback = { label: `测试点 ${index + 1}`, value: '—' };
    if (!target) return fallback;
    const points = data?.series?.find(series => series.targetId === target.id)?.points || [];
    const latest = points.reduce<Point | undefined>((last, point) =>
      !last || Date.parse(point.at) > Date.parse(last.at) ? point : last, undefined);
    // A null median is a measured gap; only use avgMs when medianMs is absent.
    const ms = latest?.medianMs !== undefined ? latest.medianMs : latest?.avgMs;
    return { label: target.label || fallback.label,
      value: typeof ms === 'number' && Number.isFinite(ms) && ms >= 0 ? `${Math.round(ms)} ms` : '—' };
  }
  function latencyStatus(id: string) {
    return [0, 1, 2].some(index => latencyTile(id, index).value !== '—') ? '' : '未配置';
  }
  onUnmounted(() => { disposed = true; observers.forEach(observer => observer.disconnect()); observers.clear(); });
  return { vVisible, latencyTile, latencyStatus };
}
