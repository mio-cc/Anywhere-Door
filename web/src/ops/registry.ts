// W.05 §4.2、§6.11：graph store → OpsApi 的登记；后台队列（按 图 ID + 分支）；beforeunload。
import type { GraphStoreApi } from '@/state/graphStore';
import type { Entry } from './queue';
import type { OpsApi } from './types';

const byStore = new WeakMap<GraphStoreApi, OpsApi>();
const background = new Map<string, Entry[]>();
const live = new Map<string, () => number>(); // 键 → 当前未确认条数
export const BACKGROUND_MAX = 200;

export const bgKey = (graphId: string, branch: string): string => `${graphId}#${branch}`;

export function register(store: GraphStoreApi, api: OpsApi): void {
  byStore.set(store, api);
}
export function unregister(store: GraphStoreApi): void {
  byStore.delete(store);
}
export function lookup(store: GraphStoreApi): OpsApi | null {
  return byStore.get(store) ?? null;
}

// dispose 时把剩下的条目交给后台；超过上限时最旧的以 rejected 结束（§9）
export function park(key: string, rest: readonly Entry[], onOverflow: (e: Entry) => void): void {
  const list = [...(background.get(key) ?? []), ...rest];
  while (list.length > BACKGROUND_MAX) {
    const old = list.shift();
    if (old !== undefined) onOverflow(old);
  }
  if (list.length > 0) background.set(key, list);
  else background.delete(key);
  syncUnload();
}
// 再次为同一张图建队列时接回
export function reclaim(key: string): Entry[] {
  const list = background.get(key) ?? [];
  background.delete(key);
  syncUnload();
  return list;
}
export function track(key: string, pending: (() => number) | null): void {
  if (pending === null) live.delete(key);
  else live.set(key, pending);
  syncUnload();
}

const onUnload = (ev: BeforeUnloadEvent): void => {
  ev.preventDefault();
};
let armed = false;
export function hasUnsaved(): boolean {
  for (const l of background.values()) if (l.length > 0) return true;
  for (const f of live.values()) if (f() > 0) return true;
  return false;
}
export function syncUnload(): void {
  if (typeof window === 'undefined') return;
  const want = hasUnsaved();
  if (want && !armed) window.addEventListener('beforeunload', onUnload);
  if (!want && armed) window.removeEventListener('beforeunload', onUnload);
  armed = want;
}
export function unloadArmed(): boolean {
  return armed;
}
