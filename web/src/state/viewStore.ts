// W.03.02 view store：按层记住画布视图，写 localStorage，给 React 防抖后的缩放百分比
import { createStore } from 'zustand/vanilla';
import type { Ulid } from '@/lib/protocol';
import type { ReadonlyStore, Scope } from './types';

export type View = { x: number; y: number; k: number }; // 屏幕坐标 = 世界坐标 × k + (x, y)
export const ZOOM_MIN = 0.2;
export const ZOOM_MAX = 2.5; // U.10.01-R5

export type ViewState = {
  graphId: Ulid;
  scope: Scope;
  view: View;
  needsFit: boolean;
  zoomPct: number;
};
export type ViewActions = {
  setView(v: View): void;
  markFitted(v: View): void;
  enterScope(scope: Scope): void;
  flush(): void;
  dispose(): void;
};
export type ViewStoreApi = ReadonlyStore<ViewState> & { actions: ViewActions };

const PREFIX = 'hx:view:';
const MAX_KEYS = 300; // §5.1
const DROP_KEYS = 50;
const POS_LIMIT = 1e7; // §6.1
const WRITE_DELAY = 500; // §6.3
const ZOOM_DELAY = 150; // §6.2、U.17-R10

function validView(v: unknown): View | null {
  if (typeof v !== 'object' || v === null) return null;
  const r = v as Record<string, unknown>;
  const { x, y, k } = r;
  if (typeof x !== 'number' || typeof y !== 'number' || typeof k !== 'number') return null;
  if (!Number.isFinite(x) || !Number.isFinite(y) || !Number.isFinite(k)) return null;
  if (Math.abs(x) > POS_LIMIT || Math.abs(y) > POS_LIMIT) return null;
  if (k < ZOOM_MIN || k > ZOOM_MAX) return null;
  return { x, y, k };
}

function defaultStorage(): Storage | undefined {
  try {
    return typeof window !== 'undefined' ? window.localStorage : undefined;
  } catch {
    return undefined;
  }
}

export function createViewStore(o: {
  graphId: Ulid;
  scope: Scope;
  persist: boolean;
  storage?: Storage;
  now?: () => number;
}): ViewStoreApi {
  const storage = o.persist ? (o.storage ?? defaultStorage()) : undefined;
  const now = o.now ?? (() => Date.now());
  const mem = new Map<Scope, View>(); // §5.2：不进 zustand 状态
  let writeBroken = false;
  let pending = false;
  let disposed = false;
  let writeTimer: ReturnType<typeof setTimeout> | null = null;
  let zoomTimer: ReturnType<typeof setTimeout> | null = null;

  const keyOf = (scope: Scope): string => `${PREFIX}${String(o.graphId)}:${String(scope)}`;

  function readDisk(scope: Scope): View | null {
    if (!storage) return null;
    try {
      const raw = storage.getItem(keyOf(scope));
      if (raw === null) return null;
      return validView(JSON.parse(raw) as unknown);
    } catch {
      return null;
    }
  }

  function recall(scope: Scope): View | null {
    return mem.get(scope) ?? readDisk(scope);
  }

  function prune(): void {
    if (!storage) return;
    const items: { key: string; t: number }[] = [];
    for (let i = 0; i < storage.length; i++) {
      const key = storage.key(i);
      if (key === null || !key.startsWith(PREFIX)) continue;
      let t = 0;
      try {
        const v = JSON.parse(storage.getItem(key) ?? 'null') as { t?: unknown } | null;
        if (v && typeof v.t === 'number' && Number.isFinite(v.t)) t = v.t;
      } catch {
        t = 0;
      }
      items.push({ key, t });
    }
    if (items.length <= MAX_KEYS) return;
    items.sort((a, b) => a.t - b.t);
    for (const it of items.slice(0, DROP_KEYS)) storage.removeItem(it.key);
  }

  function writeNow(): void {
    pending = false;
    if (writeTimer !== null) {
      clearTimeout(writeTimer);
      writeTimer = null;
    }
    if (!storage || writeBroken) return;
    const { scope, view } = store.getState();
    const key = keyOf(scope);
    try {
      const isNew = storage.getItem(key) === null;
      storage.setItem(key, JSON.stringify({ x: view.x, y: view.y, k: view.k, t: now() }));
      if (isNew) prune();
    } catch {
      writeBroken = true; // §6.3：本次会话不再写盘，只用内存
    }
  }

  function scheduleWrite(): void {
    if (!storage || writeBroken) return;
    pending = true;
    if (writeTimer !== null) clearTimeout(writeTimer);
    writeTimer = setTimeout(writeNow, WRITE_DELAY);
  }

  function scheduleZoom(k: number): void {
    const pct = Math.round(k * 100);
    if (zoomTimer !== null) {
      clearTimeout(zoomTimer);
      zoomTimer = null;
    }
    if (pct === store.getState().zoomPct) return;
    zoomTimer = setTimeout(() => {
      zoomTimer = null;
      const next = Math.round(store.getState().view.k * 100);
      if (next !== store.getState().zoomPct) store.setState({ zoomPct: next });
    }, ZOOM_DELAY);
  }

  function apply(v: View): boolean {
    if (disposed) return false;
    if (!Number.isFinite(v.x) || !Number.isFinite(v.y) || !Number.isFinite(v.k)) {
      if (import.meta.env.DEV) console.error('viewStore: non-finite view ignored', v);
      return false;
    }
    const view: View = { x: v.x, y: v.y, k: Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, v.k)) };
    mem.set(store.getState().scope, view);
    store.setState({ view });
    scheduleWrite();
    scheduleZoom(view.k);
    return true;
  }

  const initial = recall(o.scope);
  const startView: View = initial ?? { x: 0, y: 0, k: 1 };
  const store = createStore<ViewState>(() => ({
    graphId: o.graphId,
    scope: o.scope,
    view: startView,
    needsFit: initial === null,
    zoomPct: Math.round(startView.k * 100),
  }));

  function flush(): void {
    if (pending) writeNow();
  }

  const onVisibility = (): void => {
    if (typeof document !== 'undefined' && document.visibilityState === 'hidden') flush();
  };
  const onPageHide = (): void => {
    flush();
  };
  if (storage && typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', onVisibility);
  }
  if (storage && typeof window !== 'undefined') {
    window.addEventListener('pagehide', onPageHide);
  }

  const actions: ViewActions = {
    setView(v) {
      apply(v);
    },
    markFitted(v) {
      if (apply(v)) store.setState({ needsFit: false });
    },
    enterScope(scope) {
      if (disposed) return;
      const cur = store.getState();
      if (scope === cur.scope) return;
      mem.set(cur.scope, cur.view);
      writeNow(); // §6.2：离开的那一层立即写盘
      const r = recall(scope);
      if (r) {
        store.setState({ scope, view: r, needsFit: false, zoomPct: Math.round(r.k * 100) });
      } else {
        store.setState({ scope, needsFit: true });
      }
    },
    flush() {
      if (!disposed) flush();
    },
    dispose() {
      if (disposed) return;
      flush();
      disposed = true;
      if (writeTimer !== null) clearTimeout(writeTimer);
      if (zoomTimer !== null) clearTimeout(zoomTimer);
      writeTimer = null;
      zoomTimer = null;
      if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', onVisibility);
      if (typeof window !== 'undefined') window.removeEventListener('pagehide', onPageHide);
    },
  };

  return { getState: store.getState, subscribe: store.subscribe, actions };
}
