// W.03.05 §4.1、§4.2、§6.1–§6.3：会话列表、对话、待审批、急停（应用级）。
import { createStore } from 'zustand/vanilla';
import {
  Ev,
  RunStatus as RS,
  type Effort,
  type GraphMeta,
  type Message,
  type MessageRef,
  type RunEvent,
  type RunMeta,
  type Selection,
  type Session,
  type SessionEvent,
  type SessionPage,
  type Ulid,
} from '@/lib/protocol';
import type { ApiError, RestClient } from './deps';
import type { ReadonlyStore, Scope } from './types';
import type { UiStoreApi } from './uiStore';

// M2–M4 未入 api.schema.json：最小结构记录占位，待 B.04.15 扩展后收紧（实施卡第 2 条）
export type Approval = Readonly<Record<string, unknown>> & { readonly id: Ulid };
export type ApprovalGroup = Readonly<Record<string, unknown>> & { readonly items: readonly Approval[] };
export type ContextUsage = Readonly<Record<string, unknown>>;

export type { Effort };
export type SessionActivity = { runningRunIds: readonly Ulid[]; pendingApprovals: number };
export type EstopState = { global: boolean; runIds: readonly Ulid[] };
export type ChatStatus = {
  state: 'idle' | 'thinking' | 'tool' | 'editing' | 'waiting' | 'stopped';
  note?: string;
};
export type Conversation = {
  status: 'loading' | 'ready' | 'error';
  messages: readonly Message[];
  hasOlder: boolean;
  olderCursor?: string | undefined;
  lastSeq: number;
  chat: ChatStatus;
};
export type InboxConn = { id: string; target: 'mcp' | 'provider'; error: string; at: string };
export type SessionState = {
  list: {
    items: readonly Session[];
    nextCursor?: string | undefined;
    q: string;
    status: 'idle' | 'loading' | 'ready' | 'error';
  };
  currentId: Ulid | null;
  activity: { bySession: ReadonlyMap<Ulid, SessionActivity>; at: number; status: 'ok' | 'error' };
  approvals: { groups: readonly ApprovalGroup[]; byId: ReadonlyMap<Ulid, Approval> };
  estop: EstopState;
  conversations: ReadonlyMap<Ulid, Conversation>;
  graphMeta: ReadonlyMap<Ulid, GraphMeta>;
  inbox: {
    runs: readonly RunMeta[];
    connections: readonly InboxConn[];
    at: number;
    status: 'idle' | 'loading' | 'ready' | 'error';
  };
};
export type ActivityDiff = {
  runStarted: readonly { runId: Ulid; sessionId: Ulid }[];
  runEnded: readonly { runId: Ulid; sessionId: Ulid }[];
  approvalAdded: readonly Ulid[];
  approvalRemoved: readonly Ulid[];
  estopChanged?: EstopState;
};
type Resolve = {
  outcome: string;
  scope?: 'once' | 'always';
  note?: string;
  value?: unknown;
  trustSources?: readonly string[];
};
export type SessionActions = {
  loadList(o?: { q?: string; more?: boolean }): Promise<void>;
  create(title?: string): Promise<Session>;
  rename(sid: Ulid, title: string): Promise<void>;
  setPinned(sid: Ulid, pinned: boolean): Promise<void>;
  remove(sid: Ulid): Promise<void>;
  attachGraph(sid: Ulid, graphId: Ulid): Promise<void>;
  detachGraph(sid: Ulid, graphId: Ulid): Promise<void>;
  setOrchestratorModel(sid: Ulid, model: string): Promise<void>;
  setEffort(sid: Ulid, model: string, effort: Effort): Promise<void>;
  saveLastLocation(sid: Ulid, loc: { graphId: Ulid; scope: Scope }): void;
  send(
    sid: Ulid,
    content: string,
    o?: { selection?: Selection; refs?: readonly MessageRef[] },
  ): Promise<void>;
  stop(sid: Ulid, messageId: Ulid): Promise<void>;
  retry(sid: Ulid, messageId: Ulid): Promise<void>;
  loadOlder(sid: Ulid): Promise<void>;
  reloadConversation(sid: Ulid): Promise<void>;
  upload(
    sid: Ulid,
    file: File,
    onProgress?: (p: number) => void,
  ): Promise<{ ref: string; name: string; size: number }>;
  listFiles(
    sid: Ulid,
    q: string,
  ): Promise<readonly { path: string; name: string; size: number; source: 'session' | 'allowed' }[]>;
  contextUsage(
    sid: Ulid,
    draft: { chars: number; selection: number; refs: readonly MessageRef[] },
  ): Promise<ContextUsage>;
  compact(sid: Ulid): Promise<void>;
  clearMessages(sid: Ulid): Promise<void>;
  loadGraphMeta(): Promise<void>;
  loadInbox(): Promise<void>;
  getApproval(aid: Ulid): Promise<Approval>;
  resolveApproval(aid: Ulid, r: Resolve): Promise<void>;
  resolveBatch(ids: readonly Ulid[], r: { outcome: string; scope?: 'once' | 'always' }): Promise<void>;
  triggerEstop(): Promise<void>;
  releaseEstop(): Promise<void>;
  refreshActivity(): void;
  onActivity(fn: (d: ActivityDiff) => void): () => void;
};
export type SessionStoreApi = ReadonlyStore<SessionState> & { actions: SessionActions };
export type ActivitySnapshot = {
  bySession: ReadonlyMap<Ulid, SessionActivity>;
  runs: readonly { runId: Ulid; sessionId: Ulid }[];
  groups: readonly ApprovalGroup[];
  estop: EstopState;
};
export type SessionIngest = {
  sessionEvent(sid: Ulid, ev: SessionEvent): void;
  approvalEvent(ev: RunEvent): void;
  estopEvent(ev: RunEvent): void;
  openConversation(sid: Ulid): Promise<void>;
  closeConversation(sid: Ulid): void;
  setCurrent(sid: Ulid | null): void;
  // 下面三个只给工作区与 activityPoller
  resyncConversation(sid: Ulid, full: boolean): Promise<void>;
  applyActivity(snap: ActivitySnapshot | null): void;
  setActivityRefresher(fn: () => void): void;
  // W.03.07 §4：会话完整元数据回取
  refreshSessionMetadata(sid: Ulid): Promise<Session>;
  invalidateSessionMetadata(sid: Ulid): void;
};

