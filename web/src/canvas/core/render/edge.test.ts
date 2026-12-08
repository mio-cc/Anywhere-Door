import { describe, expect, test, vi } from 'vitest';
import type * as Sel from '@/state/graphSelectors';
import { createScene } from '../scene';
import type { EngineCtx, SceneChange } from '../types';

const world: { edges: Record<string, unknown>[] } = { edges: [] };
vi.mock('@/state/graphSelectors', async (orig) => ({
  ...(await orig<typeof Sel>()),
  edgesIn: () => world.edges,
}));
const { createEdgeLayer } = await import('./edge');

const fmt = (k: string, a?: Record<string, string | number>) =>
  k === 'canvas.edge.aria' && a
    ? `${String(a['from'])} 的 ${String(a['fromPort'])} 连到 ${String(a['to'])} 的 ${String(a['toPort'])}`
    : k;

function setup(o: { level?: number; reduce?: boolean; cat?: string } = {}) {
  const root = document.createElement('div');
  const scene = createScene(root, 'main', (k) => k);
  const nodes = new Map<string, Record<string, unknown>>();
  for (const n of ['a', 'b', 'c', 'd']) nodes.set(n, { id: n, type: n, scope: 'root' });
  nodes.set('a', { id: 'a', type: 'Agent', label: '执行者', scope: 'root' });
  nodes.set('b', { id: 'b', type: 'Agent', label: '验收者', scope: 'root' });
  const edges = new Map<string, Record<string, unknown>>();
  const q: (() => void)[] = [];
  const pooled = new Map<string, SVGGElement>();
  const edgePath = vi.fn((id: string) => (id === 'bad' ? null : { d: `M0,0C${id}`, mid: { x: 0, y: 0 } }));
  const ctx = {
    deps: { t: fmt, theme: { reducedMotion: () => o.reduce ?? false } },
    scene,
    frame: { request: (_p: string, f: () => void) => q.push(f) },
    model: () => ({ nodes, edges }),
    scope: () => 'root',
    lod: { level: () => o.level ?? 1 },
    geom: {
      edgePath,
      shape: () => ({ outPorts: [{ name: 'result', cat: o.cat ?? 'ctx' }] }),
      box: () => ({ x: 0, y: 0, w: 100, h: 40 }),
      bezier: () => ({ d: 'M0,0C1', mid: { x: 0, y: 0 } }),
    },
    pool: {
      edge: (id: string) => {
        const g = document.createElementNS('http://www.w3.org/2000/svg', 'g');
        g.setAttribute('class', 'hx-edge');
        pooled.set(id, g);
        return g;
      },
      release: vi.fn((_k: string, id: string) => {
        pooled.get(id)?.remove();
        pooled.delete(id);
      }),
    },
  } as unknown as EngineCtx;
  const add = (id: string, from: string, to: string) => {
    edges.set(id, {
      id,
      scope: 'root',
      from: { node: from, port: 'result' },
      to: { node: to, port: '上下文' },
    });
    world.edges = [...edges.values()];
  };
  const full: SceneChange = {
    full: true,
    nodes: new Set(),
    edges: new Set(),
    notes: new Set(),
    structure: false,
  };
  const flush = () => {
    for (const f of q.splice(0)) f();
  };
  return { ctx, scene, edges, add, full, flush, edgePath, layer: createEdgeLayer(ctx) };
}
const gs = (h: ReturnType<typeof setup>) => h.scene.edgeBase.querySelectorAll<SVGGElement>('g.hx-edge');
const one = (h: ReturnType<typeof setup>, id: string) =>
  h.scene.edgeBase.querySelector<SVGGElement>(`[data-edge-id="${id}"]`)!;

