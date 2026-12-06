import { describe, expect, test } from 'vitest';
import type { Graph, NodeDef, TypeDef } from '@/lib/protocol';
import { fromDoc } from '@/state/graphModel';
import { precheck, type CheckCtx } from './validate';
import type { OpDraft } from './types';

const def = (
  name: string,
  inputs: Record<string, object>,
  outputs: Record<string, object>,
  params: Record<string, object> = {},
): NodeDef => ({ name, params, ports: { inputs, outputs } }) as unknown as NodeDef;
const defs = {
  registryHash: 'h',
  summaries: [],
  full: new Map<string, NodeDef>([
    [
      'A',
      def(
        'A',
        {},
        { out: { type: 'X@1' } },
        { fixed: { type: 'string', label: 'f', lock: 'def' }, free: { type: 'string', label: 'g' } },
      ),
    ],
    [
      'B',
      def(
        'B',
        { in: { type: 'X@1' }, many: { type: 'X@1', multi: true }, y: { type: 'Y@1' } },
        { out: { type: 'X@1' } },
      ),
    ],
  ]),
  types: new Map<string, TypeDef>([
    ['X@1', { name: 'X', major: 1, minor: 0 }],
    ['Y@1', { name: 'Y', major: 1, minor: 0 }],
  ]),
};
const node = (id: string, type: string, extra: object = {}) => ({ id, type, pos: { x: 0, y: 0 }, ...extra });
const model = (edges: object[] = [], frozen = false) =>
  fromDoc({
    id: 'G',
    branch: 'main',
    version: 1,
    schemaVersion: '1.0',
    title: 't',
    packages: [],
    mandates: [],
    meta: {},
    root: {
      nodes: [
        node('a', 'A', frozen ? { lock: 'frozen', label: '甲' } : {}),
        node('b', 'B'),
        node('c', 'B'),
        node('k', 'B', { children: { nodes: [node('i', 'B')], edges: [] } }),
      ],
      edges,
    },
  } as unknown as Graph);
const ctx: CheckCtx = { scope: 'root', readonly: false, defs };
const conn = (fn: string, fp: string, tn: string, tp: string): OpDraft =>
  ({
    kind: 'connect',
    payload: { edge: { id: 'E9', from: { node: fn, port: fp }, to: { node: tn, port: tp } } },
  }) as unknown as OpDraft;
const op = (kind: string, payload: object): OpDraft => ({ kind, payload }) as unknown as OpDraft;
const E = (id: string, fn: string, tn: string, tp = 'in') => ({
  id,
  from: { node: fn, port: 'out' },
  to: { node: tn, port: tp },
});

describe('validate', () => {
  test('W05-T15/预检 P1–P11', () => {
    const m = model();
    const setFree = op('set_param', { node: 'a', key: 'free', to: 'v' });
    // P1
    expect(precheck(m, setFree, { ...ctx, readonly: true })).toMatchObject({ ok: false, reason: 'readonly' });
    expect(precheck(m, setFree, ctx).ok).toBe(true);
    // P2
    expect(precheck(model([], true), setFree, ctx)).toMatchObject({
      ok: false,
      reason: 'frozen',
      vars: { label: '甲' },
    });
    expect(precheck(model([], true), op('set_lock', { node: 'a', to: 'none' }), ctx).ok).toBe(true);
    // P3
    expect(precheck(m, op('set_param', { node: 'a', key: 'fixed', to: 'v' }), ctx)).toMatchObject({
      reason: 'param_locked',
      textKey: 'ops.precheck.paramLocked',
    });
    // P4
    expect(precheck(m, op('add_node', { scope: 'root', node: node('n', 'Z') }), ctx)).toMatchObject({
      reason: 'unknown_type',
      vars: { type: 'Z' },
    });
    expect(precheck(m, op('add_node', { scope: 'root', node: node('n', 'A') }), ctx).ok).toBe(true);
    // P5
    expect(precheck(m, conn('a', 'nope', 'b', 'in'), ctx)).toMatchObject({ reason: 'no_port' });
    expect(precheck(m, conn('b', 'in', 'c', 'out'), ctx)).toMatchObject({ reason: 'direction' });
    expect(precheck(m, conn('a', 'out', 'i', 'in'), ctx)).toMatchObject({ reason: 'cross_scope' });
    // P6
    expect(precheck(m, conn('a', 'out', 'b', 'y'), ctx)).toMatchObject({
      reason: 'incompatible',
      textKey: 'assign.C10',
    });
    expect(precheck(m, conn('a', 'out', 'b', 'in'), ctx).ok).toBe(true);
    // P7
    expect(precheck(model([E('e1', 'b', 'c')]), conn('c', 'out', 'b', 'in'), ctx)).toMatchObject({
      reason: 'cycle',
    });
    // P8
    expect(precheck(model([E('e1', 'a', 'b')]), conn('a', 'out', 'b', 'in'), ctx)).toMatchObject({
      reason: 'duplicate_edge',
    });
    // P9
    expect(precheck(model([E('e1', 'c', 'b')]), conn('a', 'out', 'b', 'in'), ctx)).toMatchObject({
      ok: true,
      replaces: 'e1',
    });
    expect(
      precheck(model([E('e1', 'c', 'b', 'many')]), conn('a', 'out', 'b', 'many'), ctx),
    ).not.toHaveProperty('replaces');
    // P10
    expect(
      precheck(m, op('group', { scope: 'root', node_ids: ['a'], new_id: 'g', label: 'x' }), ctx),
    ).toMatchObject({ reason: 'group_invalid' });
    expect(
      precheck(m, op('group', { scope: 'root', node_ids: ['a', 'i'], new_id: 'g', label: 'x' }), ctx),
    ).toMatchObject({ reason: 'group_invalid' });
    expect(
      precheck(m, op('group', { scope: 'root', node_ids: ['a', 'b'], new_id: 'g', label: 'x' }), ctx).ok,
    ).toBe(true);
    // P11
    expect(precheck(m, op('set_label', { node: 'a', to: '' }), ctx)).toMatchObject({
      reason: 'label_length',
    });
    expect(precheck(m, op('set_label', { node: 'a', to: '字'.repeat(80) }), ctx).ok).toBe(true);
    expect(
      precheck(m, op('set_tags', { node: 'a', to: Array.from({ length: 17 }, (_, i) => String(i)) }), ctx),
    ).toMatchObject({ reason: 'too_many_tags' });
    expect(precheck(m, op('set_tags', { node: 'a', to: ['x'] }), ctx).ok).toBe(true);
  });

  test('W05-T15 类型未加载时 uncertain，急停不拦用户 set_param（K82）', () => {
    const m = model();
    expect(precheck(m, conn('a', 'out', 'b', 'in'), { ...ctx, defs: null })).toEqual({
      ok: true,
      uncertain: true,
    });
    expect(precheck(m, op('set_param', { node: 'a', key: 'free', to: 'v' }), ctx).ok).toBe(true);
  });
});
