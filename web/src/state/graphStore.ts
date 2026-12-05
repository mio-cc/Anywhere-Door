// W.03.01 §4.2、§6.2：图 store。图数据只由 W.05 经 writer 写；其余由事件路由经 ingest 写。
import { createStore, type Mutate, type StoreApi } from 'zustand/vanilla';
import { subscribeWithSelector } from 'zustand/middleware';
import type { Actor, BranchMeta, Diag, Graph, OpRecord, Resolution, Ulid } from '@/lib/protocol';
import type { ApiError, RestClient } from './deps';
import { fromDoc, type GraphModel } from './graphModel';
import type { Scope } from './types';

export type GraphChange = {
  seq: number;
  source: 'load' | 'local' | 'remote' | 'rollback';
  full: boolean;
  nodes: ReadonlySet<Ulid>;
  edges: ReadonlySet<Ulid>;
  notes: ReadonlySet<Ulid>;
  scopes: ReadonlySet<Scope>;
  actor?: Actor;
  groupId?: Ulid;
  opIds?: readonly Ulid[];
};
export type Presence = {
  actor: Actor;
  editing: readonly Ulid[];
  scope: Scope;
  cursor?: { x: number; y: number };
  at: number;
};
export type SyncState = { pending: number; state: 'idle' | 'saving' | 'conflict' | 'offline' };
export type GraphState = {
  status: 'loading' | 'ready' | 'error';
  error: ApiError | null;
  graphId: Ulid;
  branch: string;
  model: GraphModel | null;
  serverVersion: number;
  registryHash: string;
  diags: { version: number; items: readonly Diag[] };
  presence: ReadonlyMap<string, Presence>;
  branches: readonly BranchMeta[];
  sync: SyncState;
  change: GraphChange;
  history: {
    items: readonly OpRecord[];
    nextCursor?: string;
    status: 'idle' | 'loading' | 'ready' | 'error';
    stale: boolean;
  };
};
export type GraphActions = {
  loadHistory(opts?: { refresh?: boolean }): Promise<void>;
  loadBranches(): Promise<void>;
  rebaseBranch(name: string): Promise<void>;
  mergePreview(name: string): Promise<Readonly<Record<string, unknown>>>;
  mergeBranch(name: string, resolutions: readonly Resolution[]): Promise<void>;
  deleteBranch(name: string): Promise<void>;
  promptPreview(nodeId: Ulid): Promise<Readonly<Record<string, unknown>>>;
};
type SelectorStore = Mutate<StoreApi<GraphState>, [['zustand/subscribeWithSelector', never]]>;
// §6.3：引擎用 subscribe(selector, listener, opts) 订阅
export type GraphStoreApi = Pick<SelectorStore, 'getState' | 'subscribe'> & { actions: GraphActions };

export type GraphWriter = {
  load(doc: Graph, meta: { registryHash: string; diags: readonly Diag[] }): void;
  commit(next: GraphModel, change: Omit<GraphChange, 'seq'>): void;
  confirm(version: number): void;
  setSync(s: SyncState): void;
  fail(err: ApiError): void;
};
export type GraphIngest = {
  setDiags(version: number, items: readonly Diag[]): void;
  setPresence(
    actor: Actor,
    data: { editing: readonly Ulid[]; scope?: Scope; cursor?: { x: number; y: number } },
  ): void;
  setBranch(b: { name: string; head: number; behind: number; ahead: number }): void;
  markHistoryStale(): void;
};

const PRESENCE_TTL_MS = 60_000; // B.05.04 §5
const PRESENCE_SWEEP_MS = 10_000;
const NONE: ReadonlySet<never> = new Set();

export function presenceKey(a: Actor): string {
  return `${a.kind}:${a.id}:${a.instanceId ?? ''}`;
}

