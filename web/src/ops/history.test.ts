import { describe, expect, test } from 'vitest';
import { ApiError, type Op, type OpsApplied, type Ulid } from '@/lib/protocol';
import type { RestClient } from '@/state/deps';
import type { Scope } from '@/state/types';
import { createHistory, type HistoryDeps } from './history';

const U = (s: string): Ulid => s as unknown as Ulid;
const applied = (ids: string[]): OpsApplied => ({
  applied: ids.map(U),
  diags: [],
  idMap: {},
  rebased: false,
  version: 2,
});

function setup(o: { res?: OpsApplied; err?: Error; conflict?: boolean } = {}) {
  const log: string[] = [];
  const notes: string[] = [];
  const client = {
    post: (path: string) => {
      log.push(`post ${path}`);
      if (o.err !== undefined) return Promise.reject(o.err);
      return Promise.resolve(o.res ?? applied([]));
    },
  } as unknown as RestClient;
  const deps: HistoryDeps = {
    client,
    graphId: U('G1'),
    branch: 'main',
    flush: () => {
      log.push('flush');
      return Promise.resolve();
    },
    hasConflict: () => o.conflict === true,
    awaitEcho: (ids) =>
      Promise.resolve(
        ids.map((id) => ({ id, kind: 'set_param', target: { nodes: [U('N1')] } }) as unknown as Op),
      ),
    scopeOf: (): Scope => U('C1'),
    notify: (k) => notes.push(k),
  };
  return { h: createHistory(deps), log, notes };
}

describe('history', () => {
  test('W05-T18 撤销', async () => {
    const a = setup();
    expect(await a.h.undo()).toEqual({ status: 'nothing' });
    expect(a.log).toEqual(['flush', 'post /graphs/G1/undo']);

    const b = setup({ res: applied(['O1']) });
    expect(await b.h.undo()).toEqual({ status: 'done', touched: [{ scope: 'C1', nodes: ['N1'] }] });

    const c = setup({
      err: new ApiError({ status: 409, code: 'graph_conflict', message: '该节点已被删除' }),
    });
    expect((await c.h.redo()).status).toBe('failed');
    expect(c.notes).toEqual(['ops.history.failed']);

    const d = setup({ conflict: true });
    expect((await d.h.undo()).status).toBe('failed');
    expect(d.log).toEqual([]);
  });
});
