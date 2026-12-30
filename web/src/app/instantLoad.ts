import { getCurrentScope, onScopeDispose } from 'vue';
import { changeCount, invalidatesRead, request, requestScope, useReadStore } from './apiClient';
import { authState } from './auth';

// A page opens with the answers this session already has, then reads them again
// and shows what changed. Any write and any change of account drops all answers.
const lifetime = 5 * 60 * 1000, limit = 200;
// Sessions, running jobs and statistics are never shown late.
const excluded = /^\/(auth\/|events|notifications|operation-jobs|dashboard\/statistics|statistics\/)/;
const answers = new Map<string, { text: string; at: number }>();
let scope = requestScope(), changes = changeCount();
function current() {
  if (scope !== requestScope() || changes !== changeCount()) {
    answers.clear();
    scope = requestScope(); changes = changeCount();
  }
  return answers;
}

interface Opening { since: number; served: Map<string, string>; asked: Set<string>; oldest: number }
const openings = new Set<Opening>();

useReadStore({
  recall(path) {
    if (!openings.size || excluded.test(path)) return undefined;
    for (const opening of openings) opening.asked.add(path);
    const answer = current().get(path);
    // The strictest opening decides, so that a second pass never repeats an old answer.
    if (!answer || [...openings].some(opening => answer.at < opening.since)) return undefined;
    for (const opening of openings) { opening.served.set(path, answer.text); opening.oldest = Math.min(opening.oldest, answer.at); }
    return { value: JSON.parse(answer.text) };
  },
  keep(path, value) {
    if (value === undefined || excluded.test(path)) return;
    const kept = current();
    kept.delete(path);
    kept.set(path, { text: JSON.stringify(value), at: Date.now() });
    if (kept.size > limit) kept.delete(kept.keys().next().value!);
  },
  drop(path) { answers.delete(path); }
});

// When the data being shown was read. Heartbeats are judged by this clock.
export function readClock() {
  return Math.min(Date.now(), ...[...openings].map(opening => opening.oldest));
}

async function pass(load: () => unknown, since: number) {
  const opening: Opening = { since, served: new Map(), asked: new Set(), oldest: Infinity };
  openings.add(opening);
  try {
    await load();
    // Reads a page starts on its own once it has its data belong to the opening too.
    await new Promise(resolve => setTimeout(resolve));
  } finally { openings.delete(opening); }
  return opening;
}

// Resolves when the page has its first data. `editing` keeps input that was
// entered before the second read arrived.
export async function instantLoad(load: () => unknown, editing?: () => boolean) {
  let disposed = false;
  if (getCurrentScope()) onScopeDispose(() => { disposed = true; });
  const started = Date.now(), page = pageKey(address());
  const first = await pass(load, started - lifetime);
  learn(page, first.asked);
  if (first.served.size && !disposed) void renew(load, first, started, () => disposed || !!editing?.());
}
async function renew(load: () => unknown, first: Opening, started: number, skip: () => boolean) {
  const reads = await Promise.allSettled([...first.served.keys()].map(path => readAfter(path, started)));
  if (skip()) return;
  // The page repeats a failed read itself and reports it like any other.
  if (reads.some(read => read.status === 'rejected')) { await load(); return; }
  const kept = current();
  if ([...first.served].some(([path, text]) => kept.get(path)?.text !== text)) await pass(load, started);
}
async function readAfter(path: string, time: number) {
  if ((current().get(path)?.at ?? 0) < time) await request(path, 'GET', undefined, { fresh: true });
}

// What each page asked for when it was last opened in this browser: request
// addresses only, never answers. It lets them be read before the page is opened.
const longId = /^[\w-]{16,}$/;
const learnedName = () => `qui_page_reads_${authState.currentUser?.role ?? ''}`;
const address = () => location.pathname + location.search;
/** The record an address opens, in its path or its query. */
export function pageId(path: string) { return path.split(/[/?&=]/).find(part => longId.test(part)); }
function pageKey(path: string) { const id = pageId(path); return id ? path.replace(id, ':id') : path.split('?')[0]; }
function learned(): Record<string, string[]> { return JSON.parse(localStorage.getItem(learnedName()) || '{}'); }
let visit = '', visited = new Set<string>();
function learn(page: string, asked: Set<string>) {
  const id = pageId(address());
  if (pageKey(address()) !== page || !asked.size) return;
  // The panels of one visit add to one list; the next visit starts it again.
  const current = `${history.state?.position} ${location.pathname} ${id ?? ''}`;
  if (visit !== current) { visit = current; visited = new Set(); }
  for (const path of asked) visited.add(id ? path.split(id).join(':id') : path);
  localStorage.setItem(learnedName(), JSON.stringify({ ...learned(), [page]: [...visited].slice(0, 40) }));
}

// Read what a page will ask for, unless that was just done.
export async function warmReads(pagePath: string, maxAge = lifetime) {
  const id = pageId(pagePath);
  const paths = (learned()[pageKey(pagePath)] ?? []).map(path => id ? path.split(':id').join(id) : path);
  await Promise.all(paths.map(path => readAfter(path, Date.now() - maxAge).catch(error => {
    // Opening the page repeats the read and shows the failure there.
    if (!invalidatesRead(error)) console.warn('页面数据预读失败', error);
  })));
}
