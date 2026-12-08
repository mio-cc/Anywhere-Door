// W.06.01 引擎生命周期测试。未实现的模块用 W.06 §4.4 形状的空实现占位（K421），只在测试里。
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Ulid } from '@/lib/protocol';
import { CanvasEngine } from './engine';
import type { BoundDoc, EngineCtx, EngineDeps, ModuleFactories, SceneChange } from './types';
import { MODULE_ORDER } from './types';

type L<S> = (s: S, p: S) => void;
function fakeStore<S>(init: S) {
  let st = init;
  const ls = new Set<L<S>>();
  return {
    getState: () => st,
    setState(patch: Partial<S>) {
      const prev = st;
      st = { ...st, ...patch };
      for (const l of [...ls]) l(st, prev);
    },
    subscribe(l: L<S>) {
      ls.add(l);
      return () => {
        ls.delete(l);
      };
    },
    count: () => ls.size,
  };
}

const id = (s: string) => s as unknown as Ulid;
const A = id('A'),
  B = id('B'),
  X = id('X'),
  O = id('O');

function fakeRaf() {
  let n = 0;
  const q = new Map<number, FrameRequestCallback>();
  return {
    raf: vi.fn((cb: FrameRequestCallback) => {
      q.set(++n, cb);
      return n;
    }),
    caf: vi.fn((h: number) => {
      q.delete(h);
    }),
    tick() {
      const cbs = [...q.values()];
      q.clear();
      for (const cb of cbs) cb(0);
    },
    pending: () => q.size,
  };
}

function makeUi(net = 'online') {
  return fakeStore({
    tool: 'select',
    net,
    layout: { fitInsets: { top: 0, right: 0, bottom: 0, left: 0 } },
    selections: new Map(),
  });
}

function makeDeps(r: ReturnType<typeof fakeRaf>, o: { kind?: EngineDeps['kind']; net?: string } = {}) {
  const ui = makeUi(o.net);
  const catalog = fakeStore({ defs: null, libSigs: new Map() });
  const deps = {
    kind: o.kind ?? 'main',
    ui,
    catalog,
    keys: null,
    theme: { reducedMotion: () => true, subscribe: () => () => undefined },
    t: (k: string) => k,
    newId: () => id('N'),
    icon: () => document.createElementNS('http://www.w3.org/2000/svg', 'svg'),
    now: () => 0,
    raf: r.raf,
    caf: r.caf,
  } as unknown as EngineDeps;
  return { deps, ui, catalog };
}

function model() {
  return {
    nodes: new Map<Ulid, { scope: string; isContainer: boolean }>([
      [A, { scope: 'root', isContainer: false }],
      [B, { scope: 'root', isContainer: false }],
      [X, { scope: 'root', isContainer: true }],
      [O, { scope: X, isContainer: false }],
    ]),
    edges: new Map(),
    notes: new Map(),
  };
}

const NO = new Set<Ulid>();
function change(seq: number, p: Partial<{ full: boolean; nodes: Set<Ulid>; scopes: Set<string> }>) {
  return { seq, source: 'local', full: false, nodes: NO, edges: NO, notes: NO, scopes: new Set(), ...p };
}

function makeDoc(graphId: string, o: { needsFit?: boolean; readonly?: boolean; ops?: unknown } = {}) {
  const graph = fakeStore({ status: 'ready', graphId: id(graphId), model: model(), change: change(0, {}) });
  const view = fakeStore({
    graphId: id(graphId),
    scope: 'root',
    view: { x: 0, y: 0, k: 1 },
    needsFit: o.needsFit ?? false,
    zoomPct: 100,
  });
  const markFitted = vi.fn();
  const v = Object.assign(view, {
    actions: { setView: vi.fn(), markFitted, enterScope: vi.fn(), flush: vi.fn(), dispose: vi.fn() },
  });
  const doc = {
    stores: { graph, view: v, run: null, model: null, selectionKey: null, readonly: o.readonly ?? false },
    ops: 'ops' in o ? o.ops : {},
  } as unknown as BoundDoc;
  return { doc, graph, view, markFitted };
}

