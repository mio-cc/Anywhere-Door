import type { StoreApi } from 'zustand/vanilla';
import type { Actor, GraphEvent, Proposal, RunEvent, Ulid } from '@/lib/protocol';
import type { CatalogStoreApi } from './catalogStore';
import type { GraphStoreApi } from './graphStore';
import type { HubStoreApi } from './hubStore';
import type { RunStoreApi } from './runStore';
import type { SessionStoreApi } from './sessionStore';
import type { UiStoreApi } from './uiStore';
import type { WorkspaceManager } from './workspace';

/** 当前层：根图或容器节点 ID（W.03 §4.2、P.09 K68）。 */
export type Scope = 'root' | Ulid;

/** 外部只读 store 视图，禁止外部直接 setState（W.03 §4.2、G.06.02-R2）。 */
export type ReadonlyStore<T> = Pick<StoreApi<T>, 'getState' | 'subscribe'>;

/** 选中归属键：会话 ID，或回放画布 `replay:<运行 ID>`（W.03 §4.2、W.03.03 §5.2）。 */
export type SelectionKey = Ulid | `replay:${Ulid}`;

/** 全前端唯一断点定义（U.09.03-R2、W.02.02 §4.3、P.09 K71、K309）：宽度 < 值 时进入该档。 */
export type Breakpoint = 'xl' | 'lg' | 'md' | 'sm' | 'xs';

export const BREAKPOINTS = {
  lg: 1180,
  md: 1100,
  sm: 900,
  xs: 760,
} as const;

// W.03.02 view store 的解耦形状（第 ⑪ 片实现，经 StateDeps.createView 注入，W.03.05 实施卡第 1 条）
export type ViewStoreLike = ReadonlyStore<{
  graphId: Ulid;
  scope: Scope;
  view: { x: number; y: number; k: number };
  needsFit: boolean;
  zoomPct: number;
}> & {
  actions: {
    setView(v: { x: number; y: number; k: number }): void;
    markFitted(v: { x: number; y: number; k: number }): void;
    enterScope(scope: Scope): void;
    flush(): void;
    dispose(): void;
  };
};

// GET /authz/effective 的响应（B.04.05）尚未进 api.schema.json：最小结构记录占位，待 B.04.15 扩展后收紧（W.03.05 实施卡第 2 条）
export type EffectiveRec = Readonly<Record<string, unknown>>;

// W.03.06 model store 的解耦形状（M4 实现，经 StateDeps.createModel 注入）
export type ModelStoreLike = ReadonlyStore<{
  graphId: Ulid;
  branch: string;
  proposals: ReadonlyMap<Ulid, Proposal>;
  level: { session: EffectiveRec | null; scope: EffectiveRec | null; scopeKey: Scope };
  activity: null | { actor: Actor; state: string; at: number };
}> & {
  actions: { refresh(): Promise<void>; refreshLevel(scope?: Scope): Promise<void> };
};
export type ModelIngestLike = {
  graphEvent(ev: GraphEvent): void;
  toolHint(ev: RunEvent): void;
  serverVersion(v: number): void;
  estop(on: boolean): void;
  reconnected(): void;
};

/** 一个画布实例需要的全部 store（W.03 §4.2）。 */
export type CanvasStores = {
  graph: GraphStoreApi;
  view: ViewStoreLike;
  run: RunStoreApi | null;
  model: ModelStoreLike | null;
  selectionKey: SelectionKey | null;
  readonly: boolean;
};

/** 应用级 store：启动时创建一次（W.03 §4.2、W.02 §6 第 2 步）。 */
export type AppStores = {
  ui: UiStoreApi;
  session: SessionStoreApi;
  catalog: CatalogStoreApi;
  hub: HubStoreApi;
  workspaces: WorkspaceManager;
};

export function bpOf(width: number): Breakpoint {
  if (width < BREAKPOINTS.xs) return 'xs';
  if (width < BREAKPOINTS.sm) return 'sm';
  if (width < BREAKPOINTS.md) return 'md';
  if (width < BREAKPOINTS.lg) return 'lg';
  return 'xl';
}
