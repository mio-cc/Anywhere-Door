// W.03.04 §4、§5、§6.3、§6.5：运行的实时投影。普通对象，不是 zustand 状态（W.03.04 §7）。
import {
  Ev,
  NodeState as NS,
  type EventOf,
  type Iter,
  type Loc,
  type NodeState,
  type NodeStateRow,
  type RunEvent,
  type Ulid,
} from '@/lib/protocol';
import type { Scope } from './types';

export type ExecState = {
  key: string;
  nodeId: Ulid;
  loc: Loc;
  state: NodeState;
  attempt: number;
  seq: number;
  pct?: number;
  note?: string;
  sub?: string;
  pool?: { name: string; waiting: number };
  approvalId?: Ulid;
  activeOuts?: readonly string[];
  error?: { class: string; code: string; message: string; retryable: boolean };
  startedAt?: string;
  endedAt?: string;
};
export type LiveDelta =
  | { kind: 'node'; nodeId: Ulid; key: string }
  | { kind: 'flow'; edgeId: Ulid }
  | { kind: 'pools' }
  | { kind: 'reset' };
export type ScopeStatus = 'idle' | 'running' | 'waiting' | 'failed' | 'done';
export type PoolRow = { name: string; used: number; cap: number; queued: number };
export type LiveRun = {
  stateOf(nodeId: Ulid): ExecState | undefined;
  execsOf(nodeId: Ulid): readonly ExecState[];
  footOf(nodeId: Ulid): { done: number; total: number; round?: { cur: number; max: number } } | undefined;
  scopeStatus(scope: Scope): ScopeStatus;
  pools(): readonly PoolRow[];
  subscribe(fn: (batch: readonly LiveDelta[]) => void): () => void;
  all(): Iterable<ExecState>;
};
/** 只给 run store 用的写入口。 */
export type LiveWriter = {
  /** 处理一条投影相关的事件；返回投影是否变化（W.03.04 §6.3）。 */
  apply(ev: RunEvent): boolean;
  /** 用 GET /runs/{id}/nodes 的行整体替换投影，发 reset（§6.2 第 2 步）。 */
  fill(rows: readonly NodeStateRow[]): void;
  /** 清空投影，发 reset（§6.2 第 1 步）。 */
  reset(): void;
};

// C.06.05-R5：容器迭代按 round、event、fan 写，不写 attempt
function scopeIter(it: Iter | undefined): string {
  if (it === undefined) return '';
  const p: string[] = [];
  if (it.round !== undefined) p.push(`r${String(it.round)}`);
  if (it.event !== undefined) p.push(`e${String(it.event)}`);
  if (it.fan !== undefined) p.push(`f${String(it.fan)}`);
  return p.join('.');
}

/** C.06.05-R5 的规范化执行键：`<node_id>|<scope>:<iter>|…|[f<N>.]a<attempt>`。 */
export function execKeyOf(loc: Loc): string {
  let k: string = loc.nodeId;
  for (const s of loc.scopes ?? []) k += `|${s.nodeId}:${scopeIter(s.iter)}`;
  const it = loc.iter;
  const fan = it?.fan !== undefined ? `f${String(it.fan)}.` : '';
  return `${k}|${fan}a${String(it?.attempt ?? 1)}`;
}

type Cat = 'failed' | 'waiting' | 'running' | 'done';
function catOf(s: NodeState): Cat | null {
  switch (s) {
    case NS.Failed:
      return 'failed';
    case NS.Waiting:
      return 'waiting';
    case NS.Running:
    case NS.Queued:
      return 'running';
    case NS.Done:
    case NS.Cached:
    case NS.Skipped:
    case NS.Cancelled:
      return 'done';
    default:
      return null; // idle 不计数
  }
}
const TERMINAL: ReadonlySet<NodeState> = new Set([NS.Done, NS.Cached, NS.Skipped, NS.Cancelled, NS.Failed]);

function scopesOf(loc: Loc): Scope[] {
  const out: Scope[] = ['root'];
  for (const s of loc.scopes ?? []) out.push(s.nodeId);
  return out;
}
const str = (v: unknown): string | undefined => (typeof v === 'string' ? v : undefined);

