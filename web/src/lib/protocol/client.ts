// REST 客户端（W.04.01）：字段映射、幂等键、ETag 缓存、超时；失败变成 ApiError / NetError 抛出。
// 每次调用只发一次请求，不自动重试；不弹提示；不写日志（请求体里可能有密钥，INV-22）。
import type { Query, RestClient } from '@/state/deps';
import { ErrCode } from './generated/consts';
import type { WireTypeName } from './generated/wire';
import { camelKey, fromWire, snakeKey, toWire, toWireQuery } from './mapping';
import type { Connectivity } from './offline';
import type { ApiErrorCode } from './types';
import { newUlid } from './ulid';

const API_PREFIX = '/api/v1';
const DEFAULT_TIMEOUT_MS = 35000;
const DEFAULT_ETAG_CACHE_SIZE = 50;
// 未登记路径按键转换时原样保留的开放对象键（W.04.03）
const OPEN_KEYS: ReadonlySet<string> = new Set(['params', 'ui', 'meta', 'kv', 'to']);

export class ApiError extends Error {
  readonly status: number;
  readonly code: ApiErrorCode;
  readonly details?: unknown;
  readonly requestId?: string;
  readonly retryAfterMs?: number;

  constructor(init: {
    status: number;
    code: ApiErrorCode;
    message: string;
    details?: unknown;
    requestId?: string | undefined;
    retryAfterMs?: number | undefined;
  }) {
    super(init.message);
    this.name = 'ApiError';
    this.status = init.status;
    this.code = init.code;
    if (init.details !== undefined) this.details = init.details;
    if (init.requestId !== undefined) this.requestId = init.requestId;
    if (init.retryAfterMs !== undefined) this.retryAfterMs = init.retryAfterMs;
  }
}

export class NetError extends Error {
  readonly kind: 'network' | 'timeout' | 'aborted';

  constructor(kind: 'network' | 'timeout' | 'aborted') {
    super(
      kind === 'timeout'
        ? 'Request timed out'
        : kind === 'aborted'
          ? 'Request aborted'
          : 'Network request failed',
    );
    this.name = 'NetError';
    this.kind = kind;
  }
}

export function isApiError(e: unknown): e is ApiError {
  return e instanceof ApiError;
}

export function isNetError(e: unknown): e is NetError {
  return e instanceof NetError;
}

// 「复制错误详情」：错误码 + request_id + 时间（UTC）+ 服务端 message；不含 details（G.13-R4）
export function errorReport(e: ApiError, now: () => number = () => Date.now()): string {
  const lines = [`code: ${e.code}`];
  if (e.requestId !== undefined) lines.push(`request_id: ${e.requestId}`);
  lines.push(`time: ${new Date(now()).toISOString()}`);
  if (e.message !== '') lines.push(`message: ${e.message}`);
  return lines.join('\n');
}

// 插值部分一律 encodeURIComponent（ID、分支名、blob 引用 ws://sha256:…）
export function apiPath(s: TemplateStringsArray, ...v: readonly (string | number)[]): string {
  let out = s[0] ?? '';
  for (let i = 0; i < v.length; i++) {
    out += encodeURIComponent(String(v[i])) + (s[i + 1] ?? '');
  }
  return out;
}

// ---- M1 路径 → 线上结构类型（P.09 K235、K306；B.04.15 §4.1）----
type Method = 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE';
type RouteSpec = { req?: WireTypeName; res?: WireTypeName; res202?: WireTypeName; list?: true };
type Route = RouteSpec & { method: Method; re: RegExp };

function route(method: Method, pattern: string, spec: RouteSpec = {}): Route {
  return { method, re: new RegExp('^' + pattern.replace(/:[a-z]+/g, '[^/]+') + '$'), ...spec };
}

