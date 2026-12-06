// W.05 §4.1：给面板和画布引擎的 Op 层接口。
import type { ApiError, Assign, Op, PortRef, TypeRef, Ulid } from '@/lib/protocol';
import type { ReadonlyStore, Scope } from '@/state/types';

// id、groupId、coalesceKey 由本层填
export type OpDraft = Pick<Op, 'kind' | 'payload'> & { target?: Op['target'] };
// 缺省：每次 dispatch 一个新 group（C.05-R3）
export type DispatchOpts = { groupId?: Ulid };
export type DispatchResult =
  | { status: 'applied'; version: number }
  | { status: 'merged'; version: number }
  | { status: 'proposal'; proposalId: Ulid }
  | { status: 'dropped'; reason: 'theirs' | 'gone' | 'dependency' }
  | { status: 'rejected'; error: ApiError }
  | { status: 'blocked'; reason: PrecheckReason };

export type PrecheckReason =
  | 'readonly'
  | 'frozen'
  | 'param_locked'
  | 'unknown_type'
  | 'no_port'
  | 'direction'
  | 'cross_scope'
  | 'incompatible'
  | 'cycle'
  | 'duplicate_edge'
  | 'group_invalid'
  | 'label_length'
  | 'too_many_tags';
export type Precheck =
  | { ok: true; uncertain?: boolean; replaces?: Ulid; assign?: Assign }
  | { ok: false; reason: PrecheckReason; textKey: string; vars?: Record<string, string> };

export type Gesture = {
  readonly groupId: Ulid;
  update(op: OpDraft): void;
  end(op?: OpDraft): Promise<DispatchResult>;
  cancel(): void;
};
export type ConflictItem = {
  target: {
    node?: Ulid;
    edge?: Ulid;
    note?: Ulid;
    field: 'param' | 'label' | 'tags' | 'lock' | 'ui' | 'edge' | 'other';
    key?: string;
  };
  mine: unknown;
  theirs: unknown;
  theirsBy: 'user' | 'model' | 'runtime' | 'external';
};
export type ConflictState = null | { entryId: string; items: readonly ConflictItem[] };
export type HistoryOutcome =
  | { status: 'done'; touched: readonly { scope: Scope; nodes: readonly Ulid[] }[] }
  | { status: 'nothing' }
  | { status: 'failed'; error: ApiError };

export type OpsApi = {
  dispatch(input: OpDraft | readonly OpDraft[], o?: DispatchOpts): Promise<DispatchResult>;
  check(input: OpDraft, scope: Scope): Precheck;
  canConnect(from: PortRef, to: PortRef, scope: Scope): Precheck;
  portTypes(scope: Scope): ReadonlyMap<string, TypeRef>;
  fits(src: TypeRef, dst: TypeRef): boolean;
  gesture(kind: 'drag' | 'step' | 'slide', revert: OpDraft): Gesture;
  undo(): Promise<HistoryOutcome>;
  redo(): Promise<HistoryOutcome>;
  revertOp(opId: Ulid): Promise<HistoryOutcome>;
  revertTo(version: number): Promise<HistoryOutcome>;
  setEditing(scope: Scope, nodeIds: readonly Ulid[]): void;
  readonly conflict: ReadonlyStore<{ value: ConflictState }>;
  resolveConflict(pick: 'mine' | 'theirs'): void;
  pending(): number;
};
