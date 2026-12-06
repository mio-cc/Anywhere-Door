// W.05 §5.1、§6.1–§6.7：Op 队列（乐观应用、串行提交、回声、409 合并、缺口补齐）。
import type { GraphEvent, Op, OpRecord, OpsApplied, OpsProposed, Ulid } from '@/lib/protocol';
import { apiPath, fromWire, isApiError, isNetError, newUlid, type Graph } from '@/lib/protocol';
import type { GraphModel } from '@/state/graphModel';
import { fromDoc } from '@/state/graphModel';
import type { GraphWriter } from '@/state/graphStore';
import type { RestClient } from '@/state/deps';
import type { UiStoreApi } from '@/state/uiStore';
import { applyOp, ApplyError, isOptimistic, type ApplyOpts, type Touched } from './apply';
import { classify } from './merge';
import type { ConflictItem, ConflictState, DispatchResult } from './types';

export type Entry = {
  id: string;
  ops: Op[];
  optimistic: boolean;
  state: 'queued' | 'inflight' | 'acked' | 'conflict';
  idemKey: Ulid;
  echoed: Set<Ulid>;
  attempts: number;
  ackedVersion?: number;
  coalesceKey?: string;
  resolve: (r: DispatchResult) => void;
  // 冲突时记下分类，供 resolveConflict 用
  classes?: Map<Ulid, 'keep' | 'same' | 'gone' | 'clash'>;
};

export type QueueDeps = {
  graphId: Ulid;
  branch: string;
  writer: GraphWriter;
  client: RestClient;
  ui: UiStoreApi;
  confirmed: GraphModel;
  confirmedVersion: number;
  applyOpts?: () => ApplyOpts;
  notify(textKey: string, vars?: Record<string, string>): void;
  setConflict(c: ConflictState): void;
  sleep?: (ms: number) => Promise<void>;
};

const GAP_RELOAD = 1000;
const RECENT_MAX = 500;
const sleepDefault = (ms: number): Promise<void> => new Promise((r) => setTimeout(r, ms));
// 入队时已填 id（§6.1 第 1 步）；服务端回声的 Op 也总带 id
const oid = (op: Op): Ulid => op.id as Ulid;
const emptyTouched = (): Touched => ({
  nodes: new Set(),
  edges: new Set(),
  notes: new Set(),
  scopes: new Set(),
});

