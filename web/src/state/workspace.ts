// W.03.05 §4.3、§6.4–§6.7：会话工作区的创建、复用、停用、释放（最多 5 个，只有当前工作区连流）。
import { createStore } from 'zustand/vanilla';
import type { GraphRead, Ulid } from '@/lib/protocol';
import type { CatalogStoreApi } from './catalogStore';
import type { ApiError, OpsHandle, StateDeps, StreamHandle } from './deps';
import {
  routeGraph,
  routeGraphOpen,
  routeGraphResync,
  routeRun,
  routeSession,
  routeSessionResync,
  type RouteTarget,
} from './eventRouter';
import { createGraphStore, type GraphIngest, type GraphStoreApi, type GraphWriter } from './graphStore';
import { createRunStore, type RunControl, type RunStoreApi } from './runStore';
import type { SessionIngest, SessionStoreApi } from './sessionStore';
import type {
  CanvasStores,
  ModelIngestLike,
  ModelStoreLike,
  ReadonlyStore,
  Scope,
  ViewStoreLike,
} from './types';
import type { UiStoreApi } from './uiStore';

export const MAX_WORKSPACES = 5; // W.01-R16
const FLUSH_TIMEOUT_MS = 3000; // §8

export type WorkspaceState = {
  status: 'loading' | 'ready' | 'error';
  error: ApiError | null;
  graphId: Ulid | null;
  scope: Scope;
};
export type SessionWorkspace = {
  readonly sessionId: Ulid;
  readonly state: ReadonlyStore<WorkspaceState>;
  readonly run: RunStoreApi;
  canvas(): CanvasStores | null;
  setLocation(loc: { graphId: Ulid | null; scope: Scope }): Promise<void>;
  onDispose(fn: () => void): () => void;
};
export type WorkspaceManager = {
  activate(sid: Ulid, loc?: { graphId: Ulid | null; scope: Scope }): Promise<SessionWorkspace>;
  current(): SessionWorkspace | null;
  get(sid: Ulid): SessionWorkspace | undefined;
  release(sid: Ulid): void;
  subscribe(fn: (ws: SessionWorkspace | null) => void): () => void;
};

// W.03.02 未注入时的最小 view store（只存内存）
function memView(o: { graphId: Ulid; scope: Scope }): ViewStoreLike {
  const saved = new Map<Scope, { x: number; y: number; k: number }>();
  const s = createStore(() => ({
    graphId: o.graphId,
    scope: o.scope,
    view: { x: 0, y: 0, k: 1 },
    needsFit: true,
    zoomPct: 100,
  }));
  return {
    getState: s.getState,
    subscribe: s.subscribe,
    actions: {
      setView: (view) => {
        s.setState({ view });
      },
      markFitted: (view) => {
        s.setState({ view, needsFit: false, zoomPct: Math.round(view.k * 100) });
      },
      enterScope(scope) {
        const cur = s.getState();
        saved.set(cur.scope, cur.view);
        const v = saved.get(scope);
        s.setState(v ? { scope, view: v, needsFit: false } : { scope, needsFit: true });
      },
      flush: () => undefined,
      dispose: () => undefined,
    },
  };
}

type GraphSlot = {
  graphId: Ulid;
  store: GraphStoreApi;
  writer: GraphWriter;
  ingest: GraphIngest;
  disposeGraph(): void;
  view: ViewStoreLike;
  model: { store: ModelStoreLike; ingest: ModelIngestLike; dispose(): void } | null;
  ops: OpsHandle;
  canvas: CanvasStores;
  offs: (() => void)[];
};
type Ws = SessionWorkspace & {
  slot: GraphSlot | null;
  runCtl: RunControl;
  disposeFns: Set<() => void>;
  handles: { session?: StreamHandle; graph?: StreamHandle };
  lastSeq: number | undefined;
  live: boolean;
  set(p: Partial<WorkspaceState>): void;
  target(): RouteTarget;
};

