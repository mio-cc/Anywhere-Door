// W.05 §4.2：Op 层工厂。返回的对象同时实现 OpsHandle（给工作区）和 OpsApi（给面板、画布引擎）。
import { newUlid, type Op, type PortRef, type TypeRef, type Ulid } from '@/lib/protocol';
import { t } from '@/lib/i18n';
import type { OpsFactory, OpsHandle } from '@/state/deps';
import { canvasReadonly } from '@/state/uiStore';
import type { Scope } from '@/state/types';
import { createStore } from 'zustand/vanilla';
import { createGesture } from './gesture';
import { createHistory } from './history';
import { createPresence } from './presence';
import { createQueue } from './queue';
import { bgKey, park, reclaim, register, track, unregister } from './registry';
import type { ConflictState, OpDraft, OpsApi } from './types';
import { precheck } from './validate';
import { fits, inferScope } from './typecheck';

const EMPTY_TYPES: ReadonlyMap<string, TypeRef> = new Map();

export type { OpsApi } from './types';
export { opsFor, useOps } from './useOps';

export function createOpsFactory(o?: { now?: () => number }): OpsFactory {
  const now = o?.now ?? (() => Date.now());
  return (ctx): OpsHandle => {
    const key = bgKey(ctx.graphId, ctx.branch);
    const conflict = createStore<{ value: ConflictState }>()(() => ({ value: null }));
    const notify = (textKey: string, vars?: Record<string, string>): void => {
      ctx.ui.actions.notify({ level: 'info', text: t.dyn(textKey, vars) });
    };
    const model = ctx.store.getState().model;
    const q = createQueue({
      graphId: ctx.graphId,
      branch: ctx.branch,
      writer: ctx.writer,
      client: ctx.client,
      ui: ctx.ui,
      confirmed:
        model ??
        ({
          id: ctx.graphId,
          branch: ctx.branch,
          version: 0,
          head: {},
          nodes: new Map(),
          edges: new Map(),
          notes: new Map(),
          scopes: new Map([['root', { parent: null, depth: 0, nodeIds: [], edgeIds: [], noteIds: [] }]]),
        } as never),
      confirmedVersion: ctx.store.getState().serverVersion,
      notify,
      setConflict: (c) => {
        conflict.setState({ value: c });
      },
    });
    q.adopt(reclaim(key));
    track(key, q.pending);

    const history = createHistory({
      client: ctx.client,
      graphId: ctx.graphId,
      branch: ctx.branch,
      flush: q.flush,
      hasConflict: q.hasConflict,
      awaitEcho: q.awaitEcho,
      scopeOf: (id) => ctx.store.getState().model?.nodes.get(id)?.scope,
      notify,
    });
    const presence = createPresence({
      post: (body) => ctx.client.post(`/graphs/${encodeURIComponent(String(ctx.graphId))}/presence`, body),
      online: () => ctx.ui.getState().net === 'online',
      setTimer: (f, ms) => setTimeout(f, ms),
      clearTimer: (h) => {
        clearTimeout(h as ReturnType<typeof setTimeout>);
      },
    });

    const checkCtx = (scope: Scope) => ({
      scope,
      readonly: canvasReadonly(ctx.ui.getState()) || ctx.ui.getState().net !== 'online',
      defs: ctx.catalog.getState().defs,
    });
    const current = () => ctx.store.getState().model ?? q.model();
    const toOp = (d: OpDraft, groupId: Ulid, coalesceKey?: string): Op =>
      ({
        ...d,
        id: newUlid(now),
        groupId,
        ...(coalesceKey !== undefined ? { coalesceKey } : {}),
      }) as unknown as Op;

    const api: OpsApi = {
      dispatch(input, opts) {
        const list = (Array.isArray(input) ? input : [input]) as readonly OpDraft[];
        const scope = (ctx.store.getState() as { scope?: Scope }).scope ?? 'root';
        for (const d of list) {
          if (d.kind === 'restore_nodes' || d.kind === 'migrate') {
            if (import.meta.env.DEV) throw new Error(`W.05: browser must not send ${d.kind}`);
            return Promise.resolve({ status: 'blocked', reason: 'readonly' });
          }
          const r = precheck(current(), d, checkCtx(scope));
          if (!r.ok) return Promise.resolve({ status: 'blocked', reason: r.reason });
        }
        const groupId = opts?.groupId ?? newUlid(now);
        return q.enqueue(list.map((d) => toOp(d, groupId)));
      },
      check: (input, scope) => precheck(current(), input, checkCtx(scope)),
      canConnect: (from: PortRef, to: PortRef, scope) =>
        precheck(
          current(),
          { kind: 'connect', payload: { edge: { id: 'probe' as unknown as Ulid, from, to } } },
          checkCtx(scope),
        ),
      portTypes: (scope): ReadonlyMap<string, TypeRef> => {
        const defs = ctx.catalog.getState().defs;
        return defs === null ? EMPTY_TYPES : inferScope(current(), scope, defs);
      },
      fits: (src, dst) => {
        const defs = ctx.catalog.getState().defs;
        return defs === null ? true : fits(src, dst, defs.types);
      },
      gesture: (kind, revert) =>
        createGesture(kind, revert, {
          send: (op, g) => q.enqueue([toOp(op, g.groupId, g.coalesceKey)], g.coalesceKey),
          newId: () => newUlid(now),
          now,
          setTimer: (f, ms) => setTimeout(f, ms),
          clearTimer: (h) => {
            clearTimeout(h as ReturnType<typeof setTimeout>);
          },
        }),
      undo: () => history.undo(),
      redo: () => history.redo(),
      revertOp: (id) => history.revertOp(id),
      revertTo: (v) => history.revertTo(v),
      setEditing: (scope, ids) => {
        presence.setEditing(scope, ids);
      },
      conflict,
      resolveConflict: q.resolveConflict,
      pending: q.pending,
    };
    register(ctx.store, api);

    return {
      ingestRemote: q.ingestRemote,
      onStreamOpen: q.onStreamOpen,
      reload: q.reload,
      flush: q.flush,
      dispose() {
        presence.dispose();
        unregister(ctx.store);
        track(key, null);
        park(key, q.dispose(), (e) => {
          e.resolve({ status: 'dropped', reason: 'dependency' });
        });
      },
    };
  };
}
