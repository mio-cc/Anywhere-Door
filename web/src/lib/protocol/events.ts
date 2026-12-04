// 三种 SSE 流的订阅与续传（W.04.02）：fetch 读流、解析、fromWire、按 seq 去重、断线重连、resync / shutdown。
// 不缓存事件内容，只保存 lastSeq（W.04.02 §7）。
import type { StreamClient, StreamSpec, StreamState } from '@/state/deps';
import { ApiError } from './client';
import { ErrCode, Ev, SseControl } from './generated/consts';
import { RunStatus } from './generated/types';
import type { WireTypeName } from './generated/wire';
import { fromWire } from './mapping';
import type { Connectivity } from './offline';
import { createSseParser, type SseFrame } from './sse';
import type { ApiErrorCode } from './types';

const API_PREFIX = '/api/v1';
const DEFAULT_WATCHDOG_MS = 35000;
const DEFAULT_BACKOFF_MS: readonly number[] = [500, 1000, 2000, 4000, 8000, 10000];
const WAKE_STALE_MS = 20000;
const WATCHDOG_TICK_MS = 5000;
const TERMINAL: ReadonlySet<string> = new Set([RunStatus.Done, RunStatus.Failed, RunStatus.Cancelled]);
const WIRE: Readonly<Record<StreamSpec['kind'], WireTypeName>> = {
  session: 'SessionEvent',
  graph: 'GraphEvent',
  run: 'RunEvent',
};

type OpenInfo = { graphVersion?: number; reconnected: boolean };
type Handlers = {
  onEvent(ev: unknown): void;
  onResync(): void;
  onOpen?(info: OpenInfo): void;
  onState?(s: StreamState): void;
  onError?(err: ApiError): void;
};

type Conn = {
  spec: StreamSpec;
  h: Handlers;
  lastSeq: number;
  attempt: number;
  state: StreamState;
  ending: boolean;
  abort: AbortController | null;
  reader: ReadableStreamDefaultReader<string> | null;
  lastByteAt: number;
  opened: boolean;
  resyncPending: boolean;
  noSince: boolean;
  timer: ReturnType<typeof setTimeout> | undefined;
  dead: boolean;
};

type WireEvent = { seq?: unknown; kind?: unknown; data?: unknown };

// 连接已关闭或已被新连接顶替（函数调用不参与 TS 收窄，await 之后要重新判断）
function stale(c: Conn, ac: AbortController): boolean {
  return c.dead || c.abort !== ac;
}

function streamUrl(c: Conn): string {
  const s = c.spec;
  const id = encodeURIComponent(s.id);
  if (s.kind === 'graph') return `${API_PREFIX}/graphs/${id}/stream?branch=${encodeURIComponent(s.branch)}`;
  const base =
    s.kind === 'session' ? `${API_PREFIX}/sessions/${id}/stream` : `${API_PREFIX}/runs/${id}/events`;
  return c.lastSeq > 0 && !c.noSince ? `${base}?since=${String(c.lastSeq)}` : base;
}

function isTerminal(data: unknown): boolean {
  if (typeof data !== 'object' || data === null) return false;
  const to = (data as { to?: unknown }).to;
  return typeof to === 'string' && TERMINAL.has(to);
}

async function toApiError(res: Response): Promise<ApiError> {
  const fallback: ApiErrorCode = res.status === 404 ? ErrCode.NotFound : ErrCode.Forbidden;
  let code: ApiErrorCode = fallback;
  let message = `HTTP ${String(res.status)}`;
  let requestId: string | undefined;
  try {
    const body = (await res.json()) as {
      error?: { code?: unknown; message?: unknown; request_id?: unknown };
    };
    const e = body.error;
    if (e !== undefined) {
      if (typeof e.code === 'string') code = e.code as ApiErrorCode;
      if (typeof e.message === 'string') message = e.message;
      if (typeof e.request_id === 'string') requestId = e.request_id;
    }
  } catch {
    // 响应体不是 JSON：用状态码对应的错误码
  }
  return new ApiError({ status: res.status, code, message, requestId });
}

