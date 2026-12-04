// @vitest-environment jsdom
// 原因（W.12 §6.2）：W0402-T11 需要控制 document.visibilityState 并派发 visibilitychange 事件。
import { afterEach, describe, expect, test, vi } from 'vitest';
import { expectConsole, useFakeTime } from '@tests/kit';
import type { NetState } from '@/state/uiStore';
import { createStreamClient } from './events';
import { Ev, SseControl } from './generated/consts';
import type { Connectivity } from './offline';
import { newUlid } from './ulid';

type E = { seq: number; kind: string; runId?: string; causeSeq?: number; data?: Record<string, unknown> };
type Ctl = { res: Response; push(s: string): void; end(): void };
type FakeTime = ReturnType<typeof useFakeTime>;

const RUN = newUlid();

function stream(headers: Record<string, string> = {}): Ctl {
  let ctrl: ReadableStreamDefaultController<Uint8Array> | undefined;
  let closed = false;
  const body = new ReadableStream<Uint8Array>({
    start(c) {
      ctrl = c;
    },
  });
  const enc = new TextEncoder();
  return {
    res: new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream', ...headers } }),
    push(s) {
      if (!closed) ctrl?.enqueue(enc.encode(s));
    },
    end() {
      if (closed) return;
      closed = true;
      ctrl?.close();
    },
  };
}

function env(seq: number, kind: string = Ev.NodeState, data: unknown = {}): string {
  const e = { seq, kind, run_id: RUN, cause_seq: 3, at: '2026-01-15T02:00:00Z', data };
  return `event: ${kind}\nid: ${String(seq)}\ndata: ${JSON.stringify(e)}\n\n`;
}

function jsonRes(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

function setVisibility(value: DocumentVisibilityState): void {
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => value });
  document.dispatchEvent(new Event('visibilitychange'));
}

async function flush(t: FakeTime): Promise<void> {
  for (let i = 0; i < 3; i++) {
    for (let j = 0; j < 30; j++) await Promise.resolve();
    await t.advance(0);
  }
}

const live: { dispose(): void }[] = [];
afterEach(() => {
  for (const s of live.splice(0)) s.dispose();
  vi.restoreAllMocks();
});

function useFixture(respond?: (n: number) => Response | Error | undefined, headers?: Record<string, string>) {
  const t = useFakeTime();
  const calls: string[] = [];
  const signals: AbortSignal[] = [];
  const streams: Ctl[] = [];
  const rec = { ok: 0, fail: [] as string[], unauth: 0 };
  const online = new Set<() => void>();
  const state: NetState = 'online';
  const net: Connectivity = {
    state: () => state,
    subscribe: () => () => undefined,
    onOnline: (fn) => {
      online.add(fn);
      return () => {
        online.delete(fn);
      };
    },
    whenOnline: () => Promise.resolve(),
    reportOk: () => {
      rec.ok += 1;
    },
    reportFailure: (s) => {
      rec.fail.push(s);
    },
    reportUnauthorized: () => {
      rec.unauth += 1;
    },
    dispose: () => undefined,
  };
  const fetchFn: typeof fetch = (input, init) => {
    calls.push(typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url);
    if (init?.signal) signals.push(init.signal);
    const r = respond?.(calls.length);
    if (r instanceof Error) return Promise.reject(r);
    if (r !== undefined) return Promise.resolve(r);
    const s = stream(headers);
    streams.push(s);
    return Promise.resolve(s.res);
  };
  const sc = createStreamClient({ net, fetch: fetchFn });
  live.push(sc);
  const goOnline = (): void => {
    for (const f of online) f();
  };
  return { t, sc, calls, signals, streams, rec, goOnline };
}

function hs(onEvent?: (e: E) => void) {
  const log: string[] = [];
  const evs: E[] = [];
  return {
    log,
    evs,
    h: {
      onEvent: (e: unknown) => {
        evs.push(e as E);
        onEvent?.(e as E);
      },
      onResync: () => {
        log.push('resync');
      },
      onOpen: (i: { graphVersion?: number; reconnected: boolean }) => {
        log.push(`open:${JSON.stringify(i)}`);
      },
      onState: (s: string) => {
        log.push(`state:${s}`);
      },
      onError: (e: { code: string }) => {
        log.push(`error:${e.code}`);
      },
    },
  };
}

function last<T>(a: readonly T[]): T | undefined {
  return a[a.length - 1];
}

