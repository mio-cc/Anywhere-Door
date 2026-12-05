// 状态层对协议层的最小依赖形状（W.03 §4.3）。W.04.01、W.04.02 按此形状提供；要改形状，同时改 W.03 §4.3。
// 本文件由 W.04.01 首建协议部分；StateDeps、OpsFactory 由 W.03.05 补全（P.09 K306）。
import type { ApiErrorCode, GraphEvent, RunEvent, SessionEvent, Ulid } from '@/lib/protocol';
import type { CatalogStoreApi } from './catalogStore';
import type { GraphStoreApi, GraphWriter } from './graphStore';
import type { ModelIngestLike, ModelStoreLike, Scope, ViewStoreLike } from './types';
import type { UiStoreApi } from './uiStore';

// 键写 camelCase，W.04.03 转成 snake_case；数组用逗号连接
export type Query = Record<string, string | number | boolean | readonly string[] | undefined>;

// W.04.01；响应已按 W.04.03 转成 camelCase
export type RestClient = {
  get<T>(path: string, query?: Query): Promise<T>;
  // 每个 POST 都带幂等键，不传就自动生成
  post<T>(path: string, body?: unknown, opts?: { idempotencyKey?: string }): Promise<T>;
  patch<T>(path: string, body: unknown): Promise<T>;
  put<T>(path: string, body: unknown): Promise<T>;
  del(path: string): Promise<void>;
  // 原文（GET /blobs/{ref}），不做字段映射
  getText(path: string, query?: Query): Promise<string>;
  // 导出文件
  download(path: string, query?: Query): Promise<Blob>;
};

// W.04.01：服务端返回了错误响应
export type ApiError = Error & {
  status: number;
  code: ApiErrorCode;
  details?: unknown;
  requestId?: string;
  retryAfterMs?: number;
};

// W.04.01：没有拿到响应（连接状态由 W.04.05 处理）
export type NetError = Error & { kind: 'network' | 'timeout' | 'aborted' };

export type StreamSpec =
  | { kind: 'session'; id: Ulid; since?: number }
  | { kind: 'graph'; id: Ulid; branch: string }
  | { kind: 'run'; id: Ulid; since?: number };

// ended：不会再重连（运行已结束、资源不存在、凭证失效、被同种新流顶替）
export type StreamState = 'connecting' | 'open' | 'ended';

export type StreamHandle = { close(): void; lastSeq(): number };

// 按流的种类推出事件类型（W.03 §4.3，2026-12-04 裁决）
export type StreamEventOf<S extends StreamSpec> = S extends { kind: 'session' }
  ? SessionEvent
  : S extends { kind: 'graph' }
    ? GraphEvent
    : RunEvent;

// W.04.02；同种流同时只有 1 条，再开一条时自动关掉旧的
export type StreamClient = {
  open<S extends StreamSpec>(
    spec: S,
    h: {
      onEvent(ev: StreamEventOf<S>): void;
      // 收到 resync（B.05.02 第 3 步）：W.04.02 已改为只收实时并重新连上，调用方拉快照
      onResync(): void;
      // 每次连上都调用；图协同流带响应头 X-Graph-Version（C.06.03-R1）
      onOpen?(info: { graphVersion?: number; reconnected: boolean }): void;
      onState?(s: StreamState): void;
      // 不会重连的错误（404、403）
      onError?(err: ApiError): void;
    },
  ): StreamHandle;
};

// W.05 §4.2 注入（W.03.05 §4.3）：state 不 import ops（W.01-R5）
export type OpsHandle = {
  ingestRemote(ev: GraphEvent): void;
  onStreamOpen(info: { graphVersion?: number; reconnected: boolean }): void;
  reload(): Promise<void>;
  flush(): Promise<void>;
  dispose(): void;
};
export type OpsFactory = (ctx: {
  graphId: Ulid;
  branch: string;
  writer: GraphWriter;
  store: GraphStoreApi;
  client: RestClient;
  ui: UiStoreApi;
  catalog: CatalogStoreApi;
}) => OpsHandle;

export type StateDeps = {
  client: RestClient;
  streams: StreamClient;
  ops: OpsFactory;
  now?: () => number;
  // W.03.02（第 ⑪ 片）、W.03.06（M4）的工厂经此注入；缺省时工作区用内置的最小实现（实施卡第 1 条）
  createView?: (o: { graphId: Ulid; scope: Scope; persist: boolean }) => ViewStoreLike;
  createModel?: (o: { sessionId: Ulid; graphId: Ulid; branch: string; scope: Scope; client: RestClient }) => {
    store: ModelStoreLike;
    ingest: ModelIngestLike;
    dispose(): void;
  };
};