export function createStreamClient(o: {
  net: Connectivity;
  fetch?: typeof fetch;
  now?: () => number;
  watchdogMs?: number;
  backoffMs?: readonly number[];
}): StreamClient & { openCount(): number; dispose(): void } {
  const net = o.net;
  const fetchFn: typeof fetch = o.fetch ?? ((input, init) => fetch(input, init));
  const now = o.now ?? (() => Date.now());
  const watchdogMs = o.watchdogMs ?? DEFAULT_WATCHDOG_MS;
  const backoff = o.backoffMs !== undefined && o.backoffMs.length > 0 ? o.backoffMs : DEFAULT_BACKOFF_MS;
  const conns = new Map<StreamSpec['kind'], Conn>();
  let watchdog: ReturnType<typeof setInterval> | undefined;

  function call(f: () => void): void {
    try {
      f();
    } catch (e) {
      console.error('[stream] callback threw', e);
    }
  }

  function setState(c: Conn, s: StreamState): void {
    if (c.state === s) return;
    c.state = s;
    call(() => c.h.onState?.(s));
  }

  function syncWatchdog(): void {
    if (conns.size > 0 && watchdog === undefined) {
      watchdog = setInterval(tick, WATCHDOG_TICK_MS);
    } else if (conns.size === 0 && watchdog !== undefined) {
      clearInterval(watchdog);
      watchdog = undefined;
    }
  }

  // 断开当前连接（不报告、不回调）
  function drop(c: Conn): void {
    if (c.timer !== undefined) {
      clearTimeout(c.timer);
      c.timer = undefined;
    }
    const ac = c.abort;
    const rd = c.reader;
    c.abort = null;
    c.reader = null;
    ac?.abort();
    rd?.cancel().catch(() => undefined);
  }

  function remove(c: Conn): void {
    c.dead = true;
    if (conns.get(c.spec.kind) === c) conns.delete(c.spec.kind);
    syncWatchdog();
  }

  // 不会再重连
  function end(c: Conn): void {
    if (c.dead) return;
    drop(c);
    remove(c);
    c.state = 'ended';
    call(() => c.h.onState?.('ended'));
  }

  function retry(c: Conn): void {
    if (c.dead) return;
    if (net.state() === 'closed') {
      end(c);
      return;
    }
    setState(c, 'connecting');
    const base = backoff[Math.min(c.attempt, backoff.length - 1)] ?? 10000;
    const delay = base * (0.8 + 0.4 * Math.random());
    c.attempt += 1;
    c.timer = setTimeout(() => {
      c.timer = undefined;
      void connect(c);
    }, delay);
  }

  function fail(c: Conn): void {
    drop(c);
    net.reportFailure('stream');
    retry(c);
  }

  function frame(c: Conn, f: SseFrame): void {
    if (f.event === SseControl.Resync) {
      // B.05.02 第 3 步：不是故障，不报告连接状态；立即只收实时
      drop(c);
      c.resyncPending = true;
      c.noSince = true;
      void connect(c);
      return;
    }
    if (f.event === SseControl.Shutdown) {
      drop(c);
      net.reportFailure('shutdown');
      retry(c);
      return;
    }
    let raw: unknown;
    try {
      raw = JSON.parse(f.data);
    } catch {
      console.warn('[stream] skipped non-JSON frame', f.event);
      return;
    }
    const ev = fromWire<WireEvent>(WIRE[c.spec.kind], raw);
    if (c.spec.kind === 'graph') {
      if (f.id !== undefined) {
        const n = Number(f.id);
        if (Number.isFinite(n) && n > c.lastSeq) c.lastSeq = n;
      }
    } else {
      const seq = typeof ev.seq === 'number' ? ev.seq : 0;
      if (seq > 0) {
        if (seq <= c.lastSeq) return;
        c.lastSeq = seq;
      }
    }
    try {
      c.h.onEvent(ev);
    } catch (e) {
      console.error('[stream] onEvent threw', e);
    }
    if (c.spec.kind === 'run' && ev.kind === Ev.RunStatus && isTerminal(ev.data)) c.ending = true;
  }

  async function read(c: Conn, ac: AbortController, body: ReadableStream<Uint8Array>): Promise<void> {
    const parser = createSseParser(
      (f) => {
        if (!c.dead && c.abort === ac) frame(c, f);
      },
      () => {
        c.lastByteAt = now();
      },
    );
    const reader = body
      .pipeThrough(new TextDecoderStream() as unknown as ReadableWritablePair<string, Uint8Array>)
      .getReader();
    c.reader = reader;
    try {
      for (;;) {
        const r = await reader.read();
        if (stale(c, ac)) return;
        if (r.done) break;
        parser(r.value);
      }
    } catch {
      if (stale(c, ac)) return;
      fail(c);
      return;
    }
    if (stale(c, ac)) return;
    if (c.ending) {
      end(c);
      return;
    }
    fail(c);
  }

  async function connect(c: Conn): Promise<void> {
    if (c.dead) return;
    if (net.state() === 'closed') {
      end(c);
      return;
    }
    const ac = new AbortController();
    c.abort = ac;
    c.lastByteAt = now();
    let res: Response;
    try {
      res = await fetchFn(streamUrl(c), {
        headers: { Accept: 'text/event-stream' },
        credentials: 'same-origin',
        cache: 'no-store',
        signal: ac.signal,
      });
    } catch {
      if (stale(c, ac)) return;
      fail(c);
      return;
    }
    if (stale(c, ac)) return;
    const ct = res.headers.get('Content-Type') ?? '';
    if (res.status === 200 && ct.startsWith('text/event-stream') && res.body !== null) {
      net.reportOk();
      c.attempt = 0;
      setState(c, 'open');
      const info: OpenInfo = { reconnected: c.opened };
      if (c.spec.kind === 'graph') {
        const gv = Number(res.headers.get('X-Graph-Version') ?? NaN);
        if (Number.isFinite(gv)) info.graphVersion = gv;
      }
      c.opened = true;
      const resync = c.resyncPending;
      c.resyncPending = false;
      c.noSince = false;
      call(() => c.h.onOpen?.(info));
      if (resync) {
        call(() => {
          c.h.onResync();
        });
      }
      if (stale(c, ac)) return;
      await read(c, ac, res.body);
      return;
    }
    if (res.status === 401) {
      net.reportUnauthorized();
      end(c);
      return;
    }
    if (res.status === 404 || res.status === 403) {
      const err = await toApiError(res);
      if (stale(c, ac)) return;
      call(() => c.h.onError?.(err));
      end(c);
      return;
    }
    // 其他 4xx、5xx：服务还在
    drop(c);
    net.reportOk();
    retry(c);
  }

  function tick(): void {
    const t = now();
    for (const c of [...conns.values()]) {
      if (c.abort !== null && t - c.lastByteAt > watchdogMs) fail(c);
    }
  }

  function wake(): void {
    if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return;
    const t = now();
    for (const c of [...conns.values()]) {
      if (c.abort !== null && t - c.lastByteAt > WAKE_STALE_MS) {
        drop(c);
        void connect(c);
      }
    }
  }

  const offOnline = net.onOnline(() => {
    for (const c of [...conns.values()]) {
      if (c.timer !== undefined) {
        clearTimeout(c.timer);
        c.timer = undefined;
        void connect(c);
      }
    }
  });
  const offState = net.subscribe((s) => {
    if (s === 'closed') for (const c of [...conns.values()]) end(c);
  });
  if (typeof document !== 'undefined') document.addEventListener('visibilitychange', wake);
  if (typeof window !== 'undefined') window.addEventListener('pageshow', wake);

  return {
    open(spec, handlers) {
      const old = conns.get(spec.kind);
      if (old !== undefined) end(old);
      const c: Conn = {
        spec,
        h: handlers,
        lastSeq: spec.kind === 'graph' ? 0 : (spec.since ?? 0),
        attempt: 0,
        state: 'connecting',
        ending: false,
        abort: null,
        reader: null,
        lastByteAt: now(),
        opened: false,
        resyncPending: false,
        noSince: false,
        timer: undefined,
        dead: false,
      };
      conns.set(spec.kind, c);
      syncWatchdog();
      call(() => c.h.onState?.('connecting'));
      void connect(c);
      return {
        close(): void {
          if (c.dead) return;
          drop(c);
          remove(c);
        },
        lastSeq: () => c.lastSeq,
      };
    },
    openCount: () => conns.size,
    dispose(): void {
      for (const c of [...conns.values()]) {
        drop(c);
        remove(c);
      }
      offOnline();
      offState();
      if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', wake);
      if (typeof window !== 'undefined') window.removeEventListener('pageshow', wake);
    },
  };
}