const LAST_LOC_MS = 1000; // C.10-R3
const GRAPH_META_DEBOUNCE_MS = 300;
const MSG_MAX = 500; // §9
const APPROVAL_CACHE = 50;
const enc = encodeURIComponent;
const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const IDLE: ChatStatus = { state: 'idle' };

// 选择器（§4.2）
export function sessionMeta(s: SessionState, sid: Ulid): Session | undefined {
  return s.list.items.find((x) => x.id === sid);
}
export function isRunning(s: SessionState, sid: Ulid): boolean {
  return (s.activity.bySession.get(sid)?.runningRunIds.length ?? 0) > 0;
}
export function pendingCount(s: SessionState, sid?: Ulid): number {
  if (sid !== undefined) return s.activity.bySession.get(sid)?.pendingApprovals ?? 0;
  return s.approvals.byId.size;
}
export function effortFor(sess: Session, model: string, fallback: Effort): Effort {
  return sess.orchestratorEffort?.[model] ?? fallback;
}
export function lastAssistant(c: Conversation | undefined): Message | undefined {
  if (!c) return undefined;
  for (let i = c.messages.length - 1; i >= 0; i -= 1) {
    const m = c.messages[i];
    if (m?.role === 'assistant') return m;
  }
  return undefined;
}

function sortList(items: readonly Session[]): Session[] {
  return [...items].sort((a, b) => {
    if (Boolean(a.pinned) !== Boolean(b.pinned)) return a.pinned ? -1 : 1;
    return str(b.updatedAt).localeCompare(str(a.updatedAt));
  });
}
function upsertMsg(list: readonly Message[], m: Message): Message[] {
  const i = list.findIndex((x) => x.id === m.id);
  const next = i >= 0 ? list.map((x, j) => (j === i ? m : x)) : [...list, m];
  if (i < 0) next.sort((a, b) => str(a.createdAt).localeCompare(str(b.createdAt)));
  return next.length > MSG_MAX ? next.slice(next.length - MSG_MAX) : next;
}

