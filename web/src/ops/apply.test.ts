import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { describe, expect, test } from 'vitest';
import { fromWire, type Graph, type Op, type Ulid } from '@/lib/protocol';
import { fromDoc, toDoc } from '@/state/graphModel';
import { applyOp, isOptimistic } from './apply';

type Vec = { name: string; kind: string; payload: unknown; valid: boolean };
const vectors = JSON.parse(
  readFileSync(fileURLToPath(new URL('../../../schema/examples/op_vectors.json', import.meta.url)), 'utf8'),
) as Vec[];

const P = '01JD8X3Q5V7W9Y2Z4A6B8C0D';
const [N1, N2, E3, T4, C5] = [`${P}1E`, `${P}2F`, `${P}3G`, `${P}4H`, `${P}5J`];

// op_vectors.json 没有配套的图；这里搭最小底图（只读 schema/examples，不改文件）
function baseWire(kind: string): unknown {
  const nodes: object[] = [
    { id: N2, type: 'Agent', pos: { x: 600, y: 200 } },
    { id: C5, type: '循环', pos: { x: 0, y: 400 }, children: { nodes: [], edges: [] } },
  ];
  if (kind !== 'add_node')
    nodes.unshift({
      id: N1,
      type: 'Agent',
      pos: { x: 400, y: 200 },
      params: { temperature: 0.2 },
      promoted: ['temperature'],
    });
  const edges =
    kind === 'connect' || kind === 'add_node'
      ? []
      : [{ id: E3, from: { node: N1, port: 'out' }, to: { node: N2, port: 'in' } }];
  const notes = kind === 'add_note' ? [] : [{ id: T4, pos: { x: 40, y: 40 }, text: 'x' }];
  return {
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
    root: { nodes, edges, notes },
  };
}
const model = (kind: string) => fromDoc(fromWire<Graph>('Graph', baseWire(kind)));
const opOf = (kind: string, payload: unknown): Op => fromWire<Op>('Op', { id: `${P}9Z`, kind, payload });

describe('apply', () => {
  test('W05-T16 本地应用一致', () => {
    const opt = vectors.filter((v) => v.valid && isOptimistic(v.kind as Op['kind']));
    expect(opt.length).toBe(26);
    for (const v of opt) {
      const m = model(v.kind);
      const before = JSON.stringify(toDoc(m));
      const { next, touched } = applyOp(m, opOf(v.kind, v.payload));
      expect(JSON.stringify(toDoc(m)), v.name).toBe(before);
      const doc = toDoc(next);
      expect(toDoc(fromDoc(doc)), v.name).toEqual(doc);
      for (const [id, n] of m.nodes)
        if (!touched.nodes.has(id) && next.nodes.has(id)) expect(next.nodes.get(id), v.name).toBe(n);
    }
  });

  test('W05-T19 不乐观的 Op', () => {
    expect(isOptimistic('group')).toBe(false);
    const m = model('x');
    const echo = opOf('group', {
      scope: 'root',
      node_ids: [N1, N2],
      new_id: `${P}6K`,
      label: 'g',
      rewire: [],
    });
    const { next } = applyOp(m, echo);
    expect(next.nodes.get(`${P}6K` as Ulid)?.isContainer).toBe(true);
    expect(next.nodes.get(N1 as Ulid)?.scope).toBe(`${P}6K`);
    expect(next.scopes.has(`${P}6K` as never)).toBe(true);
  });

  test('W05-T22 容器节点', () => {
    const m = model('add_node');
    const loop = {
      id: `${P}7M`,
      type: '循环',
      pos: { x: 0, y: 0 },
      children: {
        nodes: [
          { id: `${P}8N`, type: '子图端口', pos: { x: 0, y: 0 }, params: { role: 'entry' } },
          { id: `${P}8P`, type: '子图端口', pos: { x: 0, y: 0 }, params: { role: 'exit' } },
        ],
        edges: [],
      },
    };
    const { next } = applyOp(m, opOf('add_node', { scope: 'root', node: loop }));
    expect(next.scopes.get(`${P}7M` as never)?.nodeIds).toEqual([`${P}8N`, `${P}8P`]);
  });
});
