import { describe, expect, test } from 'vitest';
import { fromWire, type Graph, type Op } from '@/lib/protocol';
import { fromDoc } from '@/state/graphModel';
import { classify, writeSet } from './merge';

const P = '01JD8X3Q5V7W9Y2Z4A6B8C0D';
const [N1, N2] = [`${P}1E`, `${P}2F`];
const model = (withN1 = true) =>
  fromDoc(
    fromWire<Graph>('Graph', {
      id: '01JDGRAPH0000000000000000A',
      schema_version: '1.0',
      version: 1,
      branch: 'main',
      title: 't',
      packages: [],
      mandates: [],
      meta: {
        created_at: '2026-11-23T05:00:00.000Z',
        updated_at: '2026-11-23T05:00:00.000Z',
        created_by: { kind: 'user', id: 'local' },
      },
      root: {
        nodes: [
          ...(withN1 ? [{ id: N1, type: 'Agent', pos: { x: 0, y: 0 } }] : []),
          { id: N2, type: 'Agent', pos: { x: 0, y: 0 } },
        ],
        edges: [],
      },
    }),
  );
const op = (kind: string, payload: unknown): Op => fromWire<Op>('Op', { id: `${P}9Z`, kind, payload });
const setP = (key: string, to: unknown) => op('set_param', { node: N1, key, to });

describe('merge', () => {
  test('W05-T6 409 自动合并（classify：不同参数 keep）', () => {
    expect(writeSet(setP('a', 1)).has(`param:${N1}:a`)).toBe(true);
    expect(classify(setP('a', 1), [setP('b', 2)], model())).toBe('keep');
  });

  test('W05-T7 409 冲突（classify：同一参数不同值 clash）', () => {
    expect(classify(setP('a', 1), [setP('a', 2)], model())).toBe('clash');
    expect(
      classify(op('set_label', { node: N1, to: 'x' }), [op('set_label', { node: N1, to: 'y' })], model()),
    ).toBe('clash');
  });

  test('W05-T8 409 同值与已删除', () => {
    expect(classify(setP('a', 1), [setP('a', 1)], model())).toBe('same');
    expect(classify(op('remove_nodes', { ids: [N1] }), [op('remove_nodes', { ids: [N1] })], model())).toBe(
      'same',
    );
    expect(classify(setP('a', 1), [op('remove_nodes', { ids: [N1] })], model(false))).toBe('gone');
    expect(
      classify(
        op('move_nodes', { moves: [{ id: N2, to: { x: 1, y: 1 } }] }),
        [op('move_nodes', { moves: [{ id: N2, to: { x: 2, y: 2 } }] })],
        model(),
      ),
    ).toBe('keep');
  });
});
