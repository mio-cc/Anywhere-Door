import { describe, expect, test } from 'vitest';
import {
  ApiError,
  NetError,
  fromWire,
  type Graph,
  type GraphEvent,
  type Op,
  type Ulid,
} from '@/lib/protocol';
import { fromDoc, type GraphModel } from '@/state/graphModel';
import type { GraphWriter, SyncState } from '@/state/graphStore';
import type { RestClient } from '@/state/deps';
import type { UiStoreApi } from '@/state/uiStore';
import { createQueue } from './queue';
import { bgKey, park, reclaim, unloadArmed } from './registry';
import type { ConflictState, DispatchResult } from './types';

const P = '01JD8X3Q5V7W9Y2Z4A6B8C0D';
const N1 = `${P}1E`;
const wire = {
  id: '01JDGRAPH0000000000000000A',
  schema_version: '1.0',
  version: 10,
  branch: 'main',
  title: 't',
  packages: [],
  mandates: [],
  meta: {
    created_at: '2026-11-23T05:00:00.000Z',
    updated_at: '2026-11-23T05:00:00.000Z',
    created_by: { kind: 'user', id: 'local' },
  },
  root: { nodes: [{ id: N1, type: 'Agent', pos: { x: 0, y: 0 } }], edges: [] },
};
const doc = (): Graph => fromWire<Graph>('Graph', wire);
let n = 0;
const op = (kind: string, payload: unknown, extra: object = {}): Op =>
  fromWire<Op>('Op', { id: `${P}${String(10 + (n++ % 80)).padStart(2, '0')}`, kind, payload, ...extra });
const setP = (key: string, to: unknown, extra: object = {}) => op('set_param', { node: N1, key, to }, extra);
const tick = () => new Promise((r) => setTimeout(r, 0));

type Call = { path: string; body: { baseVersion: number; ops: Op[] }; key: string | undefined };
function setup(responses: ((c: Call) => Promise<unknown>)[] = []) {
  const calls: Call[] = [];
  let inflight = 0;
  let maxInflight = 0;
  const gets: string[] = [];
  const client = {
    post: async (path: string, body: Call['body'], o?: { idempotencyKey?: string }) => {
      const c = { path, body, key: o?.idempotencyKey };
      calls.push(c);
      inflight++;
      maxInflight = Math.max(maxInflight, inflight);
      try {
        const f = responses.shift();
        return await (f
          ? f(c)
          : Promise.resolve({
              applied: body.ops.map((x) => x.id),
              diags: [],
              idMap: {},
              rebased: false,
              version: 11,
            }));
      } finally {
        inflight--;
      }
    },
    get: (path: string, q?: { sinceVersion?: number }) => {
      gets.push(`${path}?${String(q?.sinceVersion ?? '')}`);
      if (path.endsWith('/ops'))
        return Promise.resolve({ items: [11, 12].map((v) => ({ version: v, op: setP('g', v) })) });
      return Promise.resolve(doc());
    },
  } as unknown as RestClient;
  let net: 'online' | 'down' = 'online';
  const subs: ((s: { net: string }) => void)[] = [];
  const ui = {
    getState: () => ({ net }),
    subscribe: (f: (s: { net: string }) => void) => {
      subs.push(f);
      return () => subs.splice(subs.indexOf(f), 1);
    },
  } as unknown as UiStoreApi;
  const st: { model: GraphModel | null; sync: SyncState; sources: string[]; loads: number } = {
    model: null,
    sync: { pending: 0, state: 'idle' },
    sources: [],
    loads: 0,
  };
  const writer: GraphWriter = {
    load: () => {
      st.loads++;
    },
    commit: (m, c) => {
      st.model = m;
      st.sources.push(c.source);
    },
    confirm: () => undefined,
    setSync: (s) => {
      st.sync = s;
    },
    fail: () => undefined,
  };
  const notes: string[] = [];
  let conflict: ConflictState = null;
  const q = createQueue({
    graphId: 'G1' as unknown as Ulid,
    branch: 'main',
    writer,
    client,
    ui,
    confirmed: fromDoc(doc()),
    confirmedVersion: 10,
    notify: (k) => notes.push(k),
    setConflict: (c) => {
      conflict = c;
    },
    sleep: () => Promise.resolve(),
  });
  const setNet = (v: 'online' | 'down') => {
    net = v;
    for (const f of [...subs]) f({ net: v });
  };
  return { q, calls, gets, st, notes, conflict: () => conflict, maxInflight: () => maxInflight, setNet };
}
const applied = (version: number, o: Op): GraphEvent =>
  ({ kind: 'op.applied', data: { version, op: o } }) as unknown as GraphEvent;
