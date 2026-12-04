import { afterEach, describe, expect, test, vi } from 'vitest';
import type { NetState } from '@/state/uiStore';
import { ApiError, NetError, apiPath, createRestClient, errorReport, isApiError, isNetError } from './client';
import type { Connectivity } from './offline';
import { isUlid, newUlid } from './ulid';

const BUILD = '1.0.0';

type Call = { url: string; init: RequestInit };
type Handler = (url: string, init: RequestInit, n: number) => Response | Error | Promise<Response>;

function jsonRes(status: number, body: unknown, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', ...headers },
  });
}

function at(calls: readonly Call[], i: number): Call {
  const c = calls[i];
  if (c === undefined) throw new Error(`no call #${String(i)}`);
  return c;
}

function hdr(c: Call, name: string): string | null {
  return new Headers(c.init.headers).get(name);
}

function reqBody(c: Call): unknown {
  return JSON.parse(c.init.body as string) as unknown;
}

function mk(handler: Handler, extra: Partial<Parameters<typeof createRestClient>[0]> = {}) {
  const calls: Call[] = [];
  const fetchFn: typeof fetch = (input, init) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
    const c: Call = { url, init: init ?? {} };
    calls.push(c);
    const r = handler(url, c.init, calls.length);
    return r instanceof Error ? Promise.reject(r) : Promise.resolve(r);
  };
  const rec = { ok: 0, fail: [] as string[], unauth: 0 };
  const net: Connectivity = {
    state: (): NetState => 'online',
    subscribe: () => () => undefined,
    onOnline: () => () => undefined,
    whenOnline: () => Promise.resolve(),
    reportOk: () => {
      rec.ok += 1;
    },
    reportFailure: (src) => {
      rec.fail.push(src);
    },
    reportUnauthorized: () => {
      rec.unauth += 1;
    },
    dispose: () => undefined,
  };
  const client = createRestClient({ net, buildVersion: BUILD, fetch: fetchFn, ...extra });
  return { client, calls, rec };
}

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('W.04.01 REST 客户端', () => {
  test('W0401-T1 地址与方法', async () => {
    const { client, calls } = mk(() => jsonRes(200, { items: [] }));
    const S = newUlid();
    await client.get('/runs', { sessionId: S, status: ['pending', 'running'] });
    expect(at(calls, 0).url).toBe(`/api/v1/runs?session_id=${S}&status=pending,running`);
    expect(at(calls, 0).init.method).toBe('GET');
    expect(at(calls, 0).init.credentials).toBe('same-origin');
    expect(at(calls, 0).init.cache).toBe('no-store');
    expect(hdr(at(calls, 0), 'Accept')).toBe('application/json');
    expect(hdr(at(calls, 0), 'Authorization')).toBeNull();
    await expect(client.get('/runs?x=1')).rejects.toThrow();
    expect(calls).toHaveLength(1);
  });

  test('W0401-T2 幂等键', async () => {
    const { client, calls } = mk(() => jsonRes(201, { graph: {}, registry_hash: 'h', diags: [] }));
    await client.post('/graphs', { title: 'a' });
    await client.post('/graphs', { title: 'b' });
    const k1 = hdr(at(calls, 0), 'Idempotency-Key');
    const k2 = hdr(at(calls, 1), 'Idempotency-Key');
    expect(k1 !== null && isUlid(k1)).toBe(true);
    expect(k2 !== null && isUlid(k2)).toBe(true);
    expect(k1).not.toBe(k2);
    const K = newUlid();
    await client.post('/graphs', { title: 'c' }, { idempotencyKey: K });
    expect(hdr(at(calls, 2), 'Idempotency-Key')).toBe(K);
    await client.patch('/graphs/x', { baseVersion: 1, title: 't' });
    await client.put('/sessions/x', {});
    await client.del('/graphs/x');
    for (const i of [3, 4, 5]) expect(hdr(at(calls, i), 'Idempotency-Key')).toBeNull();
  });

  test('W0401-T3 请求体映射', async () => {
    const { client, calls } = mk(() => jsonRes(200, {}));
    const U = newUlid();
    const N = newUlid();
    await client.post('/graphs/x/ops', {
      baseVersion: 3,
      branch: 'main',
      ops: [{ id: U, kind: 'set_param', payload: { node: N, key: 'max_rounds', to: { a_b: 1 } } }],
    });
    expect(hdr(at(calls, 0), 'Content-Type')).toBe('application/json; charset=utf-8');
    const b = reqBody(at(calls, 0)) as {
      base_version: number;
      ops: { payload: { key: string; to: Record<string, number> } }[];
    };
    expect(b.base_version).toBe(3);
    expect(b.ops[0]?.payload.key).toBe('max_rounds');
    expect(b.ops[0]?.payload.to).toEqual({ a_b: 1 });
  });

  test('W0401-T3b 未登记路径：键转换并保留开放对象键', async () => {
    const { client, calls } = mk(() => jsonRes(200, { foo_bar: 1, params: { x_y: 2 } }));
    const r = await client.post<{ fooBar: number; params: Record<string, number> }>('/extensions/x', {
      fooBar: 1,
      params: { a_b: 2 },
    });
    expect(reqBody(at(calls, 0))).toEqual({ foo_bar: 1, params: { a_b: 2 } });
    expect(r).toEqual({ fooBar: 1, params: { x_y: 2 } });
  });

  test('W0401-T4 响应映射', async () => {
    type GraphReadLike = { registryHash: string; diags: unknown[]; graph: { nodes: { params: unknown }[] } };
    const { client } = mk(() =>
      jsonRes(200, {
        graph: { nodes: [{ id: 'n', params: { max_rounds: 3 } }] },
        registry_hash: 'h',
        diags: [],
      }),
    );
    const r = await client.get<GraphReadLike>('/graphs/x');
    expect(r.registryHash).toBe('h');
    expect(r.diags).toEqual([]);
    expect(r.graph.nodes[0]?.params).toEqual({ max_rounds: 3 });
  });

  test('W0401-T4b 202 按 OpsProposed 映射', async () => {
    const { client } = mk(() => jsonRes(202, { proposal_id: 'P1' }));
    const r = await client.post<{ proposalId: string }>('/graphs/x/ops', {
      baseVersion: 1,
      branch: 'main',
      ops: [],
    });
    expect(r.proposalId).toBe('P1');
  });

  test('W0401-T5 错误', async () => {
    const U = newUlid();
    const R = newUlid();
    const { client } = mk(() =>
      jsonRes(409, {
        error: {
          code: 'graph_conflict',
          message: '版本冲突',
          details: { head: 5, missed_ops: [], conflicts: [{ op_id: U, object: 'node:x' }] },
          request_id: R,
        },
      }),
    );
    const e = await client
      .post('/graphs/x/ops', { baseVersion: 1, branch: 'main', ops: [] })
      .catch((x: unknown) => x);
    expect(e).toBeInstanceOf(ApiError);
    expect(isApiError(e)).toBe(true);
    expect(e).toMatchObject({
      status: 409,
      code: 'graph_conflict',
      message: '版本冲突',
      requestId: R,
      details: { head: 5, missedOps: [], conflicts: [{ opId: U, object: 'node:x' }] },
    });

    const html = mk(
      () => new Response('<html>bad gateway</html>', { status: 502, headers: { 'X-Request-Id': 'hdr-1' } }),
    );
    const e2 = await html.client.get('/runs').catch((x: unknown) => x);
    expect(e2).toMatchObject({ status: 502, code: 'internal', message: '', requestId: 'hdr-1' });
  });

  test('W0401-T6 429', async () => {
    const body = {
      error: { code: 'rate_limited', message: '慢点', details: { retry_after_ms: 1500 }, request_id: 'r' },
    };
    const a = mk(() => jsonRes(429, body, { 'Retry-After': '2' }));
    const e1 = await a.client.get('/runs').catch((x: unknown) => x);
    expect(e1).toMatchObject({ status: 429, code: 'rate_limited', retryAfterMs: 2000 });
    const b = mk(() => jsonRes(429, body));
    const e2 = await b.client.get('/runs').catch((x: unknown) => x);
    expect(e2).toMatchObject({ retryAfterMs: 1500 });
  });

  test('W0401-T7 连接状态', async () => {
    const a = mk(() => new TypeError('fetch failed'));
    const e1 = await a.client.get('/runs').catch((x: unknown) => x);
    expect(e1).toBeInstanceOf(NetError);
    expect(isNetError(e1)).toBe(true);
    expect(e1).toMatchObject({ kind: 'network' });
    expect(a.rec.fail).toEqual(['rest']);
    expect(a.rec.ok).toBe(0);

    const b = mk(() => jsonRes(500, { error: { code: 'internal', message: 'x', request_id: 'r' } }));
    await b.client.get('/runs').catch(() => undefined);
    expect(b.rec.ok).toBe(1);
    expect(b.rec.fail).toEqual([]);

    const c = mk(() => jsonRes(401, { error: { code: 'unauthorized', message: '', request_id: 'r' } }));
    const e3 = await c.client.get('/runs').catch((x: unknown) => x);
    expect(e3).toMatchObject({ status: 401, code: 'unauthorized' });
    expect(c.rec.unauth).toBe(1);

    const d = mk(() => new DOMException('aborted', 'AbortError'));
    const e4 = await d.client.get('/runs').catch((x: unknown) => x);
    expect(e4).toMatchObject({ kind: 'aborted' });
    expect(d.rec.fail).toEqual([]);
    expect(d.rec.ok).toBe(0);
  });

  test('W0401-T8 超时', async () => {
    vi.useFakeTimers();
    const { client, calls, rec } = mk(() => new Promise<Response>(() => undefined));
    const p = client.get('/runs').catch((x: unknown) => x);
    await vi.advanceTimersByTimeAsync(34999);
    expect(rec.fail).toEqual([]);
    await vi.advanceTimersByTimeAsync(1);
    const e = await p;
    expect(e).toMatchObject({ kind: 'timeout' });
    expect(rec.fail).toEqual(['rest']);
    expect(at(calls, 0).init.signal?.aborted).toBe(true);
  });

  test('W0401-T9 ETag', async () => {
    const etagHandler: Handler = (_url, init) =>
      new Headers(init.headers).get('If-None-Match') !== null
        ? new Response(null, { status: 304 })
        : jsonRes(200, { ref: 'a', package: 'core', def: {} }, { ETag: '"r1"' });
    const { client, calls } = mk(etagHandler);
    const a = await client.get('/nodedefs/a');
    expect(hdr(at(calls, 0), 'If-None-Match')).toBeNull();
    const b = await client.get('/nodedefs/a');
    expect(hdr(at(calls, 1), 'If-None-Match')).toBe('"r1"');
    expect(b).toBe(a);

    // 之后 200 不带 ETag：缓存项删除
    let n = 0;
    const c2 = mk(() => {
      n += 1;
      if (n === 1) return jsonRes(200, { ref: 'a', package: 'core', def: {} }, { ETag: '"r1"' });
      if (n === 2) return jsonRes(200, { ref: 'a', package: 'core', def: {} });
      return jsonRes(200, { ref: 'a', package: 'core', def: {} });
    });
    await c2.client.get('/nodedefs/a');
    await c2.client.get('/nodedefs/a');
    expect(hdr(at(c2.calls, 1), 'If-None-Match')).toBe('"r1"');
    await c2.client.get('/nodedefs/a');
    expect(hdr(at(c2.calls, 2), 'If-None-Match')).toBeNull();
  });

  test('W0401-T9b ETag 缓存按最近使用淘汰', async () => {
    const { client, calls } = mk((_url, init) =>
      new Headers(init.headers).get('If-None-Match') !== null
        ? new Response(null, { status: 304 })
        : jsonRes(200, { ref: 'x', package: 'core', def: {} }, { ETag: '"v"' }),
    );
    const small = { etagCacheSize: 2 };
    const m = mk(
      (_url, init) =>
        new Headers(init.headers).get('If-None-Match') !== null
          ? new Response(null, { status: 304 })
          : jsonRes(200, { ref: 'x', package: 'core', def: {} }, { ETag: '"v"' }),
      small,
    );
    expect(client).toBeDefined();
    expect(calls).toHaveLength(0);
    await m.client.get('/nodedefs/a');
    await m.client.get('/nodedefs/b');
    await m.client.get('/nodedefs/c'); // 挤掉 a
    await m.client.get('/nodedefs/b');
    expect(hdr(at(m.calls, 3), 'If-None-Match')).toBe('"v"');
    await m.client.get('/nodedefs/a');
    expect(hdr(at(m.calls, 4), 'If-None-Match')).toBeNull();
  });

  test('W0401-T10 204', async () => {
    const { client } = mk(() => new Response(null, { status: 204 }));
    await expect(client.del('/graphs/x')).resolves.toBeUndefined();
    await expect(client.post('/graphs/x/restore')).resolves.toBeUndefined();
  });

  test('W0401-T11 版本不一致只通知一次', async () => {
    const onVersionMismatch = vi.fn();
    let n = 0;
    const { client } = mk(
      () => {
        n += 1;
        return jsonRes(200, { items: [] }, { 'X-Anydoor-Version': n === 1 ? '9.9.9' : '8.8.8' });
      },
      { onVersionMismatch },
    );
    await client.get('/runs');
    await client.get('/runs');
    expect(onVersionMismatch).toHaveBeenCalledTimes(1);
    expect(onVersionMismatch).toHaveBeenCalledWith({ server: '9.9.9', client: BUILD });

    const same = vi.fn();
    const ok = mk(() => jsonRes(200, { items: [] }, { 'X-Anydoor-Version': BUILD }), {
      onVersionMismatch: same,
    });
    await ok.client.get('/runs');
    expect(same).not.toHaveBeenCalled();
  });

  test('W0401-T12 原文与下载', async () => {
    const raw = '{"snake_key": 1}';
    const a = mk(() => new Response(raw, { status: 200 }));
    const text = await a.client.getText(apiPath`/blobs/${'ws://sha256:ab'}`);
    expect(text).toBe(raw);
    expect(hdr(at(a.calls, 0), 'Accept')).toBe('*/*');
    expect(at(a.calls, 0).url).toBe('/api/v1/blobs/ws%3A%2F%2Fsha256%3Aab');

    const b = mk(() => new Response(new Blob(['abc']), { status: 200 }));
    const blob = await b.client.download('/graphs/x/export', { format: 'json' });
    expect(blob).toBeInstanceOf(Blob);
    expect(blob.size).toBe(3);
    expect(at(b.calls, 0).url).toBe('/api/v1/graphs/x/export?format=json');

    const err = jsonRes(404, { error: { code: 'not_found', message: '没有这个资源', request_id: 'r' } });
    const c = mk(() => err);
    const e1 = await c.client.getText('/blobs/x').catch((x: unknown) => x);
    expect(e1).toMatchObject({ status: 404, code: 'not_found' });
    const d = mk(() =>
      jsonRes(404, { error: { code: 'not_found', message: '没有这个资源', request_id: 'r' } }),
    );
    const e2 = await d.client.download('/graphs/x/export').catch((x: unknown) => x);
    expect(e2).toMatchObject({ status: 404, code: 'not_found' });
  });

  test('W0401-T14 apiPath', () => {
    expect(apiPath`/blobs/${'ws://sha256:ab'}`).toBe('/blobs/ws%3A%2F%2Fsha256%3Aab');
    expect(apiPath`/graphs/${'x'}/ops/${5}/revert`).toBe('/graphs/x/ops/5/revert');
    expect(apiPath`/branches/${'feature a/b'}`).toBe('/branches/feature%20a%2Fb');
  });

  test('W0401-T15 不泄露', async () => {
    const spies = (['log', 'info', 'debug', 'warn', 'error'] as const).map((k) =>
      vi.spyOn(console, k).mockImplementation(() => undefined),
    );
    const { client, calls } = mk(() =>
      jsonRes(500, { error: { code: 'internal', message: '服务端错误', request_id: 'R1' } }),
    );
    const e = await client.post('/providers', { secret: 'sk-xxxxxxxxxxxx' }).catch((x: unknown) => x);
    expect(e).toBeInstanceOf(ApiError);
    const err = e as ApiError;
    const dump = JSON.stringify({
      name: err.name,
      message: err.message,
      status: err.status,
      code: err.code,
      details: err.details,
      requestId: err.requestId,
      retryAfterMs: err.retryAfterMs,
    });
    expect(dump).not.toContain('sk-');
    expect(err.message).not.toContain('sk-');
    expect((reqBody(at(calls, 0)) as { secret: string }).secret).toBe('sk-xxxxxxxxxxxx');
    for (const s of spies) expect(s).not.toHaveBeenCalled();
  });

  test('errorReport：错误码、request_id、UTC 时间，不含 details', () => {
    const e = new ApiError({
      status: 409,
      code: 'graph_conflict',
      message: '版本冲突',
      details: { head: 5 },
      requestId: 'R9',
    });
    const s = errorReport(e, () => Date.UTC(2026, 11, 4, 9, 3, 0));
    expect(s).toContain('code: graph_conflict');
    expect(s).toContain('request_id: R9');
    expect(s).toContain('time: 2026-12-04T09:03:00.000Z');
    expect(s).not.toContain('head');
  });
});
