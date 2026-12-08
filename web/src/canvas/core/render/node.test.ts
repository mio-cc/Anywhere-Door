import { readFileSync, readdirSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, test, vi } from 'vitest';
import type { NodeDef } from '@/lib/protocol';
import type * as Sel from '@/state/graphSelectors';
import type { EngineCtx, NodeShape, SceneChange } from '../types';

const world: { recs: Record<string, unknown>[] } = { recs: [] };
vi.mock('@/state/graphSelectors', async (orig) => ({
  ...(await orig<typeof Sel>()),
  nodesIn: () => world.recs,
}));
const { createNodeLayer, typeLine, CATEGORY_TINT } = await import('./node');

const here = dirname(fileURLToPath(import.meta.url));
const DEFS = JSON.parse(
  readFileSync(resolve(here, '../../../../../schema/examples/builtin_nodedefs_vectors.json'), 'utf8'),
) as NodeDef[];
const t = (k: string, a?: Record<string, string | number>) => (a ? `${k}:${JSON.stringify(a)}` : k);

function shapeOf(o: Partial<NodeShape> = {}): NodeShape {
  return {
    w: 236,
    h: 80,
    inPorts: [],
    outPorts: [],
    widgets: [],
    thumb: false,
    foot: false,
    collapsed: false,
    known: true,
    sig: 's1',
    ...o,
  };
}

function setup() {
  const nodesEl = document.createElement('div');
  const shapes = new Map<string, NodeShape>();
  const recs = new Map<string, Record<string, unknown>>();
  const release = vi.fn();
  const setFoot = vi.fn();
  const emit = vi.fn();
  const ctx = {
    deps: {
      t,
      icon: () => document.createElementNS('http://www.w3.org/2000/svg', 'svg'),
      catalog: { getState: () => ({ defs: { full: new Map(DEFS.map((d) => [d.name, d])) } }) },
    },
    scene: { nodes: nodesEl },
    emit,
    live: new Map(),
    doc: () => null,
    model: () => ({ nodes: recs, edges: new Map(), scopes: new Map() }),
    scope: () => 'root',
    readonly: () => false,
    geom: { shape: (id: string) => shapes.get(id) ?? shapeOf(), pos: () => ({ x: 0, y: 0 }), setFoot },
    pool: { node: () => document.createElement('div'), release },
  } as unknown as EngineCtx;
  const add = (id: string, type = DEFS[0]!.name, extra: Record<string, unknown> = {}) => {
    const r = { id, type, scope: 'root', isContainer: false, params: {}, ...extra };
    recs.set(id, r);
    world.recs = [...recs.values()];
    return r;
  };
  const full: SceneChange = {
    full: true,
    nodes: new Set(),
    edges: new Set(),
    notes: new Set(),
    structure: false,
  };
  return { ctx, nodesEl, shapes, recs, release, setFoot, emit, add, full, layer: createNodeLayer(ctx) };
}