function stubModules(log: string[]) {
  const syncs: SceneChange[] = [];
  const pool = { switchDoc: vi.fn(), switchScope: vi.fn(), dropDoc: vi.fn() };
  const vp = { apply: vi.fn() };
  let ctx: EngineCtx | null = null;
  const mods: Partial<ModuleFactories> = {};
  for (const k of MODULE_ORDER) {
    (mods as Record<string, unknown>)[k] = (c: EngineCtx) => {
      ctx = c;
      log.push('+' + k);
      const base = {
        dispose: () => {
          log.push('-' + k);
        },
      };
      if (k === 'pool') return Object.assign(pool, base);
      if (k === 'vp') return Object.assign(vp, base);
      if (k === 'nodes') return { ...base, sync: (s: SceneChange) => syncs.push(s), flash: vi.fn() };
      if (k === 'edges') return { ...base, sync: vi.fn() };
      if (k === 'drag') return { ...base, activeGroup: () => null };
      if (k === 'nest')
        return {
          ...base,
          peek: vi.fn(),
          closePeek: () => false,
          peekOpen: () => false,
          beforeSwitch: vi.fn(),
          afterSwitch: vi.fn(),
          docSwitched: vi.fn(),
          locate: vi.fn(),
        };
      if (k === 'ghost') return { ...base, sync: vi.fn() };
      if (k === 'runBridge') return { ...base, resync: vi.fn() };
      return base;
    };
  }
  return { mods, syncs, pool, vp, ctx: () => ctx };
}

let root: HTMLDivElement;
beforeEach(() => {
  root = document.createElement('div');
  document.body.append(root);
});
afterEach(() => {
  root.remove();
  vi.restoreAllMocks();
});

