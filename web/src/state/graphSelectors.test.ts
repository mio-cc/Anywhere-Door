import { readFileSync } from 'node:fs';
import { fileURLToPath, URL } from 'node:url';
import { describe, expect, it } from 'vitest';
import { fromWire, type Graph, type Node, type Ulid } from '@/lib/protocol';
import { fromDoc } from './graphModel';
import {
  boundaryLinks,
  crumbs,
  isDeep,
  modelTouched,
  nodesIn,
  scopeExists,
  stats,
  structureTree,
  type TreeItem,
} from './graphSelectors';

const U = (s: string): Ulid => s as unknown as Ulid;
function load(name: string): Graph {
  const p = fileURLToPath(new URL(`../../../schema/examples/${name}`, import.meta.url));
  return fromWire<Graph>('Graph', JSON.parse(readFileSync(p, 'utf8')) as unknown);
}

const LOOP = U('01JDNA00000000000000000005'); // 闭环迭代
const COLLECT = U('01JDNB00000000000000000012'); // 资料采集
const THINK = U('01JDNB00000000000000000004'); // 智囊团
const POOL = U('01JDNB00000000000000000011'); // 执行池

function deepGraph(levels: number): Graph {
  let inner: Node | undefined;
  for (let i = levels; i >= 1; i -= 1) {
    const id = U(`01JDNX0000000000000000000${String(i)}`);
    inner = {
      id,
      type: '循环',
      pos: { x: 0, y: 0 },
      children: { nodes: inner === undefined ? [] : [inner], edges: [] },
    };
  }
  const g = load('graph_minimal.json');
  return { ...g, root: { ...g.root, nodes: inner === undefined ? [] : [inner] } };
}

describe('graphSelectors', () => {
  it('W0301-T4 选择器', () => {
    const m = fromDoc(load('graph_loop.json'));

    const c = crumbs(m, COLLECT);
    expect(c.map((x) => x.label)).toEqual(['', '闭环迭代', '资料采集']);
    expect(c.map((x) => x.scope)).toEqual(['root', LOOP, COLLECT]);

    const tree = structureTree(m);
    expect(tree.label).toBe('');
    expect(tree.scope).toBe('root');
    expect(tree.depth).toBe(0);
    expect(tree.nodeCount).toBe(7);
    expect(tree.children.map((t) => t.nodeId)).toEqual([LOOP]);
    const loop = tree.children[0] as TreeItem;
    expect(loop.label).toBe('闭环迭代');
    expect(loop.depth).toBe(1);
    expect(loop.nodeCount).toBe(16);
    expect(loop.children.map((t) => t.nodeId)).toEqual([THINK, POOL, COLLECT]);
    expect(loop.children.map((t) => t.depth)).toEqual([2, 2, 2]);
    expect(loop.children.map((t) => t.nodeCount)).toEqual([5, 6, 11]);
    expect(loop.children.every((t) => t.children.length === 0)).toBe(true);

    // 手工数：根图 7、闭环迭代 16（端口 2）、智囊团 5（端口 3）、执行池 6（端口 3）、资料采集 11（端口 3）
    expect(stats(m)).toEqual({ layers: 3, subgraphs: 4, nodes: 45 - 11 });

    const deep = fromDoc(deepGraph(5));
    expect(isDeep(deep, U('01JDNX00000000000000000005'))).toBe(true);
    expect(isDeep(deep, U('01JDNX00000000000000000004'))).toBe(false);
    expect(isDeep(m, COLLECT)).toBe(false);

    expect(boundaryLinks(m, COLLECT)).toEqual([
      { dir: 'in', outer: { nodeId: POOL, label: '执行池', port: 'results' }, inner: 'in' },
      {
        dir: 'out',
        outer: { nodeId: U('01JDNB00000000000000000013'), label: '验收者配方', port: 'in' },
        inner: 'out',
      },
    ]);
    expect(boundaryLinks(m, 'root')).toEqual([]);

    expect(scopeExists(m, COLLECT)).toBe(true);
    expect(scopeExists(m, U('01JDNA00000000000000000001'))).toBe(false);
  });

  it('W0301-T5/选择器缓存', () => {
    const g = load('graph_loop.json');
    const m = fromDoc(g);
    const a = nodesIn(m, LOOP);
    expect(nodesIn(m, LOOP)).toBe(a);
    expect(crumbs(m, COLLECT)).toBe(crumbs(m, COLLECT));
    expect(structureTree(m)).toBe(structureTree(m));
    expect(stats(m)).toBe(stats(m));
    const next = fromDoc(g);
    const b = nodesIn(next, LOOP);
    expect(b).not.toBe(a);
    expect(b).toEqual(a);
  });

  it('W0301-T10 AI 角标', () => {
    const byModel = { origin: { actor: { kind: 'model' as const, id: 'm1' } } };
    expect(modelTouched(byModel)).toBe(true);
    const byUser = { origin: { actor: { kind: 'user' as const, id: 'local' } } };
    expect(modelTouched(byUser)).toBe(false);
    expect(modelTouched({})).toBe(false);
  });
});
