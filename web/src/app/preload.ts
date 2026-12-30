// Respect data saver and constrained mobile links for speculative imports.
export function allowPreload() {
  const connection = (navigator as Navigator & { connection?: { saveData?: boolean; effectiveType?: string } }).connection;
  return !connection?.saveData && !['slow-2g', '2g'].includes(connection?.effectiveType ?? '');
}

// Prepare one page at a time, and only while no data request is waiting,
// so that opening a page later needs neither code nor data from the server. Returns a stop function.
export function preloadWhenIdle(loads: (() => Promise<unknown>)[], busy: () => boolean) {
  let stopped = false, timer: ReturnType<typeof setTimeout> | undefined;
  const next = async () => {
    if (stopped || !loads.length) return;
    if (!busy() && !document.hidden) {
      try { await loads.shift()!(); }
      catch (error) { console.warn('页面预加载失败', error); }
    }
    if (!stopped) timer = setTimeout(next, 50);
  };
  timer = setTimeout(next, 500);
  return () => { stopped = true; clearTimeout(timer); };
}
