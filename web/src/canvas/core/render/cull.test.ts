import { afterEach, describe, expect, test, vi } from 'vitest';
import type { EngineCtx, Rect } from '../types';

type N = { id: string; x: number; y: number };
type E = { id: string; from: { node: string; port: string }; to: { node: string; port: string } };
const world: { nodes: N[]; edges: E[] } = { nodes: [], edges: [] };

vi.mock('@/state/graphSelectors', () => ({
  nodesIn: () => world.nodes,
  edgesIn: () => world.edges,
}));

const { createCull, visibleRect, edgeBox, CULL_MARGIN } = await import('./cull');

// 测试里用普通字符串 ID；只在类型上放宽，不改行为
type Loose = Omit<ReturnType<typeof createCull>, 'visible' | 'pin'> & {
  visible(id: string): boolean;
  pin(ids: Iterable<string>): () => void;
};
const loose = (c: ReturnType<typeof createCull>): Loose => c;

const W = 100;
const H = 50;
const inter = (a: Rect, b: Rect) =>
  a.x <= b.x + b.w && b.x <= a.x + a.w && a.y <= b.y + b.h && b.y <= a.y + a.h;

function makeCtx() {
  let view = { x: 0, y: 0, k: 1 };
  let queue: (() => void)[] = [];
  const els = new Map<string, HTMLDivElement>();
  const edgeEls = new Map<string, SVGGElement>();
  const byId = () => new Map(world.nodes.map((n) => [n.id, n]));
  const query = vi.fn((r: Rect) =>
    world.nodes.filter((n) => inter({ x: n.x, y: n.y, w: W, h: H }, r)).map((n) => n.id),
  );
  const el = (id: string) => {
    let e = els.get(id);
    if (!e) {
      e = document.createElement('div');
      els.set(id, e);
    }
    return e;
  };
  const edge = (id: string) => {
    let e = edgeEls.get(id);
    if (!e) {
      e = document.createElementNS('http://www.w3.org/2000/svg', 'g');
      edgeEls.set(id, e);
    }
    return e;
  };
  const ctx = {
    model: () => ({}),
    scope: () => 'root',
    view: () => view,
    viewport: () => ({ w: 1000, h: 600 }),
    frame: { request: (_p: string, t: () => void) => queue.push(t) },
    geom: {
      query,
      portPos: (ref: { node: string }, dir: 'in' | 'out') => {
        const n = byId().get(ref.node);
        return { x: (n?.x ?? 0) + (dir === 'out' ? W : 0), y: (n?.y ?? 0) + H / 2 };
      },
    },
    nodes: { el },
    pool: { has: () => true, edge },
  } as unknown as EngineCtx;
  const flush = () => {
    const q = queue;
    queue = [];
    const seen = new Set<() => void>();
    for (const t of q) {
      if (seen.has(t)) continue;
      seen.add(t);
      t();
    }
  };
  return { ctx, flush, query, el, edge, setView: (v: typeof view) => (view = v) };
}

function fill(n: number, at = { x: 0, y: 0 }) {
  for (let i = 0; i < n; i++) world.nodes.push({ id: `f${String(i)}`, x: at.x, y: at.y });
}

afterEach(() => {
  world.nodes = [];
  world.edges = [];
  vi.useRealTimers();
});

