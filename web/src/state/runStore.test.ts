import { afterEach, describe, expect, it, vi } from 'vitest';
import type { RunEvent, RunMeta, Ulid } from '@/lib/protocol';
import type { RestClient, StreamClient, StreamSpec } from './deps';
import type { LiveDelta } from './runLive';
import { createRunStore } from './runStore';

const U = (s: string): Ulid => s as unknown as Ulid;
const SES = U('01JDSES0000000000000000001');
const G = U('01JDNG00000000000000000001');
const A = U('01JDRVN000000000000000000A');
const B = U('01JDRVN000000000000000000B');
const C = U('01JDRVN000000000000000000C');
const N = U('01JDN0000000000000000000C1');

const meta = (id: Ulid, status = 'running'): RunMeta =>
  ({
    id,
    graphId: G,
    status,
    lastSeq: 0,
    costMicros: 0,
    no: 1,
    kind: 'run',
    branch: 'main',
    graphVersion: 1,
  }) as unknown as RunMeta;

function ev(seq: number, kind: string, data: Record<string, unknown> = {}, runId: Ulid = A): RunEvent {
  return {
    seq,
    ts: '2026-11-23T12:00:00.000Z',
    kind,
    actor: { kind: 'runtime', id: 'sched' },
    runId,
    loc: { nodeId: N, path: '根图/执行者' },
    data,
  } as unknown as RunEvent;
}

