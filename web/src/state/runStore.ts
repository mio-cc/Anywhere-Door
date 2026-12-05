// W.03.04 §4、§6：一个会话工作区的运行数据。实时投影在 runLive（不进 zustand，§7）。
import { createStore } from 'zustand/vanilla';
import {
  Ev,
  RunStatus as RS,
  type Loc,
  type NodeDetail,
  type NodeSnapshot,
  type RunEvent,
  type RunMeta,
  type RunStatus,
  type RunView,
  type Ulid,
} from '@/lib/protocol';
import type { ApiError, RestClient, StreamClient, StreamHandle } from './deps';
import { createLiveRun, type LiveRun } from './runLive';
import type { ReadonlyStore } from './types';

export type EscalationItem = {
  id: Ulid;
  kind: string;
  severity: string;
  question: string;
  count: number;
  toPath?: string;
  mergedInto?: Ulid;
};
export type BriefItem = {
  goalId: Ulid;
  status: string;
  conclusion: unknown;
  criteriaCheck: unknown;
  cost: unknown;
};
// M2/M5 契约未落地：最小记录占位（实施卡说明）
export type Bar = Readonly<Record<string, unknown>>;
export type NodeReplay = Readonly<Record<string, unknown>>;

export type CurrentRun = {
  meta: RunMeta;
  status: RunStatus;
  cancelRequested: boolean;
  stream: 'off' | 'connecting' | 'live' | 'ended';
  lastSeq: number;
  cost: { tokens: number; costMicros: number };
  budget: { ratio?: 0.5 | 0.8 | 1; exceeded: boolean };
  escalations: readonly EscalationItem[];
  briefs: ReadonlyMap<string, BriefItem>;
  swaps: readonly { fromVersion: number; toVersion: number; scopePath: string; source: 'user' | 'model' }[];
  expansions: readonly { patchId: Ulid; versionBefore: number; versionAfter: number }[];
  logs: readonly LogLine[];
  pendingPatches: readonly { patchId: Ulid; summary: string; scopePath: string; opIds: readonly Ulid[] }[];
};
export type LogLine = { seq: number; ts: string; level: string; msg: string; path: string; nodeId: Ulid };
export type RunState = {
  sessionId: Ulid;
  mode: 'live' | 'snapshot';
  list: {
    range: 'session' | 'all';
    items: readonly RunMeta[];
    nextCursor?: string;
    status: 'idle' | 'loading' | 'ready' | 'error';
  };
  currentId: Ulid | null;
  current: CurrentRun | null;
  tick: number;
};
export type RunActions = {
  loadList(q: { range: 'session' | 'all'; status?: string; q?: string; more?: boolean }): Promise<void>;
  focus(runId: Ulid | null): Promise<void>;
  start(o?: { inputs?: unknown; budget?: unknown }): Promise<Ulid>;
  pause(): Promise<void>;
  resume(): Promise<void>;
  cancel(): Promise<void>;
  estopRun(): Promise<void>;
  fork(at: { nodeId: Ulid; scopes: Loc['scopes']; seq?: number }): Promise<Ulid>;
  replay(): Promise<Ulid>;
  hotpatch(patchId: Ulid, act: 'confirm' | 'discard'): Promise<void>;
  nodeDetail(execKey: string): Promise<NodeDetail>;
  timeline(runId: Ulid): Promise<readonly Bar[]>;
  blob(ref: string, o?: { maxBytes?: number }): Promise<{ text: string; truncated: boolean }>;
  nodeReplay(execKey: string, o: { live: boolean }): Promise<NodeReplay>;
  seek(atSeq: number): Promise<void>;
};
export type RunStoreApi = ReadonlyStore<RunState> & { actions: RunActions; live: LiveRun };
export type RunControl = {
  ingest(ev: RunEvent): void;
  attach(): void;
  detach(): void;
  setGraph(graphId: Ulid, branch: string): void;
  refreshView(): void;
  dispose(): void;
};

const TICK_MS = 400; // U.17-R11
const LOG_MAX = 2000;
const DETAIL_MAX = 20;
const BLOB_MAX = 256 * 1024;
const REFRESH_DEBOUNCE_MS = 1000;
const TERMINAL: ReadonlySet<RunStatus> = new Set([RS.Done, RS.Failed, RS.Cancelled]);
// 根图的 scope_path 只有一段（C.06.05 路径写法），子图路径含 '/'
const isRootScope = (p: unknown): boolean => !s(p).includes('/');
const s = (v: unknown): string => (typeof v === 'string' ? v : '');
const n = (v: unknown): number => (typeof v === 'number' ? v : 0);
const enc = encodeURIComponent;