describe('W.06.05 视口裁剪', () => {
  test('W0605-T6 开关', () => {
    const h = makeCtx();
    const c = loose(createCull(h.ctx));
    fill(148);
    world.nodes.push({ id: 'far', x: 5000, y: 0 });
    c.recull();
    h.flush();
    expect(c.culling()).toBe(false);
    expect(c.visible('far')).toBe(true);
    world.nodes.push({ id: 'x1', x: 0, y: 0 }, { id: 'x2', x: 0, y: 0 });
    c.recull();
    h.flush();
    expect(c.culling()).toBe(true);
    expect(h.el('far').classList.contains('is-culled')).toBe(true);
    world.nodes.pop();
    c.recull();
    h.flush();
    expect(c.culling()).toBe(false);
    expect(h.el('far').classList.contains('is-culled')).toBe(false);
    c.dispose();
  });

  test('W0605-T7 裁剪结果', () => {
    expect(visibleRect({ x: 0, y: 0, k: 1 }, { w: 1000, h: 600 }, CULL_MARGIN)).toEqual({
      x: -200,
      y: -200,
      w: 1400,
      h: 1000,
    });
    const h = makeCtx();
    const c = loose(createCull(h.ctx));
    fill(151);
    world.nodes.push({ id: 'out', x: 2000, y: 0 }, { id: 'near', x: 1100, y: 0 });
    c.recull();
    h.flush();
    expect(c.visible('out')).toBe(false);
    expect(h.el('out').classList.contains('is-culled')).toBe(true);
    expect(c.visible('near')).toBe(true);
    expect(h.el('near').classList.contains('is-culled')).toBe(false);
    c.dispose();
  });

  test('W0605-T8 连线', () => {
    const b = edgeBox({ x: 0, y: 0 }, { x: 100, y: 0 });
    expect(b.x).toBeLessThan(0);
    const h = makeCtx();
    const c = loose(createCull(h.ctx));
    fill(151);
    // 两端在视口上下两侧之外，曲线竖直穿过视口
    world.nodes.push({ id: 'a', x: 400, y: -2000 }, { id: 'b', x: 400, y: 2000 });
    // 两端都在右侧远处
    world.nodes.push({ id: 'c', x: 5000, y: 0 }, { id: 'd', x: 5400, y: 0 });
    world.edges.push(
      { id: 'e1', from: { node: 'a', port: 'o' }, to: { node: 'b', port: 'i' } },
      { id: 'e2', from: { node: 'c', port: 'o' }, to: { node: 'd', port: 'i' } },
    );
    c.recull();
    h.flush();
    expect(c.visible('a') || c.visible('b')).toBe(false);
    expect(h.edge('e1').style.display).toBe('');
    expect(h.edge('e2').style.display).toBe('none');
    c.dispose();
  });

  test('W0605-T9 onReveal', () => {
    const h = makeCtx();
    const c = loose(createCull(h.ctx));
    fill(151);
    world.nodes.push(
      { id: 'r1', x: 3000, y: 0 },
      { id: 'r2', x: 3100, y: 100 },
      { id: 'r3', x: 3200, y: 200 },
    );
    c.recull();
    h.flush();
    const fn = vi.fn();
    c.onReveal(fn);
    h.setView({ x: -2800, y: 0, k: 1 });
    c.recull();
    h.flush();
    expect(fn).toHaveBeenCalledTimes(1);
    expect([...(fn.mock.calls[0]?.[0] as string[])].sort()).toEqual(['r1', 'r2', 'r3']);
    c.dispose();
  });

  test('W0605-T10 钉住', () => {
    const h = makeCtx();
    const c = loose(createCull(h.ctx));
    fill(151);
    world.nodes.push({ id: 'a', x: 5000, y: 0 });
    const un = c.pin(['a']);
    c.recull();
    h.flush();
    expect(c.visible('a')).toBe(true);
    un();
    expect(c.visible('a')).toBe(true);
    c.recull();
    h.flush();
    expect(c.visible('a')).toBe(false);
    c.dispose();
  });

  test('W0605-T11 频率', () => {
    vi.useFakeTimers();
    const h = makeCtx();
    const c = loose(createCull(h.ctx));
    fill(151);
    h.flush(); // 第一帧记下初始视图
    h.query.mockClear();
    for (let i = 1; i <= 40; i++) {
      h.setView({ x: -i * 5, y: 0, k: 1 });
      h.flush();
    }
    expect(h.query).toHaveBeenCalledTimes(10);
    vi.advanceTimersByTime(80);
    h.flush();
    expect(h.query).toHaveBeenCalledTimes(11);
    c.dispose();
  });
});