const ROUTES: readonly Route[] = [
  route('GET', '/graphs', { res: 'GraphMetaPage' }),
  route('POST', '/graphs', { req: 'GraphCreate', res: 'GraphRead' }),
  route('GET', '/graphs/:id', { res: 'GraphRead' }),
  route('PATCH', '/graphs/:id', { req: 'GraphMetaUpdate', res: 'OpsApplied' }),
  route('GET', '/graphs/:id/validate', { res: 'GraphValidation' }),
  route('POST', '/graphs/:id/ops', { req: 'OpsRequest', res: 'OpsApplied', res202: 'OpsProposed' }),
  route('GET', '/graphs/:id/ops', { res: 'OpRecordPage' }),
  route('POST', '/graphs/:id/undo', { req: 'UndoRequest', res: 'OpsApplied' }),
  route('POST', '/graphs/:id/redo', { req: 'UndoRequest', res: 'OpsApplied' }),
  route('POST', '/graphs/:id/ops/:op/revert', { res: 'OpsApplied' }),
  route('POST', '/runs', { req: 'RunStart', res: 'RunStarted' }),
  route('GET', '/runs', { res: 'RunMetaPage' }),
  route('GET', '/runs/:id', { res: 'RunView' }),
  route('POST', '/runs/:id/pause', { res: 'RunMeta' }),
  route('POST', '/runs/:id/resume', { res: 'RunMeta' }),
  route('POST', '/runs/:id/cancel', { res: 'RunMeta' }),
  route('GET', '/runs/:id/nodes', { res: 'NodeSnapshot' }),
  route('GET', '/runs/:id/nodes/:key', { res: 'NodeDetail' }),
  route('GET', '/nodedefs', { res: 'NodeDefItem', list: true }),
  route('GET', '/nodedefs/:ref', { res: 'NodeDefItem' }),
  route('GET', '/types', { res: 'TypeItem', list: true }),
  route('GET', '/types/:ref', { res: 'TypeItem' }),
  route('POST', '/types/compat', { req: 'TypeCompatRequest', res: 'Assign' }),
  route('GET', '/recipes', { res: 'RecipeItem', list: true }),
  route('GET', '/recipes/:ref', { res: 'RecipeItem' }),
  route('GET', '/rolecards', { res: 'RolecardItem', list: true }),
  route('GET', '/rolecards/:ref', { res: 'RolecardItem' }),
  route('GET', '/models', { res: 'Model', list: true }),
  route('GET', '/sessions', { res: 'SessionPage' }),
  route('POST', '/sessions', { req: 'SessionCreate', res: 'Session' }),
  route('GET', '/sessions/:sid', { res: 'Session' }),
  route('PATCH', '/sessions/:sid', { req: 'SessionUpdate', res: 'Session' }),
  route('POST', '/sessions/:sid/graphs', { req: 'SessionGraphAttach', res: 'Session' }),
  route('DELETE', '/sessions/:sid/graphs/:gid', { res: 'Session' }),
];

function findRoute(method: Method, path: string): Route | undefined {
  return ROUTES.find((r) => r.method === method && r.re.test(path));
}

// ---- 未登记路径（M2–M4）：只做键转换，开放对象的键原样 ----
function isPlain(v: unknown): v is Record<string, unknown> {
  if (typeof v !== 'object' || v === null) return false;
  const proto: unknown = Object.getPrototypeOf(v);
  return proto === Object.prototype || proto === null;
}

function convertKeys(v: unknown, f: (k: string) => string): unknown {
  if (Array.isArray(v)) return v.map((x) => convertKeys(x, f));
  if (!isPlain(v)) return v;
  const out: Record<string, unknown> = {};
  for (const [k, val] of Object.entries(v)) {
    const nk = f(k);
    // defineProperty：避免 __proto__ 键触发原型 setter（P.09 K302）
    Object.defineProperty(out, nk, {
      value: OPEN_KEYS.has(k) || OPEN_KEYS.has(nk) ? val : convertKeys(val, f),
      writable: true,
      enumerable: true,
      configurable: true,
    });
  }
  return out;
}

function decodeBody(r: Route | undefined, status: number, json: unknown): unknown {
  const type = status === 202 ? (r?.res202 ?? r?.res) : r?.res;
  if (type === undefined) return convertKeys(json, camelKey);
  if (r?.list === true) return Array.isArray(json) ? json.map((x) => fromWire(type, x)) : json;
  return fromWire(type, json);
}

function isRawBody(v: unknown): v is FormData | Blob {
  return (
    (typeof FormData !== 'undefined' && v instanceof FormData) ||
    (typeof Blob !== 'undefined' && v instanceof Blob)
  );
}

function errName(e: unknown): string {
  return typeof e === 'object' && e !== null && 'name' in e && typeof e.name === 'string' ? e.name : '';
}