type PatchRow = CurrentRun['pendingPatches'][number];
function patchesOf(v: RunView): PatchRow[] {
  const raw = (v as { pendingPatches?: unknown }).pendingPatches; // B.04.15 M1 没有，缺省为空
  return Array.isArray(raw) ? (raw as PatchRow[]) : [];
}
function freshCurrent(v: RunView, lastSeq: number): CurrentRun {
  return {
    meta: v.meta,
    status: v.meta.status,
    cancelRequested: false,
    stream: 'off',
    lastSeq,
    cost: { tokens: 0, costMicros: v.meta.costMicros },
    budget: { exceeded: false },
    escalations: [],
    briefs: new Map(),
    swaps: [],
    expansions: [],
    logs: [],
    pendingPatches: patchesOf(v),
  };
}

export function createRunStore(o: {
  sessionId: Ulid;
  graphId: Ulid | null;
  branch: string;
  client: RestClient;
  streams: StreamClient;
  mode: 'live' | 'snapshot';
  snapshot?: { runId: Ulid; atSeq?: number };
  onTerminal?: (runId: Ulid) => void;
  onRouted?: (ev: RunEvent) => void;
}): { store: RunStoreApi; control: RunControl } {
  const { client } = o;
  let graphId = o.graphId;
  let branch = o.branch;
  const { live, writer } = createLiveRun();
  const raw = createStore<RunState>()(() => ({
    sessionId: o.sessionId,
    mode: o.mode,
    list: { range: 'session', items: [], status: 'idle' },
    currentId: null,
    current: null,
    tick: 0,
  }));
  const get = raw.getState;
  const set = raw.setState;

  let attached = false;
  let handle: StreamHandle | null = null;
  let token = 0; // focus 代次：旧请求的结果丢弃
  let atSeq = o.snapshot?.atSeq;
  let lastTickAt = -Infinity;
  let tickTimer: ReturnType<typeof setTimeout> | undefined;
  let refreshTimer: ReturnType<typeof setTimeout> | undefined;
  let disposed = false;
  const details = new Map<string, NodeDetail>();

  // §6.4：最多每 400ms 加一次 tick
  function bumpTick(): void {
    if (tickTimer !== undefined) return;
    const now = Date.now();
    const wait = lastTickAt + TICK_MS - now;
    const fire = (): void => {
      tickTimer = undefined;
      lastTickAt = Date.now();
      set((st) => ({ tick: st.tick + 1 }));
    };
    if (wait <= 0) fire();
    else tickTimer = setTimeout(fire, wait);
  }

  function patchCur(f: (c: CurrentRun) => Partial<CurrentRun>): void {
    const c = get().current;
    if (c !== null) set({ current: { ...c, ...f(c) } });
  }

  function closeStream(): void {
    handle?.close();
    handle = null;
  }

  function openStream(): void {
    const id = get().currentId;
    const c = get().current;
    if (o.mode === 'snapshot' || !attached || id === null || c === null) return;
    if (c.stream === 'ended' || TERMINAL.has(c.status)) return;
    closeStream();
    patchCur(() => ({ stream: 'connecting' }));
    handle = o.streams.open(
      { kind: 'run', id, since: c.lastSeq },
      {
        onEvent: (ev) => {
          ingest(ev);
        },
        onResync: () => {
          void loadSnapshot(id, token).catch(() => undefined);
        },
        onState: (st) => {
          if (st === 'connecting') patchCur(() => ({ stream: 'connecting' }));
          else if (st === 'ended') patchCur(() => ({ stream: 'ended' }));
        },
        onError: (err) => {
          if (err.status === 404) dropMissing(id);
        },
      },
    );
  }

  function dropMissing(id: Ulid): void {
    if (get().currentId === id) {
      closeStream();
      set({ currentId: null, current: null });
    }
    set((st) => ({ list: { ...st.list, items: st.list.items.filter((m) => m.id !== id) } }));
  }

  // §6.2 第 2 步（快照模式第 4 步）：拉概览与投影
  async function loadSnapshot(id: Ulid, my: number): Promise<void> {
    let view: RunView;
    let snap: NodeSnapshot;
    if (o.mode === 'snapshot') {
      const q = atSeq !== undefined ? { atSeq } : undefined;
      const v = await client.get<RunView & { nodes?: NodeSnapshot }>(`/runs/${enc(id)}/view`, q);
      view = v;
      snap = v.nodes ?? { seq: atSeq ?? v.meta.lastSeq, items: [] };
    } else {
      [view, snap] = await Promise.all([
        client.get<RunView>(`/runs/${enc(id)}`),
        client.get<NodeSnapshot>(`/runs/${enc(id)}/nodes`),
      ]);
    }
    if (my !== token || disposed) return;
    writer.fill(snap.items);
    const prev = get().current;
    const next = freshCurrent(view, snap.seq);
    if (prev !== null && get().currentId === id) {
      // resync：保留已汇总的低频数据，只替换概览与 seq
      set({
        current: {
          ...prev,
          meta: view.meta,
          status: view.meta.status,
          lastSeq: snap.seq,
          pendingPatches: next.pendingPatches,
        },
      });
    } else set({ current: next });
    bumpTick();
  }

  async function focus(runId: Ulid | null): Promise<void> {
    token += 1;
    const my = token;
    closeStream();
    writer.reset();
    details.clear();
    set({ currentId: runId, current: null });
    bumpTick();
    if (runId === null) return;
    try {
      await loadSnapshot(runId, my);
    } catch (e) {
      if (my === token && (e as ApiError).status === 404) dropMissing(runId);
      throw e;
    }
    if (my === token) openStream();
  }

  function terminal(id: Ulid, to: RunStatus): void {
    patchCur(() => ({ stream: 'ended', cancelRequested: false }));
    set((st) => ({
      list: { ...st.list, items: st.list.items.map((m) => (m.id === id ? { ...m, status: to } : m)) },
    }));
    o.onTerminal?.(id);
  }

  function ingest(ev: RunEvent): void {
    const c = get().current;
    if (c === null || ev.runId !== get().currentId) return;
    if (ev.seq > 0) {
      if (ev.seq <= c.lastSeq) return;
      patchCur(() => ({ lastSeq: ev.seq }));
    }
    if (c.stream === 'connecting') patchCur(() => ({ stream: 'live' }));
    const id = ev.runId;
    switch (ev.kind) {
      case Ev.RunStatus: {
        const to = ev.data.to;
        patchCur(() => ({ status: to }));
        if (TERMINAL.has(to)) terminal(id, to);
        return;
      }
      case Ev.RunCancelRequested:
        patchCur(() => ({ cancelRequested: true }));
        return;
      case Ev.RunGraphSwapped: {
        const d = ev.data;
        patchCur((x) => ({
          swaps: [
            ...x.swaps,
            {
              fromVersion: d.fromVersion,
              toVersion: d.toVersion,
              scopePath: s(d.scopePath),
              source: d.source,
            },
          ],
        }));
        return;
      }
      case Ev.NodeLog: {
        const d = ev.data;
        const line: LogLine = {
          seq: ev.seq,
          ts: ev.ts,
          level: s(d.level),
          msg: s(d.msg),
          path: ev.loc?.path ?? '',
          nodeId: ev.loc?.nodeId ?? ('' as Ulid),
        };
        patchCur((x) => {
          const logs = [...x.logs, line];
          return { logs: logs.length > LOG_MAX ? logs.slice(logs.length - LOG_MAX) : logs };
        });
        return;
      }
      case Ev.LlmCall: {
        const u = (ev.data.usage ?? {}) as { in?: unknown; out?: unknown };
        const cm = ev.data.costMicros;
        patchCur((x) => ({
          cost: { tokens: x.cost.tokens + n(u.in) + n(u.out), costMicros: x.cost.costMicros + cm },
        }));
        return;
      }
      case Ev.BudgetWarn: {
        if (!isRootScope(ev.data.scopePath)) return;
        const r = ev.data.ratio;
        const ratio = r >= 1 ? 1 : r >= 0.8 ? 0.8 : 0.5;
        patchCur((x) => ({ budget: { ...x.budget, ratio } }));
        return;
      }
      case Ev.BudgetExceeded:
        if (isRootScope(ev.data.scopePath)) patchCur((x) => ({ budget: { ...x.budget, exceeded: true } }));
        return;
      case Ev.EscalationRaised: {
        const d = ev.data;
        const it: EscalationItem = {
          id: d.escalationId,
          kind: s(d.kind),
          severity: s(d.severity),
          question: s(d.question),
          count: 1,
        };
        patchCur((x) => ({ escalations: [...x.escalations.filter((e) => e.id !== it.id), it] }));
        return;
      }
      case Ev.EscalationMerged: {
        const d = ev.data;
        const into = s(d.into) as Ulid;
        patchCur((x) => ({
          escalations: x.escalations
            .filter((e) => e.id !== d.escalationId)
            .map((e) => (e.id === into ? { ...e, count: d.count } : e)),
        }));
        return;
      }
      case Ev.EscalationRouted: {
        const d = ev.data;
        patchCur((x) => ({
          escalations: x.escalations.map((e) =>
            e.id === d.escalationId ? { ...e, toPath: s(d.toPath) } : e,
          ),
        }));
        return;
      }
      case Ev.EscalationResolved: {
        const eid = ev.data.escalationId;
        patchCur((x) => ({ escalations: x.escalations.filter((e) => e.id !== eid) }));
        return;
      }
      case Ev.BriefUpdated: {
        const d = ev.data;
        patchCur((x) => {
          const m = new Map(x.briefs);
          if (d.superseded) m.delete(d.goalId);
          else
            m.set(d.goalId, {
              goalId: d.goalId,
              status: s(d.status),
              conclusion: d.conclusion,
              criteriaCheck: d.criteriaCheck,
              cost: d.cost,
            });
          return { briefs: m };
        });
        return;
      }
      case Ev.OrchExpanded: {
        const d = ev.data;
        patchCur((x) => ({
          expansions: [
            ...x.expansions,
            { patchId: d.patchId, versionBefore: d.graphVersionBefore, versionAfter: d.graphVersionAfter },
          ],
        }));
        return;
      }
      case Ev.ApprovalRequested:
      case Ev.ApprovalResolved:
      case Ev.EstopTriggered:
      case Ev.EstopReleased:
      case Ev.OrchToolCall:
        o.onRouted?.(ev);
        return;
      case Ev.NodeState:
      case Ev.NodeProgress:
      case Ev.NodeThrottled:
      case Ev.LoopRound:
      case Ev.PoolUsage:
      case Ev.EdgeFlow:
        if (writer.apply(ev)) bumpTick();
        return;
      default:
        if (!(Object.values(Ev) as string[]).includes(ev.kind))
          console.debug('[runStore] unknown kind', ev.kind);
    }
  }

  async function realign(e: unknown): Promise<never> {
    const id = get().currentId;
    if ((e as ApiError).status === 409 && id !== null) {
      try {
        const v = await client.get<RunView>(`/runs/${enc(id)}`);
        if (get().currentId === id) patchCur(() => ({ meta: v.meta, status: v.meta.status }));
      } catch {
        // 对齐失败不掩盖原错误
      }
    }
    throw e;
  }

  function need(): Ulid {
    const id = get().currentId;
    if (id === null) throw new Error('no current run');
    return id;
  }

  async function ctl(act: 'pause' | 'resume' | 'cancel'): Promise<void> {
    const id = need();
    try {
      const m = await client.post<RunMeta>(`/runs/${enc(id)}/${act}`);
      if (get().currentId === id) patchCur(() => ({ meta: m }));
    } catch (e) {
      await realign(e);
    }
  }

  async function refetchView(): Promise<void> {
    const id = get().currentId;
    if (id === null) return;
    const v = await client.get<RunView>(`/runs/${enc(id)}`);
    if (get().currentId === id) patchCur(() => ({ meta: v.meta, pendingPatches: patchesOf(v) }));
  }

  const actions: RunActions = {
    async loadList(q) {
      const more = q.more === true;
      const cursor = more ? get().list.nextCursor : undefined;
      set((st) => ({ list: { ...st.list, range: q.range, status: 'loading' } }));
      try {
        const page = await client.get<{ items: RunMeta[]; nextCursor?: string }>('/runs', {
          sessionId: q.range === 'session' ? o.sessionId : undefined,
          status: q.status,
          q: q.q,
          cursor,
        });
        set((st) => {
          const list: RunState['list'] = {
            range: q.range,
            items: more ? [...st.list.items, ...page.items] : page.items,
            status: 'ready',
          };
          if (page.nextCursor !== undefined) list.nextCursor = page.nextCursor;
          return { list };
        });
      } catch (e) {
        set((st) => ({ list: { ...st.list, status: 'error' } }));
        throw e;
      }
    },
    focus,
    async start(x) {
      if (graphId === null) throw new Error('no graph');
      const body: Record<string, unknown> = { graphId, branch, sessionId: o.sessionId };
      if (x?.inputs !== undefined) body.inputs = x.inputs;
      if (x?.budget !== undefined) body.budget = x.budget;
      const r = await client.post<{ runId: Ulid }>('/runs', body); // 幂等键由 W.04.01 生成
      await focus(r.runId);
      return r.runId;
    },
    pause: () => ctl('pause'),
    resume: () => ctl('resume'),
    cancel: () => ctl('cancel'),
    async estopRun() {
      await client.post(`/runs/${enc(need())}/estop`);
    },
    async fork(at) {
      const r = await client.post<{ runId: Ulid }>(`/runs/${enc(need())}/fork`, at);
      await focus(r.runId);
      return r.runId;
    },
    async replay() {
      const r = await client.post<{ runId: Ulid }>(`/runs/${enc(need())}/replay`);
      await focus(r.runId);
      return r.runId;
    },
    async hotpatch(patchId, act) {
      await client.post(`/runs/${enc(need())}/hotpatch/${enc(patchId)}/${act}`);
      await refetchView();
    },
    async nodeDetail(execKey) {
      const hit = details.get(execKey);
      if (hit !== undefined) {
        details.delete(execKey);
        details.set(execKey, hit);
        return hit;
      }
      const id = need();
      const d = await client.get<NodeDetail>(`/runs/${enc(id)}/nodes/${enc(execKey)}`);
      if (get().currentId === id) {
        details.set(execKey, d);
        while (details.size > DETAIL_MAX) {
          const first = details.keys().next().value;
          if (first === undefined) break;
          details.delete(first);
        }
      }
      return d;
    },
    async timeline(runId) {
      return client.get<readonly Bar[]>(`/runs/${enc(runId)}/timeline`);
    },
    async blob(ref, x) {
      const max = x?.maxBytes ?? BLOB_MAX;
      const text = await client.getText(`/blobs/${enc(ref)}`, { maxBytes: max });
      const truncated = new TextEncoder().encode(text).length >= max;
      return { text, truncated };
    },
    async nodeReplay(execKey, x) {
      return client.post<NodeReplay>(`/runs/${enc(need())}/nodes/${enc(execKey)}/replay`, { live: x.live });
    },
    async seek(seq) {
      if (o.mode !== 'snapshot') throw new Error('seek only in snapshot mode');
      atSeq = seq;
      token += 1;
      await loadSnapshot(need(), token);
    },
  };

  const control: RunControl = {
    ingest,
    attach() {
      attached = true;
      openStream();
    },
    detach() {
      attached = false;
      closeStream();
      const c = get().current;
      if (c !== null && c.stream !== 'ended') patchCur(() => ({ stream: 'off' }));
    },
    setGraph(g, b) {
      graphId = g;
      branch = b;
      const c = get().current;
      if (c !== null && c.meta.graphId === g) return;
      void pickLatest();
    },
    refreshView() {
      if (refreshTimer !== undefined) clearTimeout(refreshTimer);
      refreshTimer = setTimeout(() => {
        refreshTimer = undefined;
        void refetchView().catch(() => undefined);
      }, REFRESH_DEBOUNCE_MS);
    },
    dispose() {
      disposed = true;
      token += 1;
      closeStream();
      if (tickTimer !== undefined) clearTimeout(tickTimer);
      if (refreshTimer !== undefined) clearTimeout(refreshTimer);
    },
  };

  // §6.1：缺省为当前图最近的一次运行
  async function pickLatest(): Promise<void> {
    if (graphId === null) {
      await focus(null);
      return;
    }
    const page = await client.get<{ items: RunMeta[] }>('/runs', {
      sessionId: o.sessionId,
      graphId,
      limit: 1,
    });
    await focus(page.items[0]?.id ?? null);
  }

  if (o.mode === 'snapshot' && o.snapshot !== undefined) void focus(o.snapshot.runId).catch(() => undefined);
  else if (o.mode === 'live') void pickLatest().catch(() => undefined);

  const store: RunStoreApi = { getState: raw.getState, subscribe: raw.subscribe, actions, live };
  return { store, control };
}