export function createSessionStore(deps: {
  client: RestClient;
  now?: () => number;
  raf?: (fn: () => void) => void;
  ui?: UiStoreApi;
  onRemove?: (sid: Ulid) => void;
}): { store: SessionStoreApi; ingest: SessionIngest; dispose(): void } {
  const c = deps.client;
  const now = deps.now ?? Date.now;
  const raf =
    deps.raf ??
    ((fn: () => void) => {
      if (typeof requestAnimationFrame === 'function') requestAnimationFrame(fn);
      else setTimeout(fn, 16);
    });
  const s = createStore<SessionState>()(() => ({
    list: { items: [], q: '', status: 'idle' },
    currentId: null,
    activity: { bySession: new Map(), at: 0, status: 'ok' },
    approvals: { groups: [], byId: new Map() },
    estop: { global: false, runIds: [] },
    conversations: new Map(),
    graphMeta: new Map(),
    inbox: { runs: [], connections: [], at: 0, status: 'idle' },
  }));
  const listeners = new Set<(d: ActivityDiff) => void>();
  const locTimers = new Map<
    Ulid,
    { t: ReturnType<typeof setTimeout>; loc: { graphId: Ulid; scope: Scope } }
  >();
  const approvalCache = new Map<Ulid, Approval>();
  let graphMetaTimer: ReturnType<typeof setTimeout> | null = null;
  let refresher: () => void = () => undefined;
  let prevRuns: readonly { runId: Ulid; sessionId: Ulid }[] = [];
  let disposed = false;

  const conv = (sid: Ulid) => s.getState().conversations.get(sid);
  const setConv = (sid: Ulid, f: (cv: Conversation) => Conversation) => {
    const cur = conv(sid);
    if (!cur) return;
    s.setState({ conversations: new Map(s.getState().conversations).set(sid, f(cur)) });
  };
  const patchItem = (sid: Ulid, f: (x: Session) => Session) => {
    const items = s.getState().list.items.map((x) => (x.id === sid ? f(x) : x));
    s.setState({ list: { ...s.getState().list, items: sortList(items) } });
  };
  const replaceItem = (sess: Session) => {
    patchItem(sess.id, () => sess);
  };
  const inList = (sid: Ulid) => s.getState().list.items.some((x) => x.id === sid);

  // W.03.07 §5：每个 sid 的元数据代次（不按 updatedAt 判新旧）
  type MetaGen = {
    wanted: number;
    clean: number;
    writes: number;
    worker: Promise<Session> | null;
    idle: { p: Promise<void>; r: () => void } | null;
    last: Session | null; // 最近一次确认代次时的完整 Session
  };
  const gens = new Map<Ulid, MetaGen>();
  const gen = (sid: Ulid): MetaGen => {
    let g = gens.get(sid);
    if (!g) {
      g = { wanted: 0, clean: 0, writes: 0, worker: null, idle: null, last: null };
      gens.set(sid, g);
    }
    return g;
  };
  const disposedErr = () => new Error('session store disposed');
  // 跨 await 读取最新值，避免类型收窄误判（no-unnecessary-condition）
  const isDisposed = (): boolean => disposed;

  // 同 sid 至多一个 GET；只在覆盖最新代次且无在途本地写入时应用（§6 第 2–4 条）
  function runWorker(sid: Ulid): Promise<Session> {
    const g = gen(sid);
    if (g.worker) return g.worker;
    const p = (async () => {
      try {
        for (;;) {
          if (disposed) throw disposedErr();
          if (g.writes > 0 && g.idle) {
            await g.idle.p;
            // §6 第 6 条：最新代次已由本地写入确认，不再补取
            if (!isDisposed() && g.clean === g.wanted && g.last) return g.last;
            continue;
          }
          const at = g.wanted;
          let sess: Session;
          try {
            sess = await c.get<Session>(`/sessions/${sid}`);
          } catch (err) {
            if (!isDisposed() && (at !== g.wanted || g.writes > 0)) continue; // 过期失败：丢弃并追赶
            throw err;
          }
          if (isDisposed()) return sess;
          if (at === g.wanted && g.writes === 0) {
            if (inList(sid)) {
              replaceItem(sess);
              g.clean = at;
              g.last = sess;
            }
            return sess;
          }
        }
      } finally {
        g.worker = null;
      }
    })();
    g.worker = p;
    return p;
  }
  function invalidateMeta(sid: Ulid) {
    if (disposed) return;
    gen(sid).wanted += 1;
    void runWorker(sid).catch(() => undefined); // 事件入口不产生未处理拒绝
  }
  function refreshMeta(sid: Ulid): Promise<Session> {
    if (disposed) return Promise.reject(disposedErr());
    const g = gen(sid);
    if (!g.worker) g.wanted += 1;
    return runWorker(sid);
  }

  // W.03.07 §6 第 5、6 条：本地写入在请求前推进代次并登记；返回本次写入的代次
  function beginWrite(sid: Ulid): number {
    const g = gen(sid);
    g.wanted += 1;
    g.writes += 1;
    if (!g.idle) {
      let r: () => void = () => undefined;
      const p = new Promise<void>((res) => (r = res));
      g.idle = { p, r };
    }
    return g.wanted;
  }
  // 写入仍是最新代次且 store 未销毁时才可写 state
  const isLatest = (sid: Ulid, at: number): boolean => !isDisposed() && gen(sid).wanted === at;
  function endWrite(sid: Ulid) {
    const g = gen(sid);
    g.writes -= 1;
    if (g.writes > 0) return;
    const idle = g.idle;
    g.idle = null;
    idle?.r();
    if (!isDisposed() && g.wanted > g.clean) void runWorker(sid).catch(() => undefined);
  }
  async function localWrite(sid: Ulid, req: () => Promise<Session>, rollback?: () => void): Promise<void> {
    const at = beginWrite(sid);
    try {
      const sess = await req();
      if (isLatest(sid, at)) {
        if (inList(sid)) replaceItem(sess);
        gen(sid).clean = at;
        gen(sid).last = sess;
      } else if (!isDisposed()) {
        // W.03.07 §6 第 6 条（K465）：旧代次成功不写 state，但推进代次保持 dirty；
        // 服务端提交顺序未知，全部写入结束后由 worker 以完整 GET 收敛
        gen(sid).wanted += 1;
      }
    } catch (err) {
      if (rollback && isLatest(sid, at)) rollback();
      throw err;
    } finally {
      endWrite(sid);
    }
  }

  async function optimistic(sid: Ulid, f: (x: Session) => Session, body: Record<string, unknown>) {
    const before = sessionMeta(s.getState(), sid);
    const run = localWrite(
      sid,
      () => c.patch<Session>(`/sessions/${sid}`, body),
      before
        ? () => {
            patchItem(sid, () => before);
          }
        : undefined,
    );
    patchItem(sid, f);
    return run;
  }

  // message.delta 合并：每个会话每帧一次 set（§9）
  const pendingDelta = new Map<Ulid, Map<Ulid, string>>();
  let frameQueued = false;
  function flushDelta() {
    frameQueued = false;
    if (disposed || pendingDelta.size === 0) return;
    const convs = new Map(s.getState().conversations);
    for (const [sid, byMsg] of pendingDelta) {
      const cv = convs.get(sid);
      if (!cv) continue;
      convs.set(sid, {
        ...cv,
        messages: cv.messages.map((m) => {
          const d = byMsg.get(m.id);
          return d === undefined ? m : { ...m, content: (m.content ?? '') + d };
        }),
      });
    }
    pendingDelta.clear();
    s.setState({ conversations: convs });
  }

  async function fetchPage(sid: Ulid, before?: string) {
    return c.get<{ items: Message[]; nextCursor?: string }>(
      `/sessions/${sid}/messages`,
      before ? { before } : undefined,
    );
  }

  async function openConversation(sid: Ulid) {
    const existing = conv(sid);
    const base: Conversation = existing ?? {
      status: 'loading',
      messages: [],
      hasOlder: false,
      lastSeq: 0,
      chat: IDLE,
    };
    s.setState({
      conversations: new Map(s.getState().conversations).set(sid, { ...base, status: 'loading' }),
    });
    try {
      const page = await fetchPage(sid);
      const asc = [...page.items].reverse();
      setConv(sid, (cv) => {
        let msgs: Message[] = asc;
        for (const m of cv.messages) msgs = upsertMsg(msgs, m); // 先连流再拉：已到的事件按 ID 合并
        return {
          ...cv,
          status: 'ready',
          messages: msgs,
          hasOlder: page.nextCursor !== undefined,
          olderCursor: page.nextCursor,
        };
      });
    } catch (err) {
      setConv(sid, (cv) => ({ ...cv, status: 'error' }));
      throw err;
    }
  }

  function emitDiff(d: ActivityDiff) {
    if (
      d.runStarted.length + d.runEnded.length + d.approvalAdded.length + d.approvalRemoved.length === 0 &&
      !d.estopChanged
    )
      return;
    for (const fn of listeners) fn(d);
  }
  function setApprovals(groups: readonly ApprovalGroup[], byId: ReadonlyMap<Ulid, Approval>) {
    s.setState({ approvals: { groups, byId } });
  }
  function removeApproval(aid: Ulid) {
    const cur = s.getState().approvals;
    if (!cur.byId.has(aid)) return;
    const byId = new Map(cur.byId);
    byId.delete(aid);
    const groups = cur.groups
      .map((g) => ({ ...g, items: g.items.filter((a) => a.id !== aid) }))
      .filter((g) => g.items.length > 0);
    setApprovals(groups, byId);
    emitDiff({ runStarted: [], runEnded: [], approvalAdded: [], approvalRemoved: [aid] });
  }
  function setEstop(e: EstopState) {
    const cur = s.getState().estop;
    if (cur.global === e.global && cur.runIds.join() === e.runIds.join()) return;
    s.setState({ estop: e });
    emitDiff({ runStarted: [], runEnded: [], approvalAdded: [], approvalRemoved: [], estopChanged: e });
    if (e.global && !cur.global) refresher(); // 急停生效后立即刷新（§6.3）
  }

  const actions: SessionActions = {
    async loadList(o = {}) {
      const cur = s.getState().list;
      const q = o.q ?? cur.q;
      s.setState({ list: { ...cur, q, status: 'loading' } });
      const seen = new Map([...gens].map(([id, g]) => [id, g.wanted] as const)); // W.03.07 §6 第 8 条
      try {
        const r = await c.get<SessionPage>('/sessions', {
          q: q || undefined,
          cursor: o.more ? cur.nextCursor : undefined,
        });
        const prev = new Map(s.getState().list.items.map((x) => [x.id, x] as const));
        const page = r.items.map((x) => {
          const g = gens.get(x.id);
          if (!g) return x;
          const moved = g.wanted !== (seen.get(x.id) ?? 0) || g.writes > 0;
          return moved ? (prev.get(x.id) ?? x) : x;
        });
        const items = o.more ? [...s.getState().list.items, ...page] : page;
        s.setState({ list: { items, nextCursor: r.nextCursor, q, status: 'ready' } });
        for (const x of page) {
          const g = gens.get(x.id);
          if (!disposed && g && !prev.has(x.id) && g.wanted > g.clean)
            void runWorker(x.id).catch(() => undefined);
        }
      } catch (err) {
        s.setState({ list: { ...s.getState().list, status: 'error' } });
        throw err;
      }
    },
    async create(title) {
      const sess = await c.post<Session>('/sessions', title === undefined ? {} : { title });
      const items = s.getState().list.items;
      const at = items.findIndex((x) => !x.pinned);
      const next = [...items];
      next.splice(at < 0 ? next.length : at, 0, sess);
      s.setState({ list: { ...s.getState().list, items: next } });
      return sess;
    },
    rename: (sid, title) => optimistic(sid, (x) => ({ ...x, title }), { title }),
    setPinned: (sid, pinned) => optimistic(sid, (x) => ({ ...x, pinned }), { pinned }),
    setOrchestratorModel: (sid, model) =>
      optimistic(sid, (x) => ({ ...x, orchestratorModel: model }), { orchestratorModel: model }),
    setEffort(sid, model, effort) {
      const cur = sessionMeta(s.getState(), sid);
      const table = { ...(cur?.orchestratorEffort ?? {}), [model]: effort };
      return optimistic(sid, (x) => ({ ...x, orchestratorEffort: table }), { orchestratorEffort: table });
    },
    async remove(sid) {
      await c.del(`/sessions/${sid}`);
      s.setState({
        list: { ...s.getState().list, items: s.getState().list.items.filter((x) => x.id !== sid) },
      });
      deps.onRemove?.(sid);
      deps.ui?.actions.dropSelection(sid);
    },
    attachGraph: (sid, graphId) =>
      localWrite(sid, () => c.post<Session>(`/sessions/${sid}/graphs`, { graphId })),
    async detachGraph(sid, graphId) {
      await c.del(`/sessions/${sid}/graphs/${graphId}`);
      patchItem(sid, (x) => ({ ...x, graphIds: (x.graphIds ?? []).filter((g) => g !== graphId) }));
    },
    saveLastLocation(sid, loc) {
      const prev = locTimers.get(sid);
      if (prev) {
        prev.loc = loc;
        return;
      }
      const entry = {
        loc,
        t: setTimeout(() => {
          locTimers.delete(sid);
          const l = entry.loc;
          if (isDisposed()) return;
          // W.03.07 §6 第 6 条：忽略响应，但仍登记写入；不确认代次，结束后由 worker 补取
          beginWrite(sid);
          c.patch(`/sessions/${sid}`, { lastLocation: { graphId: l.graphId, scope: l.scope } })
            .catch(() => undefined) // 失败不提示，下一次再发（W.02.01 §8）
            .finally(() => {
              endWrite(sid);
            });
        }, LAST_LOC_MS),
      };
      locTimers.set(sid, entry);
    },
    async send(sid, content, o = {}) {
      const r = await c.post<{ message: Message; assistantMessageId: Ulid }>(`/sessions/${sid}/messages`, {
        content,
        selection: o.selection,
        refs: o.refs,
      });
      setConv(sid, (cv) => {
        let msgs = upsertMsg(cv.messages, r.message);
        if (!msgs.some((m) => m.id === r.assistantMessageId)) {
          msgs = upsertMsg(msgs, {
            id: r.assistantMessageId,
            sessionId: sid,
            role: 'assistant',
            status: 'streaming',
            content: '',
            createdAt: r.message.createdAt,
          });
        }
        return { ...cv, messages: msgs };
      });
    },
    async stop(sid, mid) {
      await c.post(`/sessions/${sid}/messages/${mid}/stop`);
    },
    async retry(sid, mid) {
      await c.post(`/sessions/${sid}/messages/${mid}/retry`);
    },
    async loadOlder(sid) {
      const cv = conv(sid);
      if (!cv?.hasOlder || cv.olderCursor === undefined) return;
      const page = await fetchPage(sid, cv.olderCursor);
      setConv(sid, (x) => ({
        ...x,
        messages: [
          ...[...page.items].reverse().filter((m) => !x.messages.some((y) => y.id === m.id)),
          ...x.messages,
        ],
        hasOlder: page.nextCursor !== undefined,
        olderCursor: page.nextCursor,
      }));
    },
    reloadConversation: (sid) => openConversation(sid),
    upload(sid, file, onProgress) {
      const fd = new FormData();
      fd.append('file', file);
      const p = c.post<{ ref: string; name: string; size: number }>(`/sessions/${sid}/uploads`, fd);
      return onProgress ? p.then((r) => (onProgress(1), r)) : p;
    },
    listFiles: (sid, q) => c.get(`/sessions/${sid}/files`, { q }),
    contextUsage: (sid, draft) => c.post<ContextUsage>(`/sessions/${sid}/context-usage`, draft),
    async compact(sid) {
      await c.post(`/sessions/${sid}/compact`);
    },
    async clearMessages(sid) {
      await c.del(`/sessions/${sid}/messages`);
      setConv(sid, (cv) => ({ ...cv, messages: [], hasOlder: false, olderCursor: undefined }));
    },
    loadGraphMeta() {
      if (graphMetaTimer) clearTimeout(graphMetaTimer);
      return new Promise<void>((resolve, reject) => {
        graphMetaTimer = setTimeout(() => {
          graphMetaTimer = null;
          c.get<{ items: GraphMeta[] }>('/graphs', { limit: 200 })
            .then((r) => {
              s.setState({ graphMeta: new Map(r.items.map((g) => [g.id, g])) });
              resolve();
            })
            .catch(reject);
        }, GRAPH_META_DEBOUNCE_MS);
      });
    },
    async loadInbox() {
      s.setState({ inbox: { ...s.getState().inbox, status: 'loading' } });
      try {
        const [runs, mcp, prov] = await Promise.all([
          c.get<{ items: RunMeta[] }>('/runs', {
            status: [RS.Done, RS.Failed, RS.Cancelled],
            since: '24h',
            limit: 50,
          }),
          c.get<{ name: string; state?: string; lastError?: string; at?: string }[]>('/mcp-servers'),
          c.get<{ name: string; state?: string; lastError?: string; at?: string }[]>('/providers'),
        ]);
        const bad = (xs: typeof mcp, target: InboxConn['target']): InboxConn[] =>
          xs
            .filter((x) => x.lastError)
            .map((x) => ({ id: x.name, target, error: str(x.lastError), at: str(x.at) }));
        s.setState({
          inbox: {
            runs: runs.items,
            connections: [...bad(mcp, 'mcp'), ...bad(prov, 'provider')],
            at: now(),
            status: 'ready',
          },
        });
      } catch (err) {
        s.setState({ inbox: { ...s.getState().inbox, status: 'error' } });
        throw err;
      }
    },
    async getApproval(aid) {
      const hit = s.getState().approvals.byId.get(aid) ?? approvalCache.get(aid);
      if (hit) return hit;
      const a = await c.get<Approval>(`/approvals/${aid}`);
      approvalCache.set(aid, a);
      if (approvalCache.size > APPROVAL_CACHE) {
        const first = approvalCache.keys().next().value;
        if (first !== undefined) approvalCache.delete(first);
      }
      return a;
    },
    async resolveApproval(aid, r) {
      try {
        await c.post(`/approvals/${aid}/resolve`, r);
        removeApproval(aid);
      } catch (err) {
        if ((err as ApiError).status === 409) removeApproval(aid); // approval_closed：同样移除
        throw err;
      } finally {
        refresher();
      }
    },
    async resolveBatch(ids, r) {
      await Promise.allSettled(ids.map((id) => actions.resolveApproval(id, r)));
    },
    async triggerEstop() {
      await c.post('/estop');
      setEstop({ ...s.getState().estop, global: true });
      refresher();
    },
    async releaseEstop() {
      await c.del('/estop');
      setEstop({ global: false, runIds: [] });
      refresher();
    },
    refreshActivity: () => {
      refresher();
    },
    onActivity(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
  };

  const ingest: SessionIngest = {
    sessionEvent(sid, ev) {
      if (ev.seq > 0) setConv(sid, (cv) => (ev.seq > cv.lastSeq ? { ...cv, lastSeq: ev.seq } : cv));
      switch (ev.kind) {
        case Ev.SessionUpdated: {
          const d = ev.data;
          patchItem(sid, (x) => ({
            ...x,
            ...(d.activeGraphId !== undefined ? { activeGraphId: d.activeGraphId } : {}),
            ...(d.pinned !== undefined ? { pinned: d.pinned } : {}),
            ...(typeof d.title === 'string' ? { title: d.title } : {}),
            updatedAt: d.updatedAt,
          }));
          invalidateMeta(sid); // W.03.07：任意 session.updated 都回取完整 Session
          void actions.loadGraphMeta().catch(() => undefined);
          return;
        }
        case Ev.SessionGraphAttached:
          patchItem(sid, (x) => ({ ...x, graphIds: [...new Set([...(x.graphIds ?? []), ev.data.graphId])] }));
          void actions.loadGraphMeta().catch(() => undefined);
          return;
        case Ev.SessionGraphDetached:
          patchItem(sid, (x) => ({
            ...x,
            graphIds: (x.graphIds ?? []).filter((g) => g !== ev.data.graphId),
          }));
          return;
        case Ev.MessageCreated:
          setConv(sid, (cv) => ({ ...cv, messages: upsertMsg(cv.messages, ev.data.message) }));
          return;
        case Ev.MessageDelta: {
          const d = ev.data.delta;
          if (typeof d !== 'string') return;
          const byMsg = pendingDelta.get(sid) ?? new Map<Ulid, string>();
          byMsg.set(ev.data.messageId, (byMsg.get(ev.data.messageId) ?? '') + d);
          pendingDelta.set(sid, byMsg);
          if (!frameQueued) {
            frameQueued = true;
            raf(flushDelta);
          }
          return;
        }
        case Ev.MessageBlockAdded:
          flushDelta();
          setConv(sid, (cv) => ({
            ...cv,
            messages: cv.messages.map((m) =>
              m.id === ev.data.messageId ? { ...m, blocks: [...(m.blocks ?? []), ev.data.block] } : m,
            ),
          }));
          return;
        case Ev.MessageCompleted: {
          flushDelta();
          const { messageId, contentRef } = ev.data;
          setConv(sid, (cv) => ({
            ...cv,
            messages: cv.messages.map((m) => (m.id === messageId ? { ...m, status: 'done' } : m)),
          }));
          if (contentRef !== undefined) {
            void c
              .getText(`/blobs/${enc(contentRef)}`)
              .then((text) => {
                setConv(sid, (cv) => ({
                  ...cv,
                  messages: cv.messages.map((m) => (m.id === messageId ? { ...m, content: text } : m)),
                }));
              })
              .catch(() => undefined);
          }
          return;
        }
        case Ev.MessageFailed:
          flushDelta();
          setConv(sid, (cv) => ({
            ...cv,
            messages: cv.messages.map((m) =>
              m.id === ev.data.messageId ? { ...m, status: 'failed', error: ev.data.error } : m,
            ),
          }));
          return;
        case Ev.ChatStatus:
          setConv(sid, (cv) => ({
            ...cv,
            chat: {
              state: ev.data.state,
              ...(typeof ev.data.note === 'string' ? { note: ev.data.note } : {}),
            },
          }));
          return;
        default:
          console.debug('[session] unknown event kind', (ev as { kind: string }).kind); // C.01-R18
      }
    },
    approvalEvent(ev) {
      const d = ev.data as { approvalId?: Ulid; id?: Ulid };
      const aid = d.approvalId ?? d.id;
      if (aid === undefined) return;
      if (ev.kind === Ev.ApprovalResolved) {
        removeApproval(aid);
        return;
      }
      if (ev.kind !== Ev.ApprovalRequested) return;
      void c
        .get<Approval>(`/approvals/${aid}`)
        .then((a) => {
          const cur = s.getState().approvals;
          if (cur.byId.has(aid)) return;
          setApprovals(cur.groups, new Map(cur.byId).set(aid, a));
          emitDiff({ runStarted: [], runEnded: [], approvalAdded: [aid], approvalRemoved: [] });
        })
        .catch(() => undefined);
    },
    estopEvent(ev) {
      const cur = s.getState().estop;
      const runId = ev.runId;
      const d = ev.data as { scope?: string };
      const global = d.scope === undefined || d.scope === 'global';
      if (ev.kind === Ev.EstopTriggered) {
        setEstop(
          global ? { ...cur, global: true } : { ...cur, runIds: [...new Set([...cur.runIds, runId])] },
        );
      } else if (ev.kind === Ev.EstopReleased) {
        setEstop(
          global ? { ...cur, global: false } : { ...cur, runIds: cur.runIds.filter((r) => r !== runId) },
        );
      }
    },
    openConversation,
    closeConversation(sid) {
      pendingDelta.delete(sid);
      const m = new Map(s.getState().conversations);
      m.delete(sid);
      s.setState({ conversations: m });
    },
    setCurrent(sid) {
      s.setState({ currentId: sid });
    },
    async resyncConversation(sid, full) {
      if (full) return openConversation(sid);
      const streaming = (conv(sid)?.messages ?? []).filter((m) => m.status === 'streaming');
      await Promise.all(
        streaming.map(async (m) => {
          const fresh = await c.get<Message>(`/sessions/${sid}/messages/${m.id}`);
          setConv(sid, (cv) => ({ ...cv, messages: upsertMsg(cv.messages, fresh) }));
        }),
      );
    },
    applyActivity(snap) {
      if (snap === null) {
        s.setState({ activity: { ...s.getState().activity, status: 'error' } });
        return;
      }
      const prevIds = new Set(prevRuns.map((r) => r.runId));
      const nextIds = new Set(snap.runs.map((r) => r.runId));
      const oldApprovals = s.getState().approvals.byId;
      const byId = new Map<Ulid, Approval>();
      for (const g of snap.groups) for (const a of g.items) byId.set(a.id, a);
      const diff: ActivityDiff = {
        runStarted: snap.runs.filter((r) => !prevIds.has(r.runId)),
        runEnded: prevRuns.filter((r) => !nextIds.has(r.runId)),
        approvalAdded: [...byId.keys()].filter((id) => !oldApprovals.has(id)),
        approvalRemoved: [...oldApprovals.keys()].filter((id) => !byId.has(id)),
      };
      prevRuns = snap.runs;
      s.setState({
        activity: { bySession: snap.bySession, at: now(), status: 'ok' },
        approvals: { groups: snap.groups, byId },
      });
      emitDiff(diff);
      setEstop(snap.estop);
    },
    setActivityRefresher(fn) {
      refresher = fn;
    },
    refreshSessionMetadata: refreshMeta,
    invalidateSessionMetadata: invalidateMeta,
  };

  return {
    store: { getState: s.getState, subscribe: s.subscribe, actions },
    ingest,
    dispose() {
      disposed = true;
      for (const g of gens.values()) {
        g.idle?.r(); // 释放等待写入的 worker，令其以 disposed 结束
        g.idle = null;
      }
      for (const { t } of locTimers.values()) clearTimeout(t);
      locTimers.clear();
      if (graphMetaTimer) clearTimeout(graphMetaTimer);
      listeners.clear();
    },
  };
}