export function createQueue(d: QueueDeps) {
  let confirmed = d.confirmed;
  let confirmedVersion = d.confirmedVersion;
  let ackVersion = d.confirmedVersion;
  let entries: Entry[] = [];
  const recent = new Map<Ulid, Op>();
  let buffer: { version: number; op: Op }[] = [];
  let running = false;
  let disposed = false;
  let seq = 0;
  const flushWaiters: (() => void)[] = [];
  const echoWaiters: { ids: Set<Ulid>; got: Op[]; done(ops: Op[]): void }[] = [];
  const sleep = d.sleep ?? sleepDefault;
  const opts = (): ApplyOpts => d.applyOpts?.() ?? {};

  const pendingOps = (): number => entries.reduce((n, e) => n + e.ops.length, 0);
  const setSync = (): void => {
    const state = entries.some((e) => e.state === 'conflict')
      ? 'conflict'
      : entries.length > 0 && d.ui.getState().net !== 'online'
        ? 'offline'
        : entries.length > 0
          ? 'saving'
          : 'idle';
    d.writer.setSync({ pending: pendingOps(), state });
    if (entries.every((e) => e.state === 'conflict')) for (const w of flushWaiters.splice(0)) w();
  };

  // §6.4：显示的图 = confirmed + 乐观条目依次重放
  const render = (
    source: 'local' | 'remote' | 'rollback',
    extra?: { touched?: Touched; actor?: Op['actor']; groupId?: Ulid; opIds?: Ulid[] },
  ): void => {
    let m = confirmed;
    const touched = extra?.touched ?? emptyTouched();
    const dropped: Entry[] = [];
    for (const e of entries) {
      if (!e.optimistic) continue;
      try {
        let next = m;
        for (const op of e.ops) {
          const r = applyOp(next, op, opts());
          next = r.next;
          for (const k of ['nodes', 'edges', 'notes', 'scopes'] as const)
            for (const x of r.touched[k]) (touched[k] as Set<unknown>).add(x);
        }
        m = next;
      } catch (err) {
        if (!(err instanceof ApplyError)) throw err;
        if (e.state === 'queued') dropped.push(e);
      }
    }
    if (dropped.length > 0) {
      entries = entries.filter((e) => !dropped.includes(e));
      for (const e of dropped) e.resolve({ status: 'dropped', reason: 'dependency' });
      d.notify('ops.dependencyDropped', { n: String(dropped.length) });
    }
    const change: Parameters<GraphWriter['commit']>[1] = { source, full: false, ...touched };
    if (extra?.actor !== undefined) change.actor = extra.actor;
    if (extra?.groupId !== undefined) change.groupId = extra.groupId;
    if (extra?.opIds !== undefined) change.opIds = extra.opIds;
    d.writer.commit(m, change);
    setSync();
  };

  const finish = (e: Entry, r: DispatchResult, source: 'local' | 'rollback' = 'local'): void => {
    entries = entries.filter((x) => x !== e);
    e.resolve(r);
    render(source);
    if (entries.length === 0) for (const w of flushWaiters.splice(0)) w();
  };

  const remember = (op: Op): void => {
    recent.set(oid(op), op);
    while (recent.size > RECENT_MAX) {
      const k = recent.keys().next();
      if (k.done === true) break;
      recent.delete(k.value);
    }
  };

  // §6.7：服务端的 Op 是权威的
  const applyConfirmed = (version: number, op: Op): void => {
    if (version <= confirmedVersion) return;
    try {
      confirmed = applyOp(confirmed, op, opts()).next;
    } catch (err) {
      if (!(err instanceof ApplyError)) throw err;
    }
    confirmedVersion = version;
    remember(op);
    d.writer.confirm(version);
    for (const w of echoWaiters) if (w.ids.has(oid(op))) w.got.push(op);
    for (const w of echoWaiters.filter((x) => x.got.length === x.ids.size)) {
      echoWaiters.splice(echoWaiters.indexOf(w), 1);
      w.done(w.got);
    }
    const owner = entries.find((e) => e.ops.some((o) => o.id === op.id));
    if (owner !== undefined) {
      owner.echoed.add(oid(op));
      if (owner.echoed.size === owner.ops.length && owner.state === 'acked') {
        finish(owner, { status: 'applied', version: owner.ackedVersion ?? version });
        return;
      }
    }
    render(
      owner !== undefined ? 'local' : 'remote',
      owner !== undefined
        ? undefined
        : {
            ...(op.actor !== undefined ? { actor: op.actor } : {}),
            ...(op.groupId !== undefined ? { groupId: op.groupId } : {}),
            opIds: [oid(op)],
          },
    );
  };

  const fillGap = async (): Promise<void> => {
    const upto = buffer.length > 0 ? Math.min(...buffer.map((b) => b.version)) : Infinity;
    if (upto !== Infinity && upto - confirmedVersion > GAP_RELOAD) return reload();
    const page = await d.client.get<{ items: OpRecord[] }>(apiPath`/graphs/${d.graphId}/ops`, {
      branch: d.branch,
      sinceVersion: confirmedVersion,
    });
    for (const r of page.items) if (r.version < upto) applyConfirmed(r.version, r.op);
    const held = buffer.sort((a, b) => a.version - b.version);
    buffer = [];
    for (const b of held) applyConfirmed(b.version, b.op);
  };

  const reload = async (): Promise<void> => {
    const doc = await d.client.get<Graph & { registryHash?: string }>(apiPath`/graphs/${d.graphId}`, {
      branch: d.branch,
    });
    confirmed = fromDoc(doc);
    confirmedVersion = doc.version;
    recent.clear();
    d.writer.load(doc, { registryHash: doc.registryHash ?? '', diags: [] });
    for (const e of entries.filter(
      (x) => x.state === 'acked' && (x.ackedVersion ?? Infinity) <= doc.version,
    )) {
      entries = entries.filter((x) => x !== e);
      e.resolve({ status: 'applied', version: e.ackedVersion ?? doc.version });
    }
    render('local');
  };

  const ingestRemote = (ev: GraphEvent): void => {
    if (ev.kind === 'op.applied') {
      const { version, op } = ev.data;
      if (version <= confirmedVersion) return;
      if (version > confirmedVersion + 1) {
        buffer.push({ version, op });
        void fillGap();
        return;
      }
      applyConfirmed(version, op);
    } else if (ev.kind === 'op.coalesced') {
      const { opId, to } = ev.data as { opId: Ulid; to: unknown };
      const old = recent.get(opId);
      if (old === undefined) {
        void reload();
        return;
      }
      const op = { ...old, payload: to } as Op;
      recent.set(opId, op);
      confirmed = applyOp(confirmed, op, opts()).next;
      render('remote', { opIds: [opId] });
    }
  };

  const onStreamOpen = (info: { graphVersion?: number }): void => {
    const v = info.graphVersion;
    if (v === undefined) return;
    if (v < confirmedVersion || v - confirmedVersion > GAP_RELOAD) void reload();
    else if (v > confirmedVersion) void fillGap();
  };

  const waitOnline = (): Promise<void> =>
    new Promise((res) => {
      if (d.ui.getState().net === 'online') {
        res();
        return;
      }
      const off = d.ui.subscribe((s) => {
        if (s.net === 'online') {
          off();
          res();
        }
      });
    });

  // §6.6
  const on409 = (e: Entry, details: { head: number; missedOps: OpRecord[] }): void => {
    for (const r of details.missedOps) applyConfirmed(r.version, r.op);
    confirmedVersion = Math.max(confirmedVersion, details.head);
    const missed = details.missedOps.map((r) => r.op);
    const classes = new Map(e.ops.map((op) => [oid(op), classify(op, missed, confirmed)] as const));
    e.classes = classes;
    const vals = [...classes.values()];
    if (vals.includes('clash')) {
      e.state = 'conflict';
      const items: ConflictItem[] = e.ops
        .filter((op) => classes.get(oid(op)) === 'clash')
        .map((op) => {
          const p = op.payload as { node?: Ulid; key?: string; to?: unknown };
          const theirs = missed.find((m) => (m.payload as { node?: Ulid }).node === p.node);
          const item: ConflictItem = {
            target: {
              field:
                op.kind === 'set_param'
                  ? 'param'
                  : op.kind === 'set_label'
                    ? 'label'
                    : op.kind === 'set_tags'
                      ? 'tags'
                      : 'other',
            },
            mine: p.to,
            theirs: (theirs?.payload as { to?: unknown } | undefined)?.to,
            theirsBy: theirs?.actor?.kind ?? 'user',
          };
          if (p.node !== undefined) item.target.node = p.node;
          if (p.key !== undefined) item.target.key = p.key;
          return item;
        });
      d.setConflict({ entryId: e.id, items });
      render('local');
      return;
    }
    resubmit(e, ['same', 'gone'], vals.includes('gone'));
  };

  const resubmit = (e: Entry, drop: readonly string[], hadGone: boolean): void => {
    const keep = e.ops.filter((op) => !drop.includes(e.classes?.get(oid(op)) ?? 'keep'));
    if (keep.length === 0) {
      const onlySame = [...(e.classes?.values() ?? [])].every((c) => c === 'same');
      finish(
        e,
        onlySame
          ? { status: 'merged', version: confirmedVersion }
          : { status: 'dropped', reason: drop.includes('clash') ? 'theirs' : 'gone' },
      );
      return;
    }
    e.ops = keep;
    e.idemKey = newUlid();
    e.state = 'queued';
    e.attempts = 0;
    (e as Entry & { merged?: boolean; gone?: boolean }).merged = true;
    (e as Entry & { gone?: boolean }).gone = hadGone;
    render('local');
    void loop();
  };

  const rollback = (e: Entry, r: DispatchResult): void => {
    finish(e, r, 'rollback');
  };

  const submit = async (e: Entry): Promise<void> => {
    e.state = 'inflight';
    setSync();
    const body = {
      branch: d.branch,
      baseVersion: Math.max(confirmedVersion, ackVersion),
      ops: e.ops,
      ...(e.ops[0]?.groupId !== undefined ? { groupId: e.ops[0].groupId } : {}),
    };
    try {
      const res = await d.client.post<OpsApplied | (OpsProposed & { proposalId?: Ulid })>(
        apiPath`/graphs/${d.graphId}/ops`,
        body,
        { idempotencyKey: e.idemKey },
      );
      if ('proposalId' in res) {
        d.notify('ops.proposed');
        finish(e, { status: 'proposal', proposalId: res.proposalId });
        return;
      }
      const ok = res;
      e.state = 'acked';
      e.ackedVersion = ok.version;
      ackVersion = Math.max(ackVersion, ok.version);
      const merged = (e as Entry & { merged?: boolean }).merged === true;
      if (merged) d.notify((e as Entry & { gone?: boolean }).gone === true ? 'ops.mergedGone' : 'ops.merged');
      if (e.echoed.size >= e.ops.length || ok.version <= confirmedVersion)
        finish(e, { status: merged ? 'merged' : 'applied', version: ok.version });
      else {
        if (merged) {
          const resolve = e.resolve;
          e.resolve = (r) => {
            resolve(r.status === 'applied' ? { status: 'merged', version: r.version } : r);
          };
        }
        setSync();
      }
    } catch (err) {
      if (isNetError(err)) {
        e.state = 'queued';
        setSync();
        await waitOnline();
        return;
      }
      if (!isApiError(err)) throw err;
      const code = err.code as string;
      if (err.status === 409 && code === 'graph_conflict') {
        const det = err.details as { head: number; missedOps?: OpRecord[] } | undefined;
        on409(e, { head: det?.head ?? confirmedVersion, missedOps: det?.missedOps ?? [] });
        return;
      }
      if (err.status === 429 || err.status >= 500) {
        e.attempts += 1;
        if (err.status >= 500 && e.attempts > 3) {
          d.notify('ops.serverError');
          rollback(e, { status: 'rejected', error: err });
          return;
        }
        e.state = 'queued';
        await sleep(err.status === 429 ? (err.retryAfterMs ?? 1000) : 1000 * 2 ** (e.attempts - 1));
        return;
      }
      if (err.status === 401) {
        disposed = true;
        return;
      }
      if (code === 'node_locked') d.notify('ops.nodeLocked');
      else if (code === 'idempotency_mismatch') d.notify('ops.serverError');
      else if (code !== 'estopped') d.notify('ops.rejected', { message: err.message });
      rollback(e, { status: 'rejected', error: err });
    }
  };

  // §6.5：同一时刻只有一个提交在途
  const loop = async (): Promise<void> => {
    if (running || disposed) return;
    running = true;
    try {
      for (;;) {
        if (entries.some((e) => e.state === 'conflict')) break;
        const e = entries.find((x) => x.state === 'queued');
        if (e === undefined) break;
        if (d.ui.getState().net !== 'online') {
          setSync();
          await waitOnline();
        }
        await submit(e);
      }
    } finally {
      running = false;
    }
  };

  const enqueue = (ops: Op[], coalesceKey?: string): Promise<DispatchResult> => {
    // §6.5 第 5 步：同一手势排队中的条目只留最新一条
    if (coalesceKey !== undefined) {
      const q = entries.find((e) => e.state === 'queued' && e.coalesceKey === coalesceKey);
      if (q !== undefined) {
        q.ops = ops;
        render('local');
        return new Promise((res) => {
          const prev = q.resolve;
          q.resolve = (r) => {
            prev(r);
            res(r);
          };
        });
      }
    }
    return new Promise((resolve) => {
      const e: Entry = {
        id: String(++seq),
        ops,
        optimistic: ops.every((o) => isOptimistic(o.kind)),
        state: 'queued',
        idemKey: newUlid(),
        echoed: new Set(),
        attempts: 0,
        resolve,
      };
      if (coalesceKey !== undefined) e.coalesceKey = coalesceKey;
      entries.push(e);
      render('local');
      void loop();
    });
  };

  const resolveConflict = (pick: 'mine' | 'theirs'): void => {
    const e = entries.find((x) => x.state === 'conflict');
    if (e === undefined) return;
    d.setConflict(null);
    resubmit(e, pick === 'mine' ? ['same', 'gone'] : ['clash', 'same', 'gone'], false);
  };

  return {
    enqueue,
    ingestRemote,
    onStreamOpen,
    reload,
    resolveConflict,
    pending: pendingOps,
    hasConflict: () => entries.some((e) => e.state === 'conflict'),
    entries: (): readonly Entry[] => entries,
    model: (): GraphModel => confirmed,
    flush: (): Promise<void> =>
      entries.every((e) => e.state === 'conflict')
        ? Promise.resolve()
        : new Promise<void>((r) => flushWaiters.push(r)),
    awaitEcho: (ids: readonly Ulid[], timeoutMs: number): Promise<readonly Op[]> =>
      new Promise((res) => {
        const have = ids.map((id) => recent.get(id)).filter((o): o is Op => o !== undefined);
        if (have.length === ids.length) {
          res(have);
          return;
        }
        const w = { ids: new Set(ids), got: have, done: res };
        echoWaiters.push(w);
        void sleep(timeoutMs).then(async () => {
          if (!echoWaiters.includes(w)) return;
          await fillGap();
          echoWaiters.splice(echoWaiters.indexOf(w), 1);
          res(w.got);
        });
      }),
    dispose: (): Entry[] => {
      disposed = true;
      return entries.filter((e) => e.state !== 'acked');
    },
    adopt: (rest: readonly Entry[]): void => {
      entries.push(
        ...rest.map((e) => ({ ...e, state: e.state === 'inflight' ? ('queued' as const) : e.state })),
      );
      render('local');
      void loop();
    },
  };
}
export type Queue = ReturnType<typeof createQueue>;
export { fromWire };