describe('W.06.01 引擎', () => {
  it('W0601-T2 StrictMode：构造 → 销毁 → 构造只有一份骨架，订阅数相同', () => {
    const r = fakeRaf();
    const { deps, ui } = makeDeps(r);
    const e1 = new CanvasEngine(root, deps);
    const once = ui.count();
    const html = root.innerHTML;
    e1.destroy();
    expect(ui.count()).toBe(0);
    const e2 = new CanvasEngine(root, deps);
    expect(root.innerHTML).toBe(html);
    expect(root.querySelectorAll('.hx-world').length).toBe(1);
    expect(ui.count()).toBe(once);
    e2.destroy();
  });

  it('K421 组装正序、销毁逆序；未注入模块为空操作', () => {
    const log: string[] = [];
    const r = fakeRaf();
    const { deps } = makeDeps(r);
    const s = stubModules(log);
    const e = new CanvasEngine(root, deps, s.mods);
    expect(log).toEqual(MODULE_ORDER.map((k) => '+' + k));
    log.length = 0;
    e.destroy();
    expect(log).toEqual([...MODULE_ORDER].reverse().map((k) => '-' + k));
    const bare = document.createElement('div');
    const e2 = new CanvasEngine(bare, deps);
    const { doc } = makeDoc('G1', { needsFit: true });
    expect(() => {
      e2.bind(doc);
      r.tick();
    }).not.toThrow();
    e2.destroy();
  });

  it('引擎创建后未绑定文档时不申请帧', () => {
    vi.useFakeTimers();
    const r = fakeRaf();
    const { deps } = makeDeps(r);
    const e = new CanvasEngine(root, deps);
    vi.advanceTimersByTime(5000);
    expect(r.raf).not.toHaveBeenCalled();
    e.destroy();
    vi.useRealTimers();
  });

  it('W0601-T5 change 合并', () => {
    const r = fakeRaf();
    const { deps } = makeDeps(r);
    const s = stubModules([]);
    const e = new CanvasEngine(root, deps, s.mods);
    const { doc, graph } = makeDoc('G1');
    e.bind(doc);
    r.tick();
    s.syncs.length = 0;
    graph.setState({ change: change(1, { nodes: new Set([A]) }) });
    graph.setState({ change: change(2, { nodes: new Set([B]) }) });
    graph.setState({ change: change(3, {}) });
    r.tick();
    expect(s.syncs.length).toBe(1);
    expect(s.syncs[0]?.full).toBe(false);
    expect([...(s.syncs[0]?.nodes ?? [])].sort()).toEqual([A, B]);
    graph.setState({ change: change(4, { nodes: new Set([A]) }) });
    graph.setState({ change: change(5, { full: true }) });
    r.tick();
    expect(s.syncs[1]?.full).toBe(true);
    e.destroy();
  });

  it('W0601-T6 过滤当前层', () => {
    const r = fakeRaf();
    const { deps } = makeDeps(r);
    const s = stubModules([]);
    const e = new CanvasEngine(root, deps, s.mods);
    const { doc, graph } = makeDoc('G1');
    e.bind(doc);
    r.tick();
    s.syncs.length = 0;
    graph.setState({ change: change(1, { nodes: new Set([O, A]), scopes: new Set([X]) }) });
    r.tick();
    const ns = [...(s.syncs[0]?.nodes ?? [])].sort();
    expect(ns).toEqual([A, X]);
    e.destroy();
  });

  it('W0601-T7 bind：A → B → A 订阅只有一份，switchDoc(A)，needsFit=false 不 fit', () => {
    const r = fakeRaf();
    const { deps } = makeDeps(r);
    const s = stubModules([]);
    const e = new CanvasEngine(root, deps, s.mods);
    const a = makeDoc('GA');
    const b = makeDoc('GB');
    e.bind(a.doc);
    e.bind(b.doc);
    e.bind(a.doc);
    expect(a.graph.count()).toBe(1);
    expect(a.view.count()).toBe(1);
    expect(b.graph.count()).toBe(0);
    expect(s.pool.switchDoc).toHaveBeenLastCalledWith('GA');
    expect(a.markFitted).not.toHaveBeenCalled();
    expect(s.vp.apply).toHaveBeenCalled();
    e.destroy();
  });

  it('W0601-T8 两个引擎互不影响', () => {
    const r = fakeRaf();
    const da = makeDeps(r);
    const db = makeDeps(r);
    const rootB = document.createElement('div');
    const ea = new CanvasEngine(root, da.deps);
    const eb = new CanvasEngine(rootB, db.deps);
    const a = makeDoc('GA');
    const b = makeDoc('GB');
    ea.bind(a.doc);
    eb.bind(b.doc);
    a.view.setState({ view: { x: 50, y: 0, k: 1 } });
    expect(b.view.getState().view.x).toBe(0);
    eb.destroy();
    expect(b.graph.count()).toBe(0);
    expect(a.graph.count()).toBe(1);
    a.graph.setState({ change: change(1, { full: true }) });
    expect(() => {
      r.tick();
    }).not.toThrow();
    expect(root.querySelector('.hx-world')).not.toBeNull();
    ea.destroy();
  });

  it('W0601-T9 销毁：监听回到构造前、raf 取消、二次销毁无异常', () => {
    const r = fakeRaf();
    const { deps, ui, catalog } = makeDeps(r);
    const addW = vi.spyOn(window, 'addEventListener');
    const remW = vi.spyOn(window, 'removeEventListener');
    const addD = vi.spyOn(document, 'addEventListener');
    const remD = vi.spyOn(document, 'removeEventListener');
    const e = new CanvasEngine(root, deps);
    const { doc, graph, view } = makeDoc('G1');
    e.bind(doc);
    expect(r.pending()).toBe(1);
    e.destroy();
    expect(r.caf).toHaveBeenCalled();
    expect(r.pending()).toBe(0);
    expect(addW.mock.calls.length).toBe(remW.mock.calls.length);
    expect(addD.mock.calls.length).toBe(remD.mock.calls.length);
    expect(ui.count() + catalog.count() + graph.count() + view.count()).toBe(0);
    expect(root.childNodes.length).toBe(0);
    expect(() => {
      e.destroy();
    }).not.toThrow();
  });

  it('W0601-T10 错误隔离', () => {
    const r = fakeRaf();
    const { deps } = makeDeps(r);
    const err = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const s = stubModules([]);
    const e = new CanvasEngine(root, deps, s.mods);
    const { doc } = makeDoc('G1');
    e.bind(doc);
    r.tick();
    const ctx = s.ctx();
    if (!ctx) throw new Error('no ctx');
    s.syncs.length = 0;
    const other = vi.fn();
    ctx.frame.request('patch', () => {
      throw new Error('boom');
    });
    ctx.frame.request('patch', other);
    r.tick();
    expect(other).toHaveBeenCalledTimes(1);
    expect(err).toHaveBeenCalledTimes(1);
    r.tick();
    expect(s.syncs.some((c) => c.full)).toBe(true);
    for (let i = 0; i < 3; i++) {
      ctx.frame.request('patch', () => {
        throw new Error('again');
      });
      r.tick();
    }
    expect(root.classList.contains('is-broken')).toBe(true);
    e.destroy();
  });

  it('W0601-T12 只读', () => {
    const cases: [EngineDeps['kind'], string, unknown][] = [
      ['library', 'online', {}],
      ['main', 'online', null],
      ['main', 'reconnecting', {}],
    ];
    for (const [kind, net, ops] of cases) {
      const r = fakeRaf();
      const { deps } = makeDeps(r, { kind, net });
      const s = stubModules([]);
      const el = document.createElement('div');
      const e = new CanvasEngine(el, deps, s.mods);
      e.bind(makeDoc('G1', { ops }).doc);
      expect(s.ctx()?.readonly()).toBe(true);
      e.destroy();
    }
    const r = fakeRaf();
    const { deps } = makeDeps(r);
    const s = stubModules([]);
    const e = new CanvasEngine(document.createElement('div'), deps, s.mods);
    e.bind(makeDoc('G1').doc);
    expect(s.ctx()?.readonly()).toBe(false);
    e.destroy();
  });
});