describe('W.04.02 SSE 订阅与续传', () => {
  test('W0402-T2 映射与回调', async () => {
    const { t, sc, streams } = useFixture();
    const { h, evs } = hs();
    sc.open({ kind: 'run', id: RUN }, h);
    await flush(t);
    streams[0]?.push(env(1, Ev.NodeState, { node_id: 'n1', params: { foo_bar: 1 } }));
    await flush(t);
    expect(evs).toHaveLength(1);
    expect(evs[0]?.runId).toBe(RUN);
    expect(evs[0]?.causeSeq).toBe(3);
    expect(evs[0]?.data?.['params']).toEqual({ foo_bar: 1 });
  });

  test('W0402-T3 去重', async () => {
    const { t, sc, streams } = useFixture();
    const { h, evs } = hs();
    const hd = sc.open({ kind: 'run', id: RUN }, h);
    await flush(t);
    for (const s of [5, 6, 6, 0, 4, 7, 0]) streams[0]?.push(env(s));
    await flush(t);
    expect(evs.map((e) => e.seq)).toEqual([5, 6, 0, 7, 0]);
    expect(hd.lastSeq()).toBe(7);
  });

  test('W0402-T4 续传', async () => {
    const { t, sc, calls, streams } = useFixture();
    const { h, log } = hs();
    sc.open({ kind: 'run', id: RUN }, h);
    await flush(t);
    streams[0]?.push(env(57));
    streams[0]?.end();
    await flush(t);
    expect(calls).toHaveLength(1);
    await t.advance(600);
    await flush(t);
    expect(calls[1]).toBe(`/api/v1/runs/${RUN}/events?since=57`);
    expect(last(log)).toBe('open:{"reconnected":true}');
  });

  test('W0402-T5 图协同流', async () => {
    const { t, sc, calls, streams } = useFixture(undefined, { 'X-Graph-Version': '42' });
    const { h, log } = hs();
    sc.open({ kind: 'graph', id: RUN, branch: 'main' }, h);
    await flush(t);
    expect(log).toContain('open:{"reconnected":false,"graphVersion":42}');
    streams[0]?.push(env(43, Ev.OpApplied));
    streams[0]?.end();
    await flush(t);
    await t.advance(600);
    await flush(t);
    expect(calls[1]).toBe(`/api/v1/graphs/${RUN}/stream?branch=main`);
    expect(calls[1]).not.toContain('since');
  });

  test('W0402-T6 resync', async () => {
    const { t, sc, calls, signals, streams, rec } = useFixture();
    const { h, log } = hs();
    sc.open({ kind: 'run', id: RUN, since: 10 }, h);
    await flush(t);
    expect(calls[0]).toContain('since=10');
    streams[0]?.push(`event: ${SseControl.Resync}\ndata: {}\n\n`);
    await flush(t);
    expect(signals[0]?.aborted).toBe(true);
    expect(calls[1]).toBe(`/api/v1/runs/${RUN}/events`);
    expect(log.slice(-2)).toEqual(['open:{"reconnected":true}', 'resync']);
    expect(rec.fail).toEqual([]);
  });

  test('W0402-T7 终态', async () => {
    const a = useFixture();
    const ha = hs();
    a.sc.open({ kind: 'run', id: RUN }, ha.h);
    await flush(a.t);
    a.streams[0]?.push(env(9, Ev.RunStatus, { from: 'running', to: 'done' }));
    a.streams[0]?.end();
    await flush(a.t);
    await a.t.advance(20000);
    expect(a.calls).toHaveLength(1);
    expect(last(ha.log)).toBe('state:ended');

    const hb = hs();
    a.sc.open({ kind: 'run', id: RUN }, hb.h);
    await flush(a.t);
    a.streams[1]?.end();
    await flush(a.t);
    await a.t.advance(600);
    await flush(a.t);
    expect(a.calls).toHaveLength(3);
  });

  test('W0402-T8 状态码', async () => {
    const u = useFixture(() => jsonRes(401, { error: { code: 'unauthorized', message: 'x' } }));
    const hu = hs();
    u.sc.open({ kind: 'run', id: RUN }, hu.h);
    await flush(u.t);
    await u.t.advance(20000);
    expect(u.rec.unauth).toBe(1);
    expect(u.calls).toHaveLength(1);
    expect(last(hu.log)).toBe('state:ended');

    const n = useFixture(() => jsonRes(404, { error: { code: 'not_found', message: 'x', request_id: 'R' } }));
    const hn = hs();
    n.sc.open({ kind: 'session', id: RUN }, hn.h);
    await flush(n.t);
    await n.t.advance(20000);
    expect(hn.log).toContain('error:not_found');
    expect(n.calls).toHaveLength(1);

    const f = useFixture((i) => (i === 1 ? jsonRes(503, {}) : undefined));
    const hf = hs();
    f.sc.open({ kind: 'run', id: RUN }, hf.h);
    await flush(f.t);
    expect(f.rec.ok).toBe(1);
    await f.t.advance(600);
    await flush(f.t);
    expect(f.calls).toHaveLength(2);
  });

  test.each([0, 1])('W0402-T9 退避（抖动 random=%s）', async (r) => {
    vi.spyOn(Math, 'random').mockReturnValue(r);
    const { t, sc, calls, goOnline } = useFixture(() => new TypeError('fetch failed'));
    sc.open({ kind: 'run', id: RUN }, hs().h);
    await flush(t);
    for (const d of [500, 1000, 2000, 4000, 8000, 10000, 10000]) {
      const wait = d * (0.8 + 0.4 * r);
      const n = calls.length;
      await t.advance(wait - 1);
      expect(calls.length).toBe(n);
      await t.advance(1);
      await flush(t);
      expect(calls.length).toBe(n + 1);
    }
    const n = calls.length;
    goOnline();
    await flush(t);
    expect(calls.length).toBe(n + 1);
  });

  test('W0402-T10 看门狗', async () => {
    const a = useFixture();
    a.sc.open({ kind: 'run', id: RUN }, hs().h);
    await flush(a.t);
    await a.t.advance(41000);
    await flush(a.t);
    expect(a.calls).toHaveLength(2);

    const b = useFixture();
    b.sc.open({ kind: 'session', id: RUN }, hs().h);
    await flush(b.t);
    for (let i = 0; i < 4; i++) {
      await b.t.advance(15000);
      b.streams[0]?.push(': ping\n');
      await flush(b.t);
    }
    expect(b.calls).toHaveLength(1);
  });

  test('W0402-T11 唤醒', async () => {
    const { t, sc, calls } = useFixture();
    sc.open({ kind: 'run', id: RUN }, hs().h);
    await flush(t);
    setVisibility('hidden');
    await t.advance(25000);
    expect(calls).toHaveLength(1);
    setVisibility('visible');
    await flush(t);
    expect(calls).toHaveLength(2);
  });

  test('W0402-T12 每种一条', async () => {
    const { t, sc, signals } = useFixture();
    const a = hs();
    sc.open({ kind: 'run', id: RUN }, a.h);
    await flush(t);
    sc.open({ kind: 'run', id: newUlid() }, hs().h);
    await flush(t);
    expect(signals[0]?.aborted).toBe(true);
    expect(last(a.log)).toBe('state:ended');
    sc.open({ kind: 'session', id: RUN }, hs().h);
    sc.open({ kind: 'graph', id: RUN, branch: 'main' }, hs().h);
    sc.open({ kind: 'run', id: newUlid() }, hs().h);
    expect(sc.openCount()).toBe(3);
  });

  test('W0402-T13 close', async () => {
    const { t, sc, streams } = useFixture();
    const { h, log, evs } = hs();
    const hd = sc.open({ kind: 'run', id: RUN }, h);
    await flush(t);
    const n = log.length;
    hd.close();
    streams[0]?.push(env(1));
    streams[0]?.end();
    await flush(t);
    await t.advance(60000);
    expect(evs).toEqual([]);
    expect(log).toHaveLength(n);
    expect(sc.openCount()).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
  });

  test('W0402-T14 回调异常', async () => {
    expectConsole('error', /onEvent/, 1);
    const { t, sc, streams } = useFixture();
    const { h, evs } = hs((e) => {
      if (e.seq === 2) throw new Error('boom');
    });
    sc.open({ kind: 'run', id: RUN }, h);
    await flush(t);
    for (const s of [1, 2, 3]) streams[0]?.push(env(s));
    await flush(t);
    expect(evs.map((e) => e.seq)).toEqual([1, 2, 3]);
  });

  test('W0402-T15 未知事件', async () => {
    const { t, sc, streams } = useFixture();
    const { h, evs } = hs();
    sc.open({ kind: 'run', id: RUN }, h);
    await flush(t);
    streams[0]?.push(env(1, 'foo.bar', { x: 1 }));
    await flush(t);
    expect(evs.map((e) => e.kind)).toEqual(['foo.bar']);
  });

  test('W0402-T16 shutdown', async () => {
    const { t, sc, calls, streams, rec } = useFixture();
    sc.open({ kind: 'run', id: RUN }, hs().h);
    await flush(t);
    streams[0]?.push(`event: ${SseControl.Shutdown}\ndata: {}\n\n`);
    await flush(t);
    expect(rec.fail).toEqual(['shutdown']);
    expect(calls).toHaveLength(1);
    await t.advance(600);
    await flush(t);
    expect(calls).toHaveLength(2);
  });
});
