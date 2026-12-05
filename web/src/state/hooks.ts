// W.03 §4.2：组件只能通过这些 hook 订阅，必须带选择器（G.06.02-R3）。不提供 useViewStore（G.06.02-R1、R4）。
import { useContext, useMemo, useRef } from 'react';
import { useStore } from 'zustand';
import type { CatalogState } from './catalogStore';
import type { GraphState } from './graphStore';
import type { HubState } from './hubStore';
import type { RunState } from './runStore';
import type { SessionState } from './sessionStore';
import type { AppStores, CanvasStores, ModelStoreLike, ReadonlyStore } from './types';
import type { UiState } from './uiStore';
import { AppStoresContext, CanvasStoresContext } from './WorkspaceProvider';

type Eq<T> = (a: T, b: T) => boolean;
export type ModelState = ReturnType<ModelStoreLike['getState']>;

const EMPTY = {
  getState: () => null,
  subscribe: () => () => undefined,
} as unknown as ReadonlyStore<null>;

// eq：选择结果与上一次相等时返回上一次的引用，避免重渲染
function useSel<S, T>(api: ReadonlyStore<S>, sel: (s: S) => T, eq?: Eq<T>): T {
  const prev = useRef<{ v: T } | null>(null);
  return useStore(api as never, (s: S) => {
    const next = sel(s);
    if (eq && prev.current && eq(prev.current.v, next)) return prev.current.v;
    prev.current = { v: next };
    return next;
  });
}

export function useAppStores(): AppStores {
  const s = useContext(AppStoresContext);
  if (!s) throw new Error('Missing AppStoresProvider');
  return s;
}
export function useCanvasStores(): CanvasStores {
  const s = useContext(CanvasStoresContext);
  if (!s) throw new Error('Missing canvas stores (WorkspaceProvider or CanvasStoresProvider)');
  return s;
}

export function useUiStore<T>(sel: (s: UiState) => T, eq?: Eq<T>): T {
  return useSel(useAppStores().ui, sel, eq);
}
export function useSessionStore<T>(sel: (s: SessionState) => T, eq?: Eq<T>): T {
  return useSel(useAppStores().session, sel, eq);
}
export function useCatalogStore<T>(sel: (s: CatalogState) => T, eq?: Eq<T>): T {
  return useSel(useAppStores().catalog, sel, eq);
}
export function useHubStore<T>(sel: (s: HubState) => T, eq?: Eq<T>): T {
  return useSel(useAppStores().hub, sel, eq);
}
export function useGraphStore<T>(sel: (s: GraphState) => T, eq?: Eq<T>): T {
  return useSel(useCanvasStores().graph, sel, eq);
}
export function useRunStore<T>(sel: (s: RunState | null) => T, eq?: Eq<T>): T {
  const run = useCanvasStores().run;
  return useSel((run ?? EMPTY) as ReadonlyStore<RunState | null>, sel, eq);
}
export function useModelStore<T>(sel: (s: ModelState | null) => T, eq?: Eq<T>): T {
  const m = useCanvasStores().model;
  return useSel((m ?? EMPTY) as ReadonlyStore<ModelState | null>, sel, eq);
}
export function useZoomPercent(): number {
  return useSel(useCanvasStores().view, (s) => s.zoomPct);
}

export type AppActions = {
  ui: AppStores['ui']['actions'];
  session: AppStores['session']['actions'];
  catalog: AppStores['catalog']['actions'];
  hub: AppStores['hub']['actions'];
};
export function useAppActions(): AppActions {
  const s = useAppStores();
  return useMemo(
    () => ({ ui: s.ui.actions, session: s.session.actions, catalog: s.catalog.actions, hub: s.hub.actions }),
    [s],
  );
}