describe('W.06.03 节点层', () => {
  test('W0603-T1 全量同步', async () => {
    const h = setup();
    for (const i of [1, 2, 3, 4, 5]) h.add(`N${String(i)}`);
    h.layer.sync(h.full);
    expect(h.nodesEl.children.length).toBe(5);
    h.recs.delete('N3');
    world.recs = [...h.recs.values()];
    h.layer.sync(h.full);
    expect(h.release).toHaveBeenCalledWith('node', 'N3');
    expect(h.layer.el('N3' as never)).toBeUndefined();

    // K452：真实 CanvasEngine 生命周期——bind / 换层 / fit 后立即同步 LOD
    const { CanvasEngine } = await import('../engine');
    const { createLodModule } = await import('./lod');
    type Ls<S> = (s: S, p: S) => void;
    const store = <S extends object>(init: S) => {
      let st = init;
      const ls = new Set<Ls<S>>();
      return {
        getState: () => st,
        setState(p: Partial<S>) {
          const prev = st;
          st = { ...st, ...p };
          for (const l of [...ls]) l(st, prev);
        },
        subscribe(l: Ls<S>) {
          ls.add(l);
          return () => {
            ls.delete(l);
          };
        },
      };
    };
    let reduced = true;
    const q: FrameRequestCallback[] = [];
    const tick = () => {
      for (const cb of q.splice(0)) cb(0);
    };
    const deps = {
      kind: 'main',
      ui: store({
        tool: 'select',
        net: 'online',
        layout: { fitInsets: { top: 0, right: 0, bottom: 0, left: 0 } },
        selections: new Map(),
      }),
      catalog: store({ defs: null, libSigs: new Map() }),
      keys: null,
      theme: { reducedMotion: () => reduced, subscribe: () => () => undefined },
      t,
      newId: () => 'N',
      icon: () => document.createElementNS('http://www.w3.org/2000/svg', 'svg'),
      now: () => 0,
      raf: (cb: FrameRequestCallback) => q.push(cb),
      caf: () => undefined,
    } as never;
    const m = { nodes: new Map(), edges: new Map(), notes: new Map(), scopes: new Map() };
    const graph = store({ status: 'ready', graphId: 'G1', model: m, change: { seq: 0 } });
    const view = Object.assign(
      store({ graphId: 'G1', scope: 'root', view: { x: 0, y: 0, k: 0.4 }, needsFit: false, zoomPct: 40 }),
      {
        actions: {
          setView: vi.fn(),
          markFitted: vi.fn(),
          enterScope: vi.fn(),
          flush: vi.fn(),
          dispose: vi.fn(),
        },
      },
    );
    const root = document.createElement('div');
    document.body.append(root);
    // jsdom 没有 ResizeObserver：替身在 observe 时给出 1000×600 视口，让 fitTo 走完整路径
    vi.stubGlobal(
      'ResizeObserver',
      class {
        private readonly cb: (es: { contentRect: { width: number; height: number } }[]) => void;
        constructor(cb: (es: { contentRect: { width: number; height: number } }[]) => void) {
          this.cb = cb;
        }
        observe() {
          this.cb([{ contentRect: { width: 1000, height: 600 } }]);
        }
        disconnect() {
          return undefined;
        }
      },
    );
    let bounds = { x: 0, y: 0, w: 500, h: 300 };
    const setV = (v: { x: number; y: number; k: number }) => {
      view.setState({ view: v });
    };
    const eng = new CanvasEngine(root, deps, {
      vp: () => ({
        apply: setV,
        animateTo: (v: { x: number; y: number; k: number }) => {
          setV(v);
          return Promise.resolve(v);
        },
        zooming: () => false,
        onSettle: () => () => undefined,
      }),
      geom: () => ({ bounds: () => bounds, query: () => [], portPos: () => ({ x: 0, y: 0 }) }),
      lod: createLodModule,
    } as never);
    eng.bind({
      stores: { graph, view, run: null, model: null, selectionKey: null, readonly: false },
      ops: null,
    } as never);
    expect(root.classList.contains('lod-2')).toBe(true);
    view.setState({ scope: 'X', view: { x: 0, y: 0, k: 0.2 } });
    tick();
    expect(root.classList.contains('lod-3')).toBe(true);
    expect(root.classList.contains('lod-2')).toBe(false);
    // K456：立即 fit 完成后同步（bounds 500×300 → k=1 → 第 1 级）
    await eng.cmd.fit({ animate: false });
    expect(root.classList.contains('lod-2') || root.classList.contains('lod-3')).toBe(false);
    // K456：动画 fit 完成后同步（bounds 5000×3000 → k=0.2 → 第 3 级）
    reduced = false;
    bounds = { x: 0, y: 0, w: 5000, h: 3000 };
    await eng.cmd.fit({ animate: true });
    expect(root.classList.contains('lod-3')).toBe(true);
    eng.destroy();
    root.remove();
    vi.unstubAllGlobals();
  });

  test('W0603-T2 只 patch', () => {
    const h = setup();
    h.add('A');
    h.layer.sync(h.full);
    const el = h.layer.el('A' as never)!;
    const head = el.querySelector('.hx-node__head');
    h.add('A', DEFS[0]!.name, { label: '新名' });
    h.layer.sync({ ...h.full, full: false, nodes: new Set(['A']) as never });
    expect(h.layer.el('A' as never)).toBe(el);
    expect(el.querySelector('.hx-node__head')).toBe(head);
    expect(el.querySelector('.hx-node__name')!.textContent).toBe('新名');
    h.shapes.set('A', shapeOf({ sig: 's2' }));
    h.layer.sync({ ...h.full, full: false, nodes: new Set(['A']) as never });
    expect(el.querySelector('.hx-node__head')).not.toBe(head);
  });

  test('W0603-T3 类型行', () => {
    const agent = DEFS.find((d) => d.name === 'Agent')!;
    const res = DEFS.find((d) => d.category === '资源')!;
    const m = { scopes: new Map([['C', { nodeIds: ['a', 'b', 'c'] }]]) } as never;
    const rec = (o: Record<string, unknown>) => ({ id: 'X', params: {}, isContainer: false, ...o }) as never;
    expect(typeLine(rec({ type: 'Agent' }), agent, m, null, t)).toMatch(/^Agent · .+ · .+/);
    expect(typeLine(rec({ type: res.name }), res, m, null, t)).toMatch(new RegExp(`^${res.name} · .+`));
    expect(typeLine(rec({ id: 'C', isContainer: true }), agent, m, null, t)).toContain(
      'canvas.node.count:{"n":3}',
    );
    expect(
      typeLine(rec({}), agent, m, { state: 'running', last: false, round: { cur: 2, max: 5 } }, t),
    ).toContain('canvas.node.round:{"cur":2,"max":5}');
  });

  test('W0603-T4 端口', () => {
    const h = setup();
    h.shapes.set(
      'A',
      shapeOf({
        inPorts: [{ name: 'i', dir: 'in', label: 'i', cat: 'ctx', required: true, variable: true } as never],
      }),
    );
    h.add('A');
    h.layer.sync(h.full);
    const p = h.layer.el('A' as never)!.querySelector('.hx-port')!;
    expect(p.classList.contains('is-required')).toBe(true);
    expect(p.classList.contains('is-linked')).toBe(false);
    expect(p.classList.contains('is-var')).toBe(true);
    expect((p.querySelector('.hx-port__dot') as HTMLElement).style.getPropertyValue('--_pc')).toBe(
      'var(--hx-type-ctx)',
    );
  });

  test('W0603-T5 类别色', () => {
    const h = setup();
    const atoms = DEFS.filter((d) => d.kind === 'atomic');
    expect(atoms.length).toBe(13);
    for (const d of atoms) {
      h.add(d.name, d.name);
    }
    h.layer.sync(h.full);
    for (const d of atoms) {
      const el = h.layer.el(d.name as never)!;
      expect(el.style.getPropertyValue('--_cc')).toBe(`var(--hx-type-${CATEGORY_TINT[d.category]})`);
      expect(el.querySelector('.hx-node__ico')!.getAttribute('style')).toBeNull();
    }
  });

  test('W0603-T6 状态', async () => {
    const h = setup();
    h.add('A');
    h.layer.sync(h.full);
    const el = h.layer.el('A' as never)!;
    const states = [
      'idle',
      'queued',
      'running',
      'waiting',
      'done',
      'failed',
      'cancelled',
      'skipped',
      'cached',
    ] as const;
    for (const s of states) {
      h.layer.setRun('A' as never, { state: s, last: false });
      if (s !== 'idle') expect(el.classList.contains(`is-${s}`)).toBe(true);
    }
    expect(h.setFoot).toHaveBeenCalledWith('A', true);
    let n = 0;
    const mo = new MutationObserver((r) => (n += r.length));
    mo.observe(el, { subtree: true, attributes: true, childList: true, characterData: true });
    h.layer.setRun('A' as never, { state: 'cached', last: false });
    await Promise.resolve();
    mo.disconnect();
    expect(n).toBe(0);
  });

  test('W0603-T7 上次', () => {
    const h = setup();
    h.add('A');
    h.layer.sync(h.full);
    h.layer.setRun('A' as never, { state: 'done', last: true, meta: '1.2s' });
    const el = h.layer.el('A' as never)!;
    expect(el.classList.contains('is-last')).toBe(true);
    expect(el.querySelector('.hx-node__meta')!.textContent.startsWith('canvas.node.last')).toBe(true);
  });

  test('W0603-T14 角标与锁', () => {
    vi.useFakeTimers();
    const h = setup();
    h.add('A', DEFS[0]!.name, { origin: { actor: { kind: 'model' } }, lock: 'frozen' });
    h.layer.sync(h.full);
    const el = h.layer.el('A' as never)!;
    const ai = el.querySelector<HTMLButtonElement>('.hx-node__ai')!;
    expect(ai.hidden).toBe(false);
    ai.dispatchEvent(new Event('pointerenter'));
    vi.advanceTimersByTime(399);
    expect(h.emit).not.toHaveBeenCalledWith('hovercard.open', expect.anything());
    vi.advanceTimersByTime(1);
    expect(h.emit.mock.calls.some((c) => c[0] === 'hovercard.open')).toBe(true);
    expect(el.classList.contains('is-frozen')).toBe(true);
    vi.useRealTimers();
  });

  test('W0603-T16 不用 innerHTML', () => {
    for (const f of readdirSync(here).filter((x) => x.endsWith('.ts') && !x.endsWith('.test.ts'))) {
      expect(readFileSync(resolve(here, f), 'utf8')).not.toMatch(/innerHTML/);
    }
  });
});