export function createWorkspaceManager(
  deps: StateDeps,
  app: { ui: UiStoreApi; session: SessionStoreApi; sessionIngest: SessionIngest; catalog: CatalogStoreApi },
): WorkspaceManager {
  const c = deps.client;
  const lru: Ulid[] = []; // 最近使用在末尾
  const map = new Map<Ulid, Ws>();
  const subs = new Set<(ws: SessionWorkspace | null) => void>();
  let cur: Ws | null = null;
  const notify = () => {
    for (const fn of subs) fn(cur);
  };
  const touch = (sid: Ulid) => {
    const i = lru.indexOf(sid);
    if (i >= 0) lru.splice(i, 1);
    lru.push(sid);
  };

  function openGraphStream(ws: Ws) {
    const slot = ws.slot;
    if (!slot) return;
    ws.handles.graph = deps.streams.open(
      { kind: 'graph', id: slot.graphId, branch: 'main' },
      {
        onEvent: (ev) => {
          routeGraph(ws.target(), ev);
        },
        onResync: () => {
          routeGraphResync(ws.target());
        },
        onOpen: (info) => {
          routeGraphOpen(ws.target(), info);
        },
      },
    );
  }
  function closeGraphStream(ws: Ws) {
    ws.handles.graph?.close();
    delete ws.handles.graph;
  }

  async function disposeSlot(slot: GraphSlot) {
    slot.view.actions.flush();
    await Promise.race([
      slot.ops.flush().catch(() => undefined),
      new Promise((r) => setTimeout(r, FLUSH_TIMEOUT_MS)),
    ]);
    for (const off of slot.offs) off();
    slot.ops.dispose();
    slot.model?.dispose();
    slot.view.actions.dispose();
    slot.disposeGraph();
  }

  async function buildSlot(ws: Ws, graphId: Ulid, scope: Scope): Promise<GraphSlot> {
    const g = createGraphStore({
      graphId,
      branch: 'main',
      client: c,
      selfInstance: ws.sessionId,
      ...(deps.now ? { now: deps.now } : {}),
    });
    const view = deps.createView?.({ graphId, scope, persist: true }) ?? memView({ graphId, scope });
    const model =
      deps.createModel?.({ sessionId: ws.sessionId, graphId, branch: 'main', scope, client: c }) ?? null;
    const ops = deps.ops({
      graphId,
      branch: 'main',
      writer: g.writer,
      store: g.store,
      client: c,
      ui: app.ui,
      catalog: app.catalog,
    });
    const offs: (() => void)[] = [];
    let lastV = g.store.getState().serverVersion;
    offs.push(
      g.store.subscribe((st) => {
        if (st.serverVersion > lastV) {
          lastV = st.serverVersion;
          model?.ingest.serverVersion(st.serverVersion);
          ws.runCtl.refreshView();
        }
      }),
    );
    if (model) {
      let lastE = app.session.getState().estop.global;
      offs.push(
        app.session.subscribe((st) => {
          if (st.estop.global !== lastE) {
            lastE = st.estop.global;
            model.ingest.estop(lastE);
          }
        }),
      );
    }
    const slot: GraphSlot = {
      graphId,
      store: g.store,
      writer: g.writer,
      ingest: g.ingest,
      disposeGraph: g.dispose,
      view,
      model,
      ops,
      offs,
      canvas: {
        graph: g.store,
        view,
        run: ws.run,
        model: model?.store ?? null,
        selectionKey: ws.sessionId,
        readonly: false,
      },
    };
    try {
      const r = await c.get<GraphRead>(`/graphs/${graphId}`, { branch: 'main' });
      g.writer.load(r.graph, { registryHash: r.registryHash, diags: r.diags });
      void app.catalog.actions.ensureDefs(r.registryHash).catch(() => undefined);
    } catch (err) {
      g.writer.fail(err as ApiError);
    }
    return slot;
  }

  function make(sid: Ulid, scope: Scope): Ws {
    const st = createStore<WorkspaceState>()(() => ({
      status: 'loading',
      error: null,
      graphId: null,
      scope,
    }));
    const r = createRunStore({
      sessionId: sid,
      graphId: null,
      branch: 'main',
      client: c,
      streams: deps.streams,
      mode: 'live',
      onTerminal: () => {
        app.session.actions.refreshActivity();
      },
      onRouted: (ev) => {
        routeRun(ws.target(), ev);
      },
    });
    const ws: Ws = {
      sessionId: sid,
      state: { getState: st.getState, subscribe: st.subscribe },
      run: r.store,
      runCtl: r.control,
      slot: null,
      disposeFns: new Set(),
      handles: {},
      lastSeq: undefined,
      live: false,
      set: (p) => {
        st.setState(p);
      },
      canvas: () => ws.slot?.canvas ?? null,
      onDispose(fn) {
        ws.disposeFns.add(fn);
        return () => ws.disposeFns.delete(fn);
      },
      target: () => ({
        sessionId: sid,
        session: app.sessionIngest,
        graph: ws.slot?.ingest ?? null,
        ops: ws.slot?.ops ?? null,
        model: ws.slot?.model
          ? {
              ingest: ws.slot.model.ingest,
              refresh: () => void ws.slot?.model?.store.actions.refresh().catch(() => undefined),
              refreshLevel: () => void ws.slot?.model?.store.actions.refreshLevel().catch(() => undefined),
            }
          : null,
        run: ws.runCtl,
        refreshActivity: () => {
          app.session.actions.refreshActivity();
        },
        revalidate: () => {
          const slot = ws.slot;
          if (!slot) return;
          void c
            .get<{ version: number; diags: [] }>(`/graphs/${slot.graphId}/validate`)
            .then((v) => {
              slot.ingest.setDiags(v.version, v.diags);
            })
            .catch(() => undefined);
        },
      }),
      async setLocation(loc) {
        const prev = st.getState();
        if (loc.graphId !== (ws.slot?.graphId ?? null)) {
          const old = ws.slot;
          ws.slot = null;
          if (old) {
            closeGraphStream(ws);
            await disposeSlot(old);
          }
          st.setState({ graphId: loc.graphId, scope: loc.scope });
          if (loc.graphId !== null) {
            ws.slot = await buildSlot(ws, loc.graphId, loc.scope);
            ws.runCtl.setGraph(loc.graphId, 'main');
            if (ws.live) openGraphStream(ws);
            const meta = app.session.getState().list.items.find((x) => x.id === sid);
            if (meta?.activeGraphId !== loc.graphId)
              void c.patch(`/sessions/${sid}`, { activeGraphId: loc.graphId }).catch(() => undefined);
            app.session.actions.saveLastLocation(sid, { graphId: loc.graphId, scope: loc.scope });
          }
          return;
        }
        if (loc.scope !== prev.scope) {
          st.setState({ scope: loc.scope });
          ws.slot?.view.actions.enterScope(loc.scope);
          void ws.slot?.model?.store.actions.refreshLevel(loc.scope).catch(() => undefined);
          if (loc.graphId !== null)
            app.session.actions.saveLastLocation(sid, { graphId: loc.graphId, scope: loc.scope });
        }
      },
    };
    return ws;
  }

  function enable(ws: Ws) {
    ws.live = true;
    app.sessionIngest.setCurrent(ws.sessionId);
    // W.03.07 §6 第 7 条：设为当前后非阻塞刷新完整 Session，错误已捕获
    void app.sessionIngest.refreshSessionMetadata(ws.sessionId).catch(() => undefined);
    const since = ws.lastSeq;
    ws.handles.session = deps.streams.open(
      { kind: 'session', id: ws.sessionId, ...(since !== undefined ? { since } : {}) },
      {
        onEvent: (ev) => {
          routeSession(ws.target(), ev);
        },
        onResync: () => {
          app.sessionIngest.invalidateSessionMetadata(ws.sessionId); // W.03.07：先失效元数据
          routeSessionResync(ws.target(), true);
        },
        onOpen: (info) => {
          if (info.reconnected) {
            app.sessionIngest.invalidateSessionMetadata(ws.sessionId); // W.03.07：先失效元数据
            routeSessionResync(ws.target(), false);
          }
        },
      },
    );
    openGraphStream(ws);
    ws.runCtl.attach();
  }
  function disable(ws: Ws) {
    if (!ws.live) return;
    ws.live = false;
    ws.slot?.view.actions.flush();
    void ws.slot?.ops.flush().catch(() => undefined);
    if (ws.handles.session) {
      ws.lastSeq = ws.handles.session.lastSeq();
      ws.handles.session.close();
      delete ws.handles.session;
    }
    closeGraphStream(ws);
    ws.runCtl.detach();
  }

  function release(sid: Ulid) {
    const ws = map.get(sid);
    if (!ws) return;
    disable(ws);
    map.delete(sid);
    const i = lru.indexOf(sid);
    if (i >= 0) lru.splice(i, 1);
    if (cur === ws) {
      cur = null;
      app.sessionIngest.setCurrent(null);
      notify();
    }
    const slot = ws.slot;
    ws.slot = null;
    const finish = () => {
      ws.runCtl.dispose();
      app.sessionIngest.closeConversation(sid);
      for (const fn of ws.disposeFns) fn();
      ws.disposeFns.clear();
    };
    if (slot) {
      slot.view.actions.flush();
      for (const off of slot.offs) off();
      slot.ops.dispose();
      slot.model?.dispose();
      slot.view.actions.dispose();
      slot.disposeGraph();
    }
    finish();
  }

  async function activate(
    sid: Ulid,
    loc?: { graphId: Ulid | null; scope: Scope },
  ): Promise<SessionWorkspace> {
    if (cur?.sessionId === sid) {
      if (loc) await cur.setLocation(loc);
      return cur;
    }
    if (cur) disable(cur);
    const existing = map.get(sid);
    if (existing) {
      touch(sid);
      cur = existing;
      enable(existing);
      notify(); // 不等连接完成（U.17 §1）
      if (loc) await existing.setLocation(loc);
      return existing;
    }
    const ws = make(sid, loc?.scope ?? 'root');
    map.set(sid, ws);
    touch(sid);
    cur = ws;
    enable(ws); // 先连流再拉消息，事件按 ID 合并
    notify();
    while (lru.length > MAX_WORKSPACES) {
      const oldest = lru[0];
      if (oldest === undefined || oldest === sid) break;
      release(oldest);
    }
    const [sess] = await Promise.allSettled([
      app.sessionIngest.refreshSessionMetadata(sid), // W.03.07：与 enable 共用同 sid 的 worker，不重复 GET
      app.sessionIngest.openConversation(sid),
    ]);
    if (sess.status === 'rejected') {
      const err = sess.reason as ApiError;
      ws.set({ status: 'error', error: err });
      if (err.code === 'not_found') release(sid);
      return ws;
    }
    const graphId = loc?.graphId ?? sess.value.activeGraphId ?? null;
    await ws.setLocation({ graphId, scope: loc?.scope ?? 'root' });
    ws.set({ status: 'ready' });
    return ws;
  }

  return {
    activate,
    current: () => cur,
    get: (sid) => map.get(sid),
    release,
    subscribe(fn) {
      subs.add(fn);
      return () => subs.delete(fn);
    },
  };
}