type Handlers = { onEvent(e: unknown): void; onResync(): void };
function make(
  o: { mode?: 'live' | 'snapshot'; seq?: number; post?: (p: string) => Promise<unknown>; runs?: Ulid[] } = {},
) {
  const seq = o.seq ?? 40;
  const runs = o.runs ?? [A];
  const get = vi.fn((path: string): Promise<unknown> => {
    if (path === '/runs') return Promise.resolve({ items: runs.map((r) => meta(r)) });
    const m = /^\/runs\/([^/]+)(\/nodes|\/view)?$/.exec(path);
    const id = U(m?.[1] ?? '');
    if (m?.[2] === '/nodes') return Promise.resolve({ seq, items: [] });
    if (m?.[2] === '/view')
      return Promise.resolve({
        meta: meta(id, 'done'),
        currentPath: [],
        pendingApprovals: 0,
        nodes: { seq, items: [] },
      });
    return Promise.resolve({ meta: meta(id), currentPath: [], pendingApprovals: 0 });
  });
  const post = vi.fn(o.post ?? (() => Promise.resolve({ runId: B })));
  const client = { get, post, getText: vi.fn() } as unknown as RestClient;
  const opened: { spec: StreamSpec; h: Handlers; close: ReturnType<typeof vi.fn> }[] = [];
  const streams = {
    open: vi.fn((spec: StreamSpec, h: Handlers) => {
      const close = vi.fn();
      opened.push({ spec, h, close });
      return { close, lastSeq: () => 0 };
    }),
  } as unknown as StreamClient;
  const onTerminal = vi.fn();
  const onRouted = vi.fn();
  const mode = o.mode ?? 'live';
  const r = createRunStore({
    sessionId: SES,
    graphId: G,
    branch: 'main',
    client,
    streams,
    mode,
    ...(mode === 'snapshot' ? { snapshot: { runId: A, atSeq: 5 } } : {}),
    onTerminal,
    onRouted,
  });
  return { ...r, get, post, opened, onTerminal, onRouted };
}
async function flush(): Promise<void> {
  for (let i = 0; i < 20; i += 1) await Promise.resolve();
}

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('runStore', () => {
  it('W0304-T4 重复与乱序', async () => {
    const { store, control } = make();
    await flush();
    control.ingest(ev(41, 'node.log', { level: 'info', msg: 'a', kv: {} }));
    control.ingest(ev(41, 'node.log', { level: 'info', msg: 'a', kv: {} }));
    control.ingest(ev(42, 'node.log', { level: 'info', msg: 'b', kv: {} }, B));
    expect(store.getState().current?.logs).toHaveLength(1);
    expect(store.getState().current?.lastSeq).toBe(41);
    control.dispose();
  });

  it('W0304-T5 tick 节流', async () => {
    vi.useFakeTimers();
    const { store, control } = make();
    await flush();
    vi.advanceTimersByTime(1000);
    let ticks = 0;
    store.subscribe((st, prev) => {
      if (st.tick !== prev.tick) ticks += 1;
    });
    let calls = 0;
    store.live.subscribe((b: readonly LiveDelta[]) => {
      calls += b.length > 0 ? 1 : 0;
    });
    for (let i = 0; i < 1000; i += 1) {
      control.ingest(ev(41 + i, 'node.progress', { pct: i / 1000 }));
      vi.advanceTimersByTime(1);
    }
    expect(ticks).toBeLessThanOrEqual(3);
    expect(calls).toBe(1000);
    control.dispose();
  });

  it('W0304-T6 只有一条流', async () => {
    const { store, control, opened } = make();
    control.attach();
    await flush();
    opened.length = 0;
    await store.actions.focus(A);
    await store.actions.focus(B);
    await store.actions.focus(C);
    expect(opened.map((x) => x.spec.id)).toEqual([A, B, C]);
    expect(opened[0]?.close).toHaveBeenCalled();
    expect(opened[1]?.close).toHaveBeenCalled();
    expect(opened[2]?.close).not.toHaveBeenCalled();
    control.dispose();
  });

  it('W0304-T7 快照与续传', async () => {
    const { control, get, opened } = make();
    control.attach();
    await flush();
    expect(get).toHaveBeenCalledWith(`/runs/${A}/nodes`);
    expect(opened[0]?.spec).toEqual({ kind: 'run', id: A, since: 40 });
    control.ingest(ev(41, 'node.progress', { pct: 0.1 }));
    control.detach();
    expect(opened[0]?.close).toHaveBeenCalled();
    control.attach();
    expect(opened[1]?.spec).toEqual({ kind: 'run', id: A, since: 41 });
    control.dispose();
  });

  it('W0304-T8 resync', async () => {
    const { store, control, get, opened } = make();
    control.attach();
    await flush();
    const deltas: string[] = [];
    store.live.subscribe((b) => {
      for (const d of b) deltas.push(d.kind);
    });
    const before = get.mock.calls.filter((c) => c[0] === `/runs/${A}/nodes`).length;
    opened[0]?.h.onResync();
    await flush();
    expect(get.mock.calls.filter((c) => c[0] === `/runs/${A}/nodes`).length).toBe(before + 1);
    expect(deltas[0]).toBe('reset');
    expect(opened[0]?.close).not.toHaveBeenCalled();
    control.dispose();
  });

  it('W0304-T9 终态', async () => {
    const { store, control, onTerminal } = make();
    await flush();
    await store.actions.loadList({ range: 'session' });
    control.ingest(ev(41, 'run.status', { from: 'running', to: 'done', cause: 'ok' }));
    expect(store.getState().current?.stream).toBe('ended');
    expect(onTerminal).toHaveBeenCalledTimes(1);
    expect(store.getState().list.items.find((m) => m.id === A)?.status).toBe('done');
    control.dispose();
  });

  it('W0304-T10 启动失败', async () => {
    for (const status of [423, 422, 503]) {
      const { store, control } = make({
        post: () => Promise.reject(Object.assign(new Error('x'), { status })),
      });
      await flush();
      await expect(store.actions.start()).rejects.toMatchObject({ status });
      expect(store.getState().currentId).toBe(A);
      control.dispose();
    }
  });

  it('W0304-T11 交回路由', async () => {
    const { store, control, onRouted } = make();
    await flush();
    const before = store.getState().current;
    control.ingest(ev(41, 'approval.requested', { approvalId: U('01JDAP00000000000000000001') }));
    control.ingest(ev(42, 'estop.triggered', { scope: 'run' }));
    control.ingest(ev(0, 'orch.tool_call', { tool: 't', ok: true }));
    expect(onRouted).toHaveBeenCalledTimes(3);
    const after = store.getState().current;
    expect({ ...after, lastSeq: 0 }).toEqual({ ...before, lastSeq: 0 });
    expect(store.live.stateOf(N)).toBeUndefined();
    control.dispose();
  });

  it('W0304-T12 日志上限', async () => {
    const { store, control } = make();
    await flush();
    for (let i = 1; i <= 2100; i += 1)
      control.ingest(ev(40 + i, 'node.log', { level: 'info', msg: String(i), kv: {} }));
    const logs = store.getState().current?.logs ?? [];
    expect(logs).toHaveLength(2000);
    expect(logs[0]?.msg).toBe('101');
    expect(logs[1999]?.msg).toBe('2100');
    control.dispose();
  });

  it('W0304-T13 快照模式', async () => {
    const { store, control, get, opened } = make({ mode: 'snapshot' });
    await flush();
    expect(get).toHaveBeenCalledWith(`/runs/${A}/view`, { atSeq: 5 });
    control.attach();
    expect(opened).toHaveLength(0);
    expect(store.getState().current?.stream).toBe('off');
    control.dispose();
  });
});