export function createGraphStore(o: {
  graphId: Ulid;
  branch: string;
  client: RestClient;
  selfInstance: string;
  now?: () => number;
}): { store: GraphStoreApi; writer: GraphWriter; ingest: GraphIngest; dispose: () => void } {
  const now = o.now ?? Date.now;
  const base = `/graphs/${o.graphId}`;
  const s = createStore<GraphState>()(
    subscribeWithSelector((): GraphState => ({
      status: 'loading',
      error: null,
      graphId: o.graphId,
      branch: o.branch,
      model: null,
      serverVersion: 0,
      registryHash: '',
      diags: { version: 0, items: [] },
      presence: new Map(),
      branches: [],
      sync: { pending: 0, state: 'idle' as const },
      change: {
        seq: 0,
        source: 'load' as const,
        full: true,
        nodes: NONE,
        edges: NONE,
        notes: NONE,
        scopes: NONE,
      },
      history: { items: [], status: 'idle' as const, stale: false },
    })),
  );

  const writer: GraphWriter = {
    load(doc, meta) {
      const cur = s.getState();
      s.setState({
        model: fromDoc(doc),
        serverVersion: doc.version,
        registryHash: meta.registryHash,
        diags: { version: doc.version, items: meta.diags },
        status: 'ready',
        error: null,
        change: {
          seq: cur.change.seq + 1,
          source: 'load',
          full: true,
          nodes: NONE,
          edges: NONE,
          notes: NONE,
          scopes: NONE,
        },
        history: { ...cur.history, stale: true },
      });
    },
    commit(next, change) {
      s.setState({ model: next, change: { ...change, seq: s.getState().change.seq + 1 } });
    },
    confirm(v) {
      if (v > s.getState().serverVersion) s.setState({ serverVersion: v });
    },
    setSync(sync) {
      s.setState({ sync });
    },
    fail(err) {
      s.setState({ status: 'error', error: err });
    },
  };

  const ingest: GraphIngest = {
    setDiags(version, items) {
      if (version >= s.getState().diags.version) s.setState({ diags: { version, items } });
    },
    setPresence(actor, data) {
      if (actor.instanceId === o.selfInstance) return;
      const key = presenceKey(actor);
      const next = new Map(s.getState().presence);
      if (data.editing.length === 0 && data.cursor === undefined) {
        if (!next.delete(key)) return;
      } else {
        const prev = next.get(key);
        next.set(key, {
          actor,
          editing: data.editing,
          scope: data.scope ?? prev?.scope ?? 'root',
          ...(data.cursor !== undefined ? { cursor: data.cursor } : {}),
          at: now(),
        });
      }
      s.setState({ presence: next });
    },
    setBranch(b) {
      const list = s.getState().branches;
      const i = list.findIndex((x) => x.name === b.name);
      const merged = { ...(i >= 0 ? list[i] : {}), ...b } as BranchMeta;
      s.setState({ branches: i >= 0 ? list.map((x, j) => (j === i ? merged : x)) : [...list, merged] });
    },
    markHistoryStale() {
      s.setState({ history: { ...s.getState().history, stale: true } });
    },
  };

  const sweep = setInterval(() => {
    const cur = s.getState().presence;
    const t = now();
    let changed = false;
    const next = new Map<string, Presence>();
    for (const [k, p] of cur) {
      if (t - p.at >= PRESENCE_TTL_MS) changed = true;
      else next.set(k, p);
    }
    if (changed) s.setState({ presence: next });
  }, PRESENCE_SWEEP_MS);

  const actions: GraphActions = {
    async loadHistory(opts) {
      const h = s.getState().history;
      const refresh = opts?.refresh === true || h.status === 'idle';
      if (!refresh && h.nextCursor === undefined) return;
      s.setState({ history: { ...h, status: 'loading' } });
      try {
        const r = await o.client.get<{ items: OpRecord[]; nextCursor?: string }>(`${base}/ops`, {
          branch: o.branch,
          cursor: refresh ? undefined : h.nextCursor,
        });
        const prev = refresh ? [] : s.getState().history.items;
        s.setState({
          history: {
            items: [...prev, ...r.items],
            ...(r.nextCursor !== undefined ? { nextCursor: r.nextCursor } : {}),
            status: 'ready',
            stale: false,
          },
        });
      } catch {
        s.setState({ history: { ...s.getState().history, status: 'error' } });
      }
    },
    async loadBranches() {
      const r = await o.client.get<BranchMeta[]>(`${base}/branches`);
      s.setState({ branches: r });
    },
    async rebaseBranch(name) {
      await o.client.post(`${base}/branches/${encodeURIComponent(name)}/rebase`);
    },
    mergePreview(name) {
      return o.client.post<Readonly<Record<string, unknown>>>(
        `${base}/branches/${encodeURIComponent(name)}/merge/preview`,
      );
    },
    async mergeBranch(name, resolutions) {
      await o.client.post(`${base}/branches/${encodeURIComponent(name)}/merge`, {
        into: 'main',
        resolutions,
      });
      await actions.loadBranches();
    },
    async deleteBranch(name) {
      await o.client.del(`${base}/branches/${encodeURIComponent(name)}`);
    },
    promptPreview(nodeId) {
      return o.client.post<Readonly<Record<string, unknown>>>(`${base}/nodes/${nodeId}/prompt-preview`);
    },
  };

  return {
    store: { getState: s.getState, subscribe: s.subscribe, actions },
    writer,
    ingest,
    dispose: () => {
      clearInterval(sweep);
    },
  };
}