describe('W.06.04 连线层', () => {
  test('W0604-T1 同步', () => {
    const h = setup();
    h.add('e1', 'a', 'b');
    h.add('e2', 'a', 'c');
    h.add('e3', 'b', 'c');
    h.add('e4', 'c', 'd');
    h.layer.sync(h.full);
    h.flush();
    expect(gs(h).length).toBe(4);
    for (const g of gs(h)) {
      const ps = [...g.querySelectorAll('path')];
      expect(ps.length).toBe(3);
      expect(new Set(ps.map((p) => p.getAttribute('d'))).size).toBe(1);
    }
    h.edges.delete('e4');
    world.edges = [...h.edges.values()];
    h.layer.sync(h.full);
    expect(gs(h).length).toBe(3);
  });

  test('W0604-T2 颜色', () => {
    const h = setup();
    h.add('e1', 'a', 'b');
    h.layer.sync(h.full);
    expect(one(h, 'e1').style.getPropertyValue('--_ec')).toBe('var(--hx-type-ctx)');
    const l = setup({ cat: 'list' });
    l.add('e1', 'a', 'b');
    l.layer.sync(l.full);
    expect(one(l, 'e1').style.getPropertyValue('--_ec')).toBe('var(--hx-type-list)');
  });

  test('W0604-T3 只算相连', () => {
    const h = setup();
    h.add('e1', 'a', 'b');
    h.add('e2', 'a', 'c');
    h.add('e3', 'c', 'd');
    h.layer.sync(h.full);
    h.flush();
    h.edgePath.mockClear();
    h.layer.updateFor(['a'] as never);
    h.flush();
    expect(h.edgePath).toHaveBeenCalledTimes(2);
  });

  test('W0604-T4 改接', () => {
    const h = setup();
    h.add('e1', 'a', 'b');
    h.layer.sync(h.full);
    h.flush();
    const g = one(h, 'e1');
    h.add('e1', 'a', 'c');
    h.edgePath.mockImplementation(() => ({ d: 'M9,9', mid: { x: 0, y: 0 } }));
    h.layer.sync({ ...h.full, full: false, edges: new Set(['e1']) as never });
    h.flush();
    expect(one(h, 'e1')).toBe(g);
    expect(g.querySelector('path')!.getAttribute('d')).toBe('M9,9');
    expect(h.layer.ofNode('c' as never)).toEqual(['e1']);
    expect(h.layer.ofNode('b' as never)).toEqual([]);
  });

  test('W0604-T5 选中', async () => {
    const h = setup();
    for (const i of [1, 2, 3]) h.add(`e${String(i)}`, 'a', 'b');
    h.layer.sync(h.full);
    h.layer.paintSelection(new Set(['e1']) as never);
    let n = 0;
    const mo = new MutationObserver((r) => {
      n += r.filter((x) => x.attributeName === 'class').length;
    });
    mo.observe(h.scene.edgeBase, { subtree: true, attributes: true });
    h.layer.paintSelection(new Set(['e2']) as never);
    await Promise.resolve();
    mo.disconnect();
    expect(n).toBe(2);
  });

  test('W0604-T6 运行', () => {
    const h = setup();
    h.add('e1', 'a', 'b');
    h.layer.sync(h.full);
    const g = one(h, 'e1');
    h.layer.setRun('e1' as never, 'done');
    expect(g.classList.contains('is-done')).toBe(true);
    h.layer.setRun('e1' as never, 'inactive');
    expect(g.classList.contains('is-inactive')).toBe(true);
    expect(g.classList.contains('is-done')).toBe(false);
    h.layer.setRun('e1' as never, 'idle');
    expect(g.classList.contains('is-inactive')).toBe(false);
    h.layer.setFlow('e1' as never, true);
    expect(h.scene.edgeFlow.querySelectorAll('path').length).toBe(1);
    h.layer.setFlow('e1' as never, false);
    expect(h.scene.edgeFlow.querySelectorAll('path').length).toBe(0);
  });

  test('W0604-T7 LOD 3 无流动', () => {
    const h = setup({ level: 3 });
    h.add('e1', 'a', 'b');
    h.layer.sync(h.full);
    h.layer.setFlow('e1' as never, true);
    expect(h.scene.edgeFlow.querySelectorAll('path').length).toBe(0);
  });

  test('W0604-T8 减少动效', () => {
    const h = setup({ reduce: true });
    h.add('e1', 'a', 'b');
    h.layer.sync(h.full);
    h.layer.setFlow('e1' as never, true);
    expect(one(h, 'e1').classList.contains('is-flow')).toBe(true);
    expect(h.scene.edgeFlow.querySelectorAll('path').length).toBe(0);
  });

  test('W0604-T9 端口不存在', () => {
    const h = setup();
    h.add('bad', 'a', 'b');
    h.layer.sync(h.full);
    h.flush();
    const g = one(h, 'bad');
    expect(g.classList.contains('is-bad')).toBe(true);
    expect(g.querySelector('path')!.getAttribute('d')).toBe('M100,20L0,20');
  });

  test('W0604-T10 预览', () => {
    const h = setup();
    h.layer.preview({ x: 0, y: 0 }, { x: 10, y: 10 }, 'bad', 'gen');
    const p = h.scene.edgePreview;
    expect(p.classList.contains('is-visible')).toBe(true);
    expect(p.classList.contains('is-bad')).toBe(true);
    h.layer.preview(null);
    expect(p.classList.contains('is-visible')).toBe(false);
  });

  test('W0604-T11 可访问名称', () => {
    const h = setup();
    h.edges.set('e1', {
      id: 'e1',
      scope: 'root',
      from: { node: 'a', port: '结果' },
      to: { node: 'b', port: '上下文' },
    });
    world.edges = [...h.edges.values()];
    h.layer.sync(h.full);
    expect(one(h, 'e1').getAttribute('aria-label')).toBe('执行者 的 结果 连到 验收者 的 上下文');
  });
});
