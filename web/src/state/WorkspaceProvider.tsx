// W.03 §4.2、W.03.05 §6.8：应用级与画布级 store 的 React 出口。Context 值在工作区不变期间保持同一引用（G.06.01-R5）。
import { createContext, useEffect, useState, type JSX, type ReactNode } from 'react';
import type { AppStores, CanvasStores } from './types';

export const AppStoresContext = createContext<AppStores | null>(null);
export const CanvasStoresContext = createContext<CanvasStores | null>(null);

export function AppStoresProvider(p: { stores: AppStores; children: ReactNode }): JSX.Element {
  return <AppStoresContext.Provider value={p.stores}>{p.children}</AppStoresContext.Provider>;
}

export function CanvasStoresProvider(p: { stores: CanvasStores; children: ReactNode }): JSX.Element {
  return <CanvasStoresContext.Provider value={p.stores}>{p.children}</CanvasStoresContext.Provider>;
}

function WorkspaceInner(p: { stores: AppStores; children: ReactNode }): JSX.Element {
  const ws = p.stores.workspaces;
  const [canvas, setCanvas] = useState<CanvasStores | null>(() => ws.current()?.canvas() ?? null);
  useEffect(() => {
    let offState: (() => void) | null = null;
    const bind = (cur: ReturnType<typeof ws.current>) => {
      offState?.();
      offState = null;
      setCanvas(cur?.canvas() ?? null);
      if (cur)
        offState = cur.state.subscribe(() => {
          setCanvas(cur.canvas());
        });
    };
    bind(ws.current());
    const off = ws.subscribe(bind);
    return () => {
      off();
      offState?.();
    };
  }, [ws]);
  return <CanvasStoresContext.Provider value={canvas}>{p.children}</CanvasStoresContext.Provider>;
}

export function WorkspaceProvider(p: { children: ReactNode }): JSX.Element {
  return (
    <AppStoresContext.Consumer>
      {(stores) => {
        if (!stores) throw new Error('WorkspaceProvider must be rendered inside AppStoresProvider');
        return <WorkspaceInner stores={stores}>{p.children}</WorkspaceInner>;
      }}
    </AppStoresContext.Consumer>
  );
}