export function createLiveRun(): { live: LiveRun; writer: LiveWriter } {
  let execs = new Map<string, ExecState>();
  let byNode = new Map<Ulid, string[]>();
  let rounds = new Map<Ulid, { cur: number; max: number }>();
  // 每个节点最新一次执行计入的类别与所在层；每层各类别计数
  let contrib = new Map<Ulid, { cat: Cat; scopes: Scope[] }>();
  let counts = new Map<Scope, Record<Cat, number>>();
  let poolRows: readonly PoolRow[] = [];
  const subs = new Set<(b: readonly LiveDelta[]) => void>();

  function emit(d: LiveDelta): void {
    const batch = [d];
    for (const f of subs) {
      try {
        f(batch);
      } catch (e) {
        console.error('[runLive] subscriber threw', e);
      }
    }
  }

  function bump(scopes: readonly Scope[], cat: Cat, n: number): void {
    for (const s of scopes) {
      let c = counts.get(s);
      if (c === undefined) {
        c = { failed: 0, waiting: 0, running: 0, done: 0 };
        counts.set(s, c);
      }
      c[cat] += n;
    }
  }

  function latest(nodeId: Ulid): ExecState | undefined {
    const keys = byNode.get(nodeId);
    if (keys === undefined) return undefined;
    let best: ExecState | undefined;
    for (const k of keys) {
      const e = execs.get(k);
      if (e !== undefined && (best === undefined || e.seq >= best.seq)) best = e;
    }
    return best;
  }

  // 节点最新执行变化后，重算它对各层计数的贡献（§6.5）
  function recount(nodeId: Ulid): void {
    const old = contrib.get(nodeId);
    if (old !== undefined) bump(old.scopes, old.cat, -1);
    const e = latest(nodeId);
    const cat = e === undefined ? null : catOf(e.state);
    if (e === undefined || cat === null) {
      contrib.delete(nodeId);
      return;
    }
    const scopes = scopesOf(e.loc);
    bump(scopes, cat, 1);
    contrib.set(nodeId, { cat, scopes });
  }

  function upsert(key: string, nodeId: Ulid, loc: Loc, seq: number): ExecState {
    let e = execs.get(key);
    if (e === undefined) {
      e = { key, nodeId, loc, state: NS.Idle, attempt: loc.iter?.attempt ?? 1, seq };
      execs.set(key, e);
      const ks = byNode.get(nodeId);
      if (ks === undefined) byNode.set(nodeId, [key]);
      else ks.push(key);
    }
    return e;
  }

  function onState(ev: EventOf<'node.state'>, loc: Loc): void {
    const d = ev.data;
    const key = execKeyOf(loc);
    const e = upsert(key, loc.nodeId, loc, ev.seq);
    const prev = e.state;
    // from 不对时也以 to 为准（C.07-R5 由后端处理）
    e.state = d.to;
    e.attempt = d.attempt;
    e.seq = ev.seq;
    if (prev === NS.Queued && d.to !== NS.Queued) delete e.pool;
    if (d.to === NS.Waiting && d.approvalId !== undefined) e.approvalId = d.approvalId;
    else delete e.approvalId;
    if (d.to === NS.Done && Array.isArray(d.activeOuts))
      e.activeOuts = d.activeOuts.filter((x): x is string => typeof x === 'string');
    if (d.to === NS.Failed && d.error !== undefined) e.error = { ...d.error };
    else if (d.to === NS.Queued || d.to === NS.Running) delete e.error;
    if (d.to === NS.Running && e.startedAt === undefined) e.startedAt = ev.ts;
    if (TERMINAL.has(d.to)) e.endedAt = ev.ts;
    else delete e.endedAt;
    recount(loc.nodeId);
    emit({ kind: 'node', nodeId: loc.nodeId, key });
  }

  function touch(loc: Loc, seq: number, f: (e: ExecState) => void): void {
    const key = execKeyOf(loc);
    const e = upsert(key, loc.nodeId, loc, seq);
    f(e);
    emit({ kind: 'node', nodeId: loc.nodeId, key });
  }

  function clear(): void {
    execs = new Map();
    byNode = new Map();
    rounds = new Map();
    contrib = new Map();
    counts = new Map();
    poolRows = [];
  }

  const writer: LiveWriter = {
    apply(ev) {
      const loc = ev.loc;
      switch (ev.kind) {
        case Ev.NodeState:
          if (loc === undefined) {
            console.error('[runLive] node.state without loc', ev.seq);
            return false;
          }
          onState(ev, loc);
          return true;
        case Ev.NodeProgress:
          if (loc === undefined) return false;
          touch(loc, ev.seq, (e) => {
            const d = ev.data;
            if (d.pct !== undefined) e.pct = d.pct;
            const note = str(d.note);
            const sub = str(d.sub);
            if (note !== undefined) e.note = note;
            if (sub !== undefined) e.sub = sub;
          });
          return true;
        case Ev.NodeThrottled:
          if (loc === undefined) return false;
          touch(loc, ev.seq, (e) => {
            e.pool = { name: str(ev.data.pool) ?? '', waiting: ev.data.waiting };
          });
          return true;
        case Ev.LoopRound:
          if (loc === undefined) return false;
          rounds.set(loc.nodeId, { cur: ev.data.round, max: ev.data.max });
          emit({ kind: 'node', nodeId: loc.nodeId, key: execKeyOf(loc) });
          return true;
        case Ev.PoolUsage: {
          const p = ev.data.pools;
          poolRows = Array.isArray(p) ? (p as PoolRow[]).map((x) => ({ ...x })) : [];
          emit({ kind: 'pools' });
          return true;
        }
        case Ev.EdgeFlow:
          emit({ kind: 'flow', edgeId: ev.data.edgeId });
          return false; // 不存，不触发 tick
        default:
          return false;
      }
    },
    fill(rows) {
      clear();
      const nodes = new Set<Ulid>();
      for (const r of rows) {
        const key = r.execKey;
        const e: ExecState = {
          key,
          nodeId: r.nodeId,
          loc: r.loc,
          state: r.state,
          attempt: r.attempt,
          seq: r.lastSeq,
        };
        if (r.progress !== undefined) e.pct = r.progress;
        if (r.error !== undefined) e.error = { ...r.error };
        if (r.startedAt !== undefined) e.startedAt = r.startedAt;
        if (r.endedAt !== undefined) e.endedAt = r.endedAt;
        execs.set(key, e);
        const ks = byNode.get(r.nodeId);
        if (ks === undefined) byNode.set(r.nodeId, [key]);
        else ks.push(key);
        nodes.add(r.nodeId);
      }
      for (const n of nodes) recount(n);
      emit({ kind: 'reset' });
    },
    reset() {
      clear();
      emit({ kind: 'reset' });
    },
  };

  const live: LiveRun = {
    stateOf: latest,
    execsOf(nodeId) {
      const out: ExecState[] = [];
      for (const k of byNode.get(nodeId) ?? []) {
        const e = execs.get(k);
        if (e !== undefined) out.push(e);
      }
      return out.sort((a, b) => a.seq - b.seq);
    },
    footOf(nodeId) {
      const keys = byNode.get(nodeId);
      const round = rounds.get(nodeId);
      if (keys === undefined && round === undefined) return undefined;
      let done = 0;
      for (const k of keys ?? []) {
        const e = execs.get(k);
        if (e !== undefined && TERMINAL.has(e.state)) done += 1;
      }
      const f: { done: number; total: number; round?: { cur: number; max: number } } = {
        done,
        total: keys?.length ?? 0,
      };
      if (round !== undefined) f.round = { ...round };
      return f;
    },
    scopeStatus(scope) {
      const c = counts.get(scope);
      if (c === undefined) return 'idle';
      if (c.failed > 0) return 'failed';
      if (c.waiting > 0) return 'waiting';
      if (c.running > 0) return 'running';
      if (c.done > 0) return 'done';
      return 'idle';
    },
    pools: () => poolRows,
    subscribe(fn) {
      subs.add(fn);
      return () => {
        subs.delete(fn);
      };
    },
    all: () => execs.values(),
  };
  return { live, writer };
}
