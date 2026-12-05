import { readFileSync } from 'node:fs';
import { fileURLToPath, URL } from 'node:url';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { fromWire, toWire, type Graph, type Node, type Ulid } from '@/lib/protocol';
import { fromDoc, toDoc } from './graphModel';

function raw(name: string): unknown {
  const p = fileURLToPath(new URL(`../../../schema/examples/${name}`, import.meta.url));
  return JSON.parse(readFileSync(p, 'utf8')) as unknown;
}
const load = (name: string): Graph => fromWire<Graph>('Graph', raw(name));
const norm = (v: unknown): unknown => JSON.parse(JSON.stringify(v)) as unknown;
const U = (s: string): Ulid => s as unknown as Ulid;
const withRootNodes = (g: Graph, extra: readonly Node[]): Graph => ({
  ...g,
  root: { ...g.root, nodes: [...g.root.nodes, ...extra] },
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe('graphModel', () => {
  it('W0301-T1 往返', () => {
    for (const name of ['graph_loop.json', 'graph_minimal.json']) {
      const g = load(name);
      expect(norm(toWire('Graph', toDoc(fromDoc(g))))).toEqual(norm(raw(name)));
    }
    const g = load('graph_loop.json');
    const [first, ...others] = g.root.nodes;
    if (first === undefined) throw new Error('fixture');
    const patched: Graph = {
      ...g,
      root: {
        ...g.root,
        nodes: [{ ...first, params: { ...(first.params ?? {}), x_extra: { keep: 1 } } }, ...others],
      },
    };
    const back = toDoc(fromDoc(patched));
    expect(back.root.nodes[0]?.params?.['x_extra']).toEqual({ keep: 1 });
  });

  it('W0301-T2 索引一致', () => {
    const m = fromDoc(load('graph_loop.json'));
    for (const n of m.nodes.values()) {
      const s = m.scopes.get(n.scope);
      expect(s).toBeDefined();
      expect(s?.nodeIds).toContain(n.id);
    }
    expect(m.scopes.get('root')?.depth).toBe(0);
    expect(m.scopes.get(U('01JDNA00000000000000000005'))?.depth).toBe(1);
    expect(m.scopes.get(U('01JDNB00000000000000000012'))?.depth).toBe(2);
    const id = U('01JDNZ00000000000000000001');
    const g = withRootNodes(load('graph_minimal.json'), [
      {
        id,
        type: '子图引用',
        pos: { x: 0, y: 0 },
        ref: { name: '资料采集', version: '1.0.0', pin: 'snapshot' },
      },
    ]);
    expect(fromDoc(g).nodes.get(id)?.isContainer).toBe(false);
  });

  it('W0301-T3 重复 ID', () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const id = U('01JDNZ00000000000000000002');
    const g = withRootNodes(load('graph_minimal.json'), [
      { id, type: '资源', label: 'first', pos: { x: 0, y: 0 } },
      { id, type: '资源', label: 'second', pos: { x: 1, y: 1 } },
    ]);
    const m = fromDoc(g);
    expect(m.nodes.get(id)?.label).toBe('first');
    expect(m.scopes.get('root')?.nodeIds).toEqual([id]);
    expect(spy).toHaveBeenCalledTimes(1);
  });
});
