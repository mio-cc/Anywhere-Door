// W.05 §6.9：撤销、重做、撤回（E.05.02、U.13.03）。队列相关的能力由 queue.ts 注入。
import type { Op, OpsApplied, Ulid } from '@/lib/protocol';
import { ApiError, apiPath, isApiError } from '@/lib/protocol';
import type { RestClient } from '@/state/deps';
import type { Scope } from '@/state/types';
import type { HistoryOutcome } from './types';

export type HistoryDeps = {
  client: RestClient;
  graphId: Ulid;
  branch: string;
  flush(): Promise<void>; // 等前面的修改提交完（§6.9 第 1 步）
  hasConflict(): boolean;
  awaitEcho(opIds: readonly Ulid[], timeoutMs: number): Promise<readonly Op[]>; // 超时由调用方补齐缺口
  scopeOf(nodeId: Ulid): Scope | undefined;
  notify(textKey: string, vars?: Record<string, string>): void;
};

export const ECHO_TIMEOUT_MS = 2000;

export function createHistory(d: HistoryDeps): {
  undo(): Promise<HistoryOutcome>;
  redo(): Promise<HistoryOutcome>;
  revertOp(opId: Ulid): Promise<HistoryOutcome>;
  revertTo(version: number): Promise<HistoryOutcome>;
} {
  const touchedOf = (ops: readonly Op[]): { scope: Scope; nodes: Ulid[] }[] => {
    const by = new Map<Scope, Set<Ulid>>();
    for (const op of ops) {
      for (const id of op.target?.nodes ?? []) {
        const s = d.scopeOf(id) ?? 'root';
        const set = by.get(s) ?? new Set<Ulid>();
        set.add(id);
        by.set(s, set);
      }
    }
    return [...by].map(([scope, nodes]) => ({ scope, nodes: [...nodes] }));
  };

  const run = async (send: () => Promise<OpsApplied>): Promise<HistoryOutcome> => {
    if (d.hasConflict()) {
      d.notify('ops.history.conflictFirst');
      return { status: 'failed', error: conflictError() };
    }
    await d.flush();
    try {
      const r = await send();
      if (r.applied.length === 0) return { status: 'nothing' };
      const ops = await d.awaitEcho(r.applied, ECHO_TIMEOUT_MS);
      return { status: 'done', touched: touchedOf(ops) };
    } catch (e) {
      if (isApiError(e)) {
        d.notify('ops.history.failed', { message: e.message });
        return { status: 'failed', error: e };
      }
      throw e;
    }
  };

  return {
    undo: () =>
      run(() => d.client.post<OpsApplied>(apiPath`/graphs/${d.graphId}/undo`, { branch: d.branch })),
    redo: () =>
      run(() => d.client.post<OpsApplied>(apiPath`/graphs/${d.graphId}/redo`, { branch: d.branch })),
    revertOp: (opId) =>
      run(() => d.client.post<OpsApplied>(apiPath`/graphs/${d.graphId}/ops/${opId}/revert`)),
    revertTo: (version) =>
      run(() =>
        d.client.post<OpsApplied>(apiPath`/graphs/${d.graphId}/revert`, { branch: d.branch, version }),
      ),
  };
}

// 有冲突时不发请求；HistoryOutcome.failed 需要一个 ApiError 形状的值
function conflictError(): ApiError {
  return new ApiError({ status: 409, code: 'graph_conflict', message: 'conflict pending' });
}