async function toApiError(res: Response): Promise<ApiError> {
  let parsed: unknown;
  try {
    parsed = JSON.parse(await res.text());
  } catch {
    parsed = undefined;
  }
  const env = fromWire('ErrorResponse', parsed);
  const body = isPlain(env) && isPlain(env.error) ? env.error : undefined;

  let code: ApiErrorCode;
  if (res.status === 401) code = ErrCode.Unauthorized;
  else if (body !== undefined && typeof body.code === 'string' && body.code !== '')
    code = body.code as ApiErrorCode;
  else code = ErrCode.Internal;

  const message = body !== undefined && typeof body.message === 'string' ? body.message : '';
  let details: unknown;
  if (body !== undefined && body.details !== undefined && body.details !== null) {
    details =
      code === ErrCode.GraphConflict
        ? fromWire('GraphConflictDetails', body.details)
        : convertKeys(body.details, camelKey);
  }
  const requestId =
    body !== undefined && typeof body.requestId === 'string'
      ? body.requestId
      : (res.headers.get('X-Request-Id') ?? undefined);

  let retryAfterMs: number | undefined;
  if (res.status === 429) {
    const h = res.headers.get('Retry-After');
    const secs = h === null || h.trim() === '' ? Number.NaN : Number(h);
    if (Number.isFinite(secs)) retryAfterMs = secs * 1000;
    else if (isPlain(details) && typeof details.retryAfterMs === 'number')
      retryAfterMs = details.retryAfterMs;
  }
  return new ApiError({ status: res.status, code, message, details, requestId, retryAfterMs });
}

type ExecOpts = {
  query?: Query | undefined;
  body?: unknown;
  idempotencyKey?: string | undefined;
  accept: string;
  etag?: boolean;
};

