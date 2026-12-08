// W.06.01 §4.1 / §6.1：Canvas 组件只挂载引擎、绑定文档、转发事件；不订阅随图变化的 store（W.01-R9）。
import {
  createContext,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type JSX,
  type ReactNode,
} from 'react';
import { useAppStores } from '@/state/hooks';
import { CanvasStoresContext } from '@/state/WorkspaceProvider';
import type { CanvasStores } from '@/state/types';
import { opsFor } from '@/ops/useOps';
import { useNav } from '@/routes/nav';
import { t } from '@/lib/i18n/t';
import { newUlid } from '@/lib/protocol';
import { keys } from '@/shell/keys/registry';
import { themeController } from '@/shell/theme/themeController';
import { CanvasEngine } from './core/engine';
import { createNodeLayer } from './core/render/node';
import { createEdgeLayer } from './core/render/edge';
import { createLodModule } from './core/render/lod';
import type { CanvasKind, EngineCommands, EngineEvents } from './core/types';
import { adaptKeys, adaptTheme } from './adapters';
import { CanvasOverlays } from './CanvasOverlays';

// 两个 Context：登记函数恒定（Canvas 只读它，不因引擎就绪重渲染）；当前引擎给面板用
const EngineContext = createContext<CanvasEngine | null>(null);
const RegisterContext = createContext<((e: CanvasEngine | null) => void) | null>(null);

export function CanvasProvider(p: { children: ReactNode }): JSX.Element {
  const [engine, setEngine] = useState<CanvasEngine | null>(null);
  return (
    <RegisterContext.Provider value={setEngine}>
      <EngineContext.Provider value={engine}>{p.children}</EngineContext.Provider>
    </RegisterContext.Provider>
  );
}

export function useCanvasCommands(): EngineCommands | null {
  return useContext(EngineContext)?.cmd ?? null;
}

export function useCanvasEvent<K extends keyof EngineEvents>(k: K, fn: (p: EngineEvents[K]) => void): void {
  const engine = useContext(EngineContext);
  const fnRef = useRef(fn);
  useLayoutEffect(() => {
    fnRef.current = fn;
  });
  useEffect(() => {
    if (!engine) return undefined;
    return engine.events.on(k, (p) => {
      fnRef.current(p);
    });
  }, [engine, k]);
}

const icon = (): SVGSVGElement => document.createElementNS('http://www.w3.org/2000/svg', 'svg');
const dyn: typeof t.dyn = (...a) => t.dyn(...a);

export type CanvasProps = {
  kind?: CanvasKind; // 缺省 'main'
  stores?: CanvasStores | null; // 缺省取 useCanvasStores() 的同一 Context；null = 不绑定
  className?: string;
};

export function Canvas(p: CanvasProps): JSX.Element {
  const kind: CanvasKind = p.kind ?? 'main';
  // 与 useCanvasStores() 同源；无 Provider 时不抛错，便于回放页、子图库预览显式传入
  const ctxStores = useContext(CanvasStoresContext);
  const stores = p.stores === undefined ? ctxStores : p.stores;
  const register = useContext(RegisterContext);
  const root = useRef<HTMLDivElement>(null);
  const engineRef = useRef<CanvasEngine | null>(null);
  const [engine, setEngine] = useState<CanvasEngine | null>(null);
  const storesRef = useRef(stores);
  const registered = useRef(new Set<string>());
  const app = useAppStores();
  const nav = useNav();
  const navRef = useRef(nav);
  useLayoutEffect(() => {
    storesRef.current = stores;
    navRef.current = nav;
  });

  useEffect(() => {
    const el = root.current;
    if (!el) return undefined;
    const eng = new CanvasEngine(
      el,
      {
        kind,
        ui: app.ui,
        catalog: app.catalog,
        keys: kind === 'main' ? adaptKeys(keys) : null,
        theme: adaptTheme(themeController),
        t: dyn,
        newId: () => newUlid(),
        icon,
      },
      { nodes: createNodeLayer, edges: createEdgeLayer, lod: createLodModule },
    );
    engineRef.current = eng;
    setEngine(eng);
    if (kind === 'main') register?.(eng);
    const offs = [
      eng.events.on('nav.enter', (e) => {
        navRef.current.enterLayer(e.containerId);
      }),
      eng.events.on('nav.leave', (e) => {
        navRef.current.leaveTo(e.to);
      }),
      eng.events.on('node.action', (e) => {
        if (e.act !== 'approve' && e.act !== 'deny') return; // rerun / details 由面板与监控页订阅
        const aid = storesRef.current?.run?.live.stateOf(e.nodeId)?.approvalId;
        if (!aid) return;
        void app.session.actions.resolveApproval(aid, { outcome: e.act });
      }),
    ];
    const reg = registered.current;
    return () => {
      offs.forEach((f) => {
        f();
      });
      if (kind === 'main') register?.(null);
      eng.destroy();
      engineRef.current = null;
      setEngine(null);
      reg.clear();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    const eng = engineRef.current;
    if (!eng) return;
    eng.bind(stores ? { stores, ops: opsFor(stores.graph) } : null);
    if (kind === 'main' && stores) {
      const gid = stores.graph.getState().graphId;
      if (gid && !registered.current.has(gid)) {
        registered.current.add(gid);
        app.workspaces.current()?.onDispose(() => engineRef.current?.dropDoc(gid));
      }
    }
  }, [stores, kind, app, engine]);

  return (
    <>
      <div className={p.className ? `hx-canvas ${p.className}` : 'hx-canvas'} ref={root} />
      {engine ? <CanvasOverlays engine={engine} /> : null}
    </>
  );
}