const param = (m: GraphModel | null, k: string) => m?.nodes.get(N1 as Ulid)?.params?.[k];

describe('queue', () => {
  test('W05-T1 乐观与回声', async () => {
    const s = setup();
    const o = setP('a', 1);
    const p = s.q.enqueue([o]);
    expect(param(s.st.model, 'a')).toBe(1);
    expect(s.st.sync.pending).toBe(1);
    await tick();
    expect(s.st.sync.state).toBe('saving');
    s.q.ingestRemote(applied(11, o));
    expect(await p).toEqual({ status: 'applied', version: 11 });
    expect(s.st.sync).toEqual({ pending: 0, state: 'idle' });
  });

  test('W05-T2 回声先到', async () => {
    const o = setP('a', 1);
    const box: { s?: ReturnType<typeof setup> } = {};
    const s = setup([
      () => {
        box.s?.q.ingestRemote(applied(11, o));
        return Promise.resolve({ applied: [o.id], diags: [], idMap: {}, rebased: false, version: 11 });
      },
    ]);
    box.s = s;
    const r = await s.q.enqueue([o]);
    expect(r).toEqual({ status: 'applied', version: 11 });
    expect(param(s.st.model, 'a')).toBe(1);
  });

  test('W05-T3 串行与 base_version', async () => {
    const s = setup([
      () => Promise.resolve({ applied: [], diags: [], idMap: {}, rebased: false, version: 11 }),
      () => Promise.resolve({ applied: [], diags: [], idMap: {}, rebased: false, version: 12 }),
    ]);
    void s.q.enqueue([setP('a', 1)]);
    void s.q.enqueue([setP('b', 1)]);
    void s.q.enqueue([setP('c', 1)]);
    for (let i = 0; i < 10; i++) await tick();
    expect(s.maxInflight()).toBe(1);
    expect(s.calls[1]?.body.baseVersion).toBe(11);
  });

  test('W05-T4 回滚', async () => {
    const s = setup([() => Promise.reject(new ApiError({ status: 403, code: 'node_locked', message: 'x' }))]);
    const r = await s.q.enqueue([setP('a', 1)]);
    expect(r.status).toBe('rejected');
    expect(param(s.st.model, 'a')).toBeUndefined();
    expect(s.st.sources.at(-1)).toBe('rollback');
    expect(s.notes).toContain('ops.nodeLocked');
  });

  test('W05-T6/T7 队列侧：合并重提与冲突', async () => {
    const remote = { version: 11, op: setP('b', 2) };
    const s = setup([
      () =>
        Promise.reject(
          new ApiError({
            status: 409,
            code: 'graph_conflict',
            message: '',
            details: { head: 11, missedOps: [remote] },
          }),
        ),
    ]);
    const r = await s.q.enqueue([setP('a', 1)]);
    expect(r.status).toBe('merged');
    expect(s.calls[1]?.key).not.toBe(s.calls[0]?.key);
    expect(s.calls[1]?.body.baseVersion).toBe(11);
    expect(s.notes).toContain('ops.merged');

    const clash = { version: 11, op: setP('a', 2, { actor: { kind: 'model', id: 'm' } }) };
    const c = setup([
      () =>
        Promise.reject(
          new ApiError({
            status: 409,
            code: 'graph_conflict',
            message: '',
            details: { head: 11, missedOps: [clash] },
          }),
        ),
    ]);
    const pr = c.q.enqueue([setP('a', 1)]);
    for (let i = 0; i < 10; i++) await tick();
    expect(c.conflict()?.items).toEqual([expect.objectContaining({ mine: 1, theirs: 2, theirsBy: 'model' })]);
    expect(c.st.sync.state).toBe('conflict');
    c.q.resolveConflict('theirs');
    expect(await pr).toEqual({ status: 'dropped', reason: 'theirs' });
    expect(param(c.st.model, 'a')).toBe(2);
  });

  test('W05-T9 幂等重试', async () => {
    const s = setup([
      () => {
        s.setNet('down');
        return Promise.reject(new NetError('network'));
      },
    ]);
    const p = s.q.enqueue([setP('a', 1)]);
    await tick();
    expect(s.calls.length).toBe(1);
    s.setNet('online');
    for (let i = 0; i < 10; i++) await tick();
    expect(s.calls.length).toBe(2);
    expect(s.calls[1]?.key).toBe(s.calls[0]?.key);
    void p;

    const err = () => Promise.reject(new ApiError({ status: 503, code: 'internal', message: 'x' }));
    const f = setup([err, err, err, err]);
    expect((await f.q.enqueue([setP('a', 1)])).status).toBe('rejected');
    expect(f.calls.length).toBe(4);
  });

  test('W05-T10 202 提议', async () => {
    const s = setup([() => Promise.resolve({ proposalId: `${P}7M` })]);
    const r: DispatchResult = await s.q.enqueue([setP('a', 1)]);
    expect(r).toEqual({ status: 'proposal', proposalId: `${P}7M` });
    expect(param(s.st.model, 'a')).toBeUndefined();
    expect(s.notes).toContain('ops.proposed');
  });

  test('W05-T11 缺口补齐', async () => {
    const s = setup();
    s.q.ingestRemote(applied(13, setP('x', 13)));
    for (let i = 0; i < 10; i++) await tick();
    expect(s.gets[0]).toBe('/graphs/G1/ops?10');
    expect(param(s.st.model, 'x')).toBe(13);
    expect(param(s.st.model, 'g')).toBe(12);
    s.q.ingestRemote(applied(12, setP('g', 99)));
    expect(param(s.st.model, 'g')).toBe(12);
  });

  test('W05-T12 onStreamOpen', async () => {
    const s = setup();
    s.q.onStreamOpen({ graphVersion: 12 });
    for (let i = 0; i < 10; i++) await tick();
    expect(s.gets[0]).toBe('/graphs/G1/ops?10');
    const r = setup();
    r.q.onStreamOpen({ graphVersion: 1510 });
    for (let i = 0; i < 10; i++) await tick();
    expect(r.st.loads).toBe(1);
  });

  test('W05-T5 依赖撤回', async () => {
    const s = setup();
    s.setNet('down');
    const p = s.q.enqueue([
      op('connect', {
        edge: { id: `${P}88`, from: { node: N1, port: 'out' }, to: { node: N1, port: 'in' } },
      }),
    ]);
    await tick();
    s.q.ingestRemote(applied(11, op('remove_nodes', { ids: [N1] })));
    expect(await p).toEqual({ status: 'dropped', reason: 'dependency' });
    expect(s.notes).toContain('ops.dependencyDropped');
  });

  test('W05-T20 释放与接回', async () => {
    const added: string[] = [];
    const removed: string[] = [];
    const g = globalThis as unknown as { window?: unknown };
    g.window = {
      addEventListener: (k: string) => added.push(k),
      removeEventListener: (k: string) => removed.push(k),
    };
    try {
      const s = setup();
      s.setNet('down');
      void s.q.enqueue([setP('a', 1)]);
      await tick();
      const key = bgKey('G1', 'main');
      park(key, s.q.dispose(), () => undefined);
      expect(unloadArmed()).toBe(true);
      expect(added).toEqual(['beforeunload']);
      const t = setup();
      const rest = reclaim(key);
      expect(rest.length).toBe(1);
      expect(unloadArmed()).toBe(false);
      expect(removed).toEqual(['beforeunload']);
      t.q.adopt(rest);
      for (let i = 0; i < 10; i++) await tick();
      expect(t.calls.length).toBe(1);
    } finally {
      delete g.window;
    }
  });

  test('W05-T13 coalesced', async () => {
    const s = setup();
    const mv = op('move_nodes', { moves: [{ id: N1, to: { x: 1, y: 1 } }] });
    s.q.ingestRemote(applied(11, mv));
    s.q.ingestRemote({
      kind: 'op.coalesced',
      data: { version: 11, opId: mv.id, to: { moves: [{ id: N1, to: { x: 5, y: 5 } }] } },
    } as unknown as GraphEvent);
    expect(s.st.model?.nodes.get(N1 as Ulid)?.pos).toEqual({ x: 5, y: 5 });
    s.q.ingestRemote({
      kind: 'op.coalesced',
      data: { version: 11, opId: `${P}99`, to: {} },
    } as unknown as GraphEvent);
    for (let i = 0; i < 10; i++) await tick();
    expect(s.st.loads).toBe(1);
  });
});