export function createRestClient(o: {
  net: Connectivity;
  buildVersion: string;
  onVersionMismatch?: (v: { server: string; client: string }) => void;
  fetch?: typeof fetch;
  timeoutMs?: number;
  etagCacheSize?: number;
}): RestClient {
  const net = o.net;
  const fetchFn: typeof fetch = o.fetch ?? ((input, init) => fetch(input, init));
  const timeoutMs = o.timeoutMs ?? DEFAULT_TIMEOUT_MS;
  const cacheMax = o.etagCacheSize ?? DEFAULT_ETAG_CACHE_SIZE;
  const cache = new Map<string, { etag: string; value: unknown }>();
  let mismatchReported = false;

  const remember = (url: string, etag: string, value: unknown): void => {
    cache.delete(url);
    cache.set(url, { etag, value });
    while (cache.size > cacheMax) {
      const oldest = cache.keys().next();
      if (oldest.done === true) break;
      cache.delete(oldest.value);
    }
  };

  const buildUrl = (path: string, query?: Query): string => {
    if (import.meta.env.DEV && (!path.startsWith('/') || path.includes('?'))) {
      throw new Error(
        'W.04.01: path must start with "/" and must not contain "?"; pass parameters via query: ' + path,
      );
    }
    let url = API_PREFIX + path;
    if (query !== undefined) {
      const parts: string[] = [];
      // 逗号不转义：status=pending,running（B.03.02 §4）
      for (const [k, v] of toWireQuery(query)) {
        parts.push(`${encodeURIComponent(k)}=${encodeURIComponent(v).replace(/%2C/gi, ',')}`);
      }
      if (parts.length > 0) url += '?' + parts.join('&');
    }
    return url;
  };

  const send = async (url: string, init: RequestInit): Promise<Response> => {
    const controller = new AbortController();
    const state = { timedOut: false };
    let rejectTimeout: ((e: Error) => void) | undefined;
    const timeoutP = new Promise<never>((_, reject) => {
      rejectTimeout = reject;
    });
    const timer = setTimeout(() => {
      state.timedOut = true;
      controller.abort();
      rejectTimeout?.(new Error('timeout'));
    }, timeoutMs);
    try {
      return await Promise.race([fetchFn(url, { ...init, signal: controller.signal }), timeoutP]);
    } catch (e) {
      if (state.timedOut || errName(e) === 'TimeoutError') {
        net.reportFailure('rest');
        throw new NetError('timeout');
      }
      if (errName(e) === 'AbortError') throw new NetError('aborted');
      net.reportFailure('rest');
      throw new NetError('network');
    } finally {
      clearTimeout(timer);
    }
  };

  const checkVersion = (res: Response): void => {
    if (mismatchReported) return;
    const server = res.headers.get('X-Anydoor-Version');
    if (server === null || server === o.buildVersion) return;
    mismatchReported = true;
    try {
      o.onVersionMismatch?.({ server, client: o.buildVersion });
    } catch {
      // 回调的异常不影响请求
    }
  };

  const execute = async (
    method: Method,
    path: string,
    opt: ExecOpts,
  ): Promise<{ res: Response; url: string; route: Route | undefined }> => {
    const url = buildUrl(path, opt.query);
    const r = findRoute(method, path);
    const headers: Record<string, string> = { Accept: opt.accept };
    const init: RequestInit = { method, headers, credentials: 'same-origin', cache: 'no-store' };
    if (opt.body !== undefined) {
      if (isRawBody(opt.body)) {
        init.body = opt.body;
      } else {
        headers['Content-Type'] = 'application/json; charset=utf-8';
        const wire = r?.req !== undefined ? toWire(r.req, opt.body) : convertKeys(opt.body, snakeKey);
        init.body = JSON.stringify(wire);
      }
    }
    if (method === 'POST') headers['Idempotency-Key'] = opt.idempotencyKey ?? newUlid();
    if (opt.etag === true) {
      const hit = cache.get(url);
      if (hit !== undefined) headers['If-None-Match'] = hit.etag;
    }

    const res = await send(url, init);
    checkVersion(res);
    if (res.status === 401) {
      net.reportUnauthorized();
      throw await toApiError(res);
    }
    net.reportOk();
    if (res.status >= 400) throw await toApiError(res);
    return { res, url, route: r };
  };

  const readJson = async (res: Response, r: Route | undefined): Promise<unknown> => {
    if (res.status === 204) return undefined;
    let text: string;
    try {
      text = await res.text();
    } catch {
      net.reportFailure('rest');
      throw new NetError('network');
    }
    if (text === '') return undefined;
    let parsed: unknown;
    try {
      parsed = JSON.parse(text);
    } catch {
      throw new ApiError({ status: res.status, code: ErrCode.Internal, message: '' });
    }
    return decodeBody(r, res.status, parsed);
  };

  const JSON_ACCEPT = 'application/json';

  return {
    async get<T>(path: string, query?: Query): Promise<T> {
      const { res, url, route: r } = await execute('GET', path, { query, accept: JSON_ACCEPT, etag: true });
      if (res.status === 304) {
        const hit = cache.get(url);
        if (hit === undefined) throw new ApiError({ status: 304, code: ErrCode.Internal, message: '' });
        cache.delete(url);
        cache.set(url, hit);
        return hit.value as T;
      }
      const value = await readJson(res, r);
      const etag = res.status === 200 ? res.headers.get('ETag') : null;
      if (etag !== null) remember(url, etag, value);
      else cache.delete(url);
      return value as T;
    },

    async post<T>(path: string, body?: unknown, opts?: { idempotencyKey?: string }): Promise<T> {
      const { res, route: r } = await execute('POST', path, {
        body,
        idempotencyKey: opts?.idempotencyKey,
        accept: JSON_ACCEPT,
      });
      return (await readJson(res, r)) as T;
    },

    async patch<T>(path: string, body: unknown): Promise<T> {
      const { res, route: r } = await execute('PATCH', path, { body, accept: JSON_ACCEPT });
      return (await readJson(res, r)) as T;
    },

    async put<T>(path: string, body: unknown): Promise<T> {
      const { res, route: r } = await execute('PUT', path, { body, accept: JSON_ACCEPT });
      return (await readJson(res, r)) as T;
    },

    async del(path: string): Promise<void> {
      await execute('DELETE', path, { accept: JSON_ACCEPT });
    },

    async getText(path: string, query?: Query): Promise<string> {
      const { res } = await execute('GET', path, { query, accept: '*/*' });
      try {
        return await res.text();
      } catch {
        net.reportFailure('rest');
        throw new NetError('network');
      }
    },

    async download(path: string, query?: Query): Promise<Blob> {
      const { res } = await execute('GET', path, { query, accept: '*/*' });
      try {
        return await res.blob();
      } catch {
        net.reportFailure('rest');
        throw new NetError('network');
      }
    },
  };
}
