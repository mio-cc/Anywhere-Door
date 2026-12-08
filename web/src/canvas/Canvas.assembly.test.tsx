// @vitest-environment jsdom
// 原因（W.12 §6.2）：W.06.16 需要 document 渲染生产 Canvas 组合。
// 本文件不 mock CanvasEngine 与六个工厂；只替换浏览器全局 rAF（假帧）。
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { act, useLayoutEffect } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { createMemoryRouter, RouterProvider } from 'react-router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fromWire, type Graph, type NodeDef, type Ulid } from '@/lib/protocol';
import { createAppStores } from '@/state/appStores';
import type { RestClient } from '@/state/deps';
import { createGraphStore } from '@/state/graphStore';
import type { AppStores, CanvasStores } from '@/state/types';
import { createViewStore } from '@/state/viewStore';
import { AppStoresProvider } from '@/state/WorkspaceProvider';
import { Canvas, CanvasProvider, useCanvasCommands } from './Canvas';
import type { EngineCommands } from './core/types';

// 假 ResizeObserver：记录实例，用来断言卸载后已 disconnect
class FakeRO {
  static all: FakeRO[] = [];
  observed = 0;
  disconnected = false;
  constructor() {
    FakeRO.all.push(this);
  }
  observe(): void {
    this.observed += 1;
  }
  unobserve(): void {}
  disconnect(): void {
    this.disconnected = true;
  }
}

const probe: { cmd: EngineCommands | null } = { cmd: null };
function Probe(): null {
  const cmd = useCanvasCommands();
  useLayoutEffect(() => {
    probe.cmd = cmd;
  });
  return null;
}

// 只允许 jsdom 读不到动效 token 的预期告警；其它告警在 afterEach 里判失败
const MOTION_WARN = '[canvas] motion token parse failed';
let warns: unknown[][] = [];

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const U = (s: string): Ulid => s as unknown as Ulid;
const DEFS = JSON.parse(
  // jsdom 环境下 import.meta.url 不是 file: 协议；vitest 在 web/ 下运行，按 cwd 定位
  readFileSync(resolve(process.cwd(), '../schema/examples/builtin_nodedefs_vectors.json'), 'utf8'),
) as (NodeDef & { name: string })[];

const G = U('01JDGRAPH0000000000000000T');
const N1 = '01JDNA0000000000000000T001';
const N2 = '01JDNA0000000000000000T002';
const E1 = '01JDEA0000000000000000T001';
const NT1 = '01JDNTE000000000000000T001';
const WIRE = {
  id: G,
  schema_version: '1.0',
  version: 1,
  branch: 'main',
  root: {
    nodes: [
      { id: N1, type: '工具', label: '工具', pos: { x: 40, y: 60 }, params: {} },
      { id: N2, type: '人工', label: '人工', pos: { x: 420, y: 100 }, params: {} },
    ],
    edges: [{ id: E1, from: { node: N1, port: 'result' }, to: { node: N2, port: 'request' } }],
    notes: [{ id: NT1, pos: { x: 80, y: 360 }, text: '便签' }],
  },
};

// 假帧：替换 window.requestAnimationFrame，由测试手动推进
let frames = new Map<number, FrameRequestCallback>();
let seq = 0;
function flushFrame(): void {
  const cbs = [...frames.values()];
  frames = new Map();
  for (const cb of cbs) cb(performance.now());
}

// jsdom 会把 scale(0.5000) 规范为 scale(0.5)；按数值比较
function scaleOf(el: HTMLElement | null): number {
  const m = /scale\(\s*(-?[\d.]+)\s*\)/.exec(el?.style.transform ?? '');
  return m ? Number(m[1]) : Number.NaN;
}

// jsdom 会把 translate3d 的 0 序列化为 0px；只比较文档坐标 x、y
function xy(el: HTMLElement | null): { x: number; y: number } | null {
  const m = /translate3d\(\s*(-?[\d.]+)px,\s*(-?[\d.]+)px/.exec(el?.style.transform ?? '');
  return m ? { x: Number(m[1]), y: Number(m[2]) } : null;
}

function fakeClient(): RestClient {
  const get = vi.fn((path: string) => {
    if (path === '/nodedefs') return Promise.resolve(DEFS.map((d) => ({ ref: d.name, def: d })));
    if (path === '/types') return Promise.resolve([]);
    return Promise.resolve({ items: [] });
  });
  return {
    get,
    post: vi.fn(() => Promise.resolve({})),
    patch: vi.fn(() => Promise.resolve({})),
    put: vi.fn(() => Promise.resolve({})),
    del: vi.fn(() => Promise.resolve()),
    getText: vi.fn(() => Promise.resolve('')),
    download: vi.fn(() => Promise.resolve(new Blob())),
  } as unknown as RestClient;
}

async function setup(): Promise<{ app: AppStores; stores: CanvasStores; host: HTMLDivElement; root: Root }> {
  const client = fakeClient();
  const app = createAppStores({ client } as never, { width: 1280 });
  await app.catalog.actions.ensureDefs('h');
  const g = createGraphStore({ graphId: G, branch: 'main', client, selfInstance: 'inst-self' });
  g.writer.load(fromWire<Graph>('Graph', WIRE), { registryHash: 'h', diags: [] });
  const view = createViewStore({ graphId: G, scope: 'root', persist: false });
  const stores = {
    graph: g.store,
    view,
    run: null,
    model: null,
    selectionKey: G,
    readonly: false,
  } satisfies CanvasStores;
  const host = document.createElement('div');
  document.body.append(host);
  const root = createRoot(host);
  const router = createMemoryRouter(
    [
      {
        path: '*',
        element: (
          <CanvasProvider>
            <Canvas kind="main" stores={stores} />
            <Probe />
          </CanvasProvider>
        ),
      },
    ],
    { initialEntries: ['/'] },
  );
  act(() => {
    root.render(
      <AppStoresProvider stores={app}>
        <RouterProvider router={router} />
      </AppStoresProvider>,
    );
  });
  await act(async () => {
    flushFrame();
    await Promise.resolve();
    flushFrame();
  });
  return { app, stores, host, root };
}

beforeEach(() => {
  frames = new Map();
  seq = 0;
  probe.cmd = null;
  FakeRO.all = [];
  vi.stubGlobal('ResizeObserver', FakeRO);
  vi.spyOn(window, 'requestAnimationFrame').mockImplementation((cb) => {
    seq += 1;
    frames.set(seq, cb);
    return seq;
  });
  vi.spyOn(window, 'cancelAnimationFrame').mockImplementation((h) => {
    frames.delete(h);
  });
  warns = [];
  vi.spyOn(console, 'warn').mockImplementation((...a: unknown[]) => {
    warns.push(a);
  });
});

afterEach(() => {
  expect(warns.filter((a) => a[0] !== MOTION_WARN)).toEqual([]);
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.innerHTML = '';
});

describe('W.06.16 生产 Canvas 组合', () => {
  it('W0616-T1 生产组合渲染：两个节点、一条连线、一张便签', async () => {
    const { host, root } = await setup();
    for (const [id, x, y] of [
      [N1, 40, 60],
      [N2, 420, 100],
    ] as const) {
      const el = host.querySelector<HTMLElement>(`[data-node-id="${id}"]`);
      expect(el).not.toBeNull();
      expect(xy(el)).toEqual({ x, y });
    }
    const edge = host.querySelector(`[data-edge-id="${E1}"]`);
    expect(edge).not.toBeNull();
    const d = edge?.querySelector('path')?.getAttribute('d') ?? edge?.getAttribute('d') ?? '';
    expect(d.length).toBeGreaterThan(0);
    const note = host.querySelector<HTMLElement>(`[data-note-id="${NT1}"]`);
    expect(note).not.toBeNull();
    expect(xy(note)).toEqual({ x: 80, y: 360 });
    act(() => {
      root.unmount();
    });
  });

  it('W0616-T2 生产视图与 LOD：zoomBy、wheel、缩放停下后切级、背景跟随', async () => {
    const { stores, host, root } = await setup();
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const canvasEl = host.querySelector<HTMLElement>('.hx-canvas');
    const world = host.querySelector<HTMLElement>('.hx-world');
    const bg = host.querySelector<HTMLElement>('.hx-canvas__bg');
    expect(canvasEl && world && bg && probe.cmd).toBeTruthy();
    const k0 = stores.view.getState().view.k;
    const t0 = world?.style.transform;
    const bg0 = `${bg?.style.backgroundSize ?? ''}|${bg?.style.backgroundPosition ?? ''}`;

    // 公开命令 zoomBy
    act(() => {
      probe.cmd?.zoomBy(0.5);
      flushFrame();
    });
    const k1 = stores.view.getState().view.k;
    expect(k1).toBeCloseTo(k0 * 0.5, 4);
    expect(world?.style.transform).not.toBe(t0);
    expect(scaleOf(world)).toBeCloseTo(k1, 4);
    expect(`${bg?.style.backgroundSize ?? ''}|${bg?.style.backgroundPosition ?? ''}`).not.toBe(bg0);
    // 缩放中不切级，停下 120ms 后按 k 切级
    expect(canvasEl?.classList.contains('is-zooming')).toBe(true);
    act(() => {
      vi.advanceTimersByTime(130);
    });
    expect(canvasEl?.classList.contains('is-zooming')).toBe(false);
    const lvl = (): number =>
      canvasEl?.classList.contains('lod-3') ? 3 : canvasEl?.classList.contains('lod-2') ? 2 : 1;
    // 固定阈值的独立期望：k=0.5 落在 [0.3, 0.55) → 第 2 级
    expect(k1).toBeCloseTo(0.5, 4);
    expect(lvl()).toBe(2);

    // 根元素上的真实 wheel（Ctrl + 滚轮 = 缩小）
    act(() => {
      canvasEl?.dispatchEvent(
        new WheelEvent('wheel', { deltaY: 40, ctrlKey: true, bubbles: true, cancelable: true }),
      );
      flushFrame();
    });
    const k2 = stores.view.getState().view.k;
    expect(k2).toBeLessThan(k1);
    expect(scaleOf(world)).toBeCloseTo(k2, 4);
    act(() => {
      probe.cmd?.zoomBy(0.5);
      flushFrame();
      vi.advanceTimersByTime(130);
    });
    const k3 = stores.view.getState().view.k;
    expect(k3).toBeLessThan(0.3);
    expect(lvl()).toBe(3);
    expect(canvasEl?.classList.contains('lod-2')).toBe(false);
    // 放大回 k ≥ 0.55 → 第 1 级，两个类都去掉
    act(() => {
      probe.cmd?.zoomBy(2);
      flushFrame();
      probe.cmd?.zoomBy(2);
      flushFrame();
      vi.advanceTimersByTime(130);
    });
    expect(stores.view.getState().view.k).toBeGreaterThanOrEqual(0.55);
    expect(lvl()).toBe(1);
    expect(canvasEl?.classList.contains('lod-3')).toBe(false);
    act(() => {
      root.unmount();
    });
  });

  it('W0616-T3 样式入口：五份 render CSS 由生产 Canvas 入口导入', () => {
    const src = readFileSync(resolve(process.cwd(), 'src/canvas/Canvas.tsx'), 'utf8');
    for (const f of ['node', 'edge', 'note', 'widgets', 'lod']) {
      expect(src).toMatch(new RegExp(`^import '\\./core/render/${f}\\.css';$`, 'm'));
      expect(() =>
        readFileSync(resolve(process.cwd(), `src/canvas/core/render/${f}.css`), 'utf8'),
      ).not.toThrow();
    }
    // background.css 由 background 模块导入，入口不重复
    expect(src).not.toMatch(/^import\s+['"][^'"]*background\.css['"];?$/m);
  });

  it('W0616-T4 组合销毁：卸载后监听解除，再次挂载不重复响应', async () => {
    const first = await setup();
    const oldRoot = first.host.querySelector<HTMLElement>('.hx-canvas');
    expect(FakeRO.all.some((o) => o.observed > 0)).toBe(true);
    act(() => {
      first.root.unmount();
    });
    expect(frames.size).toBe(0);
    expect(FakeRO.all.every((o) => o.disconnected)).toBe(true);
    expect(first.host.querySelector('[data-node-id], [data-note-id], [data-edge-id]')).toBeNull();
    expect(oldRoot?.isConnected).toBe(false);
    const v0 = first.stores.view.getState().view;
    act(() => {
      oldRoot?.dispatchEvent(
        new WheelEvent('wheel', { deltaY: 40, ctrlKey: true, bubbles: true, cancelable: true }),
      );
      flushFrame();
    });
    expect(frames.size).toBe(0);
    expect(first.stores.view.getState().view).toEqual(v0);

    // 再次挂载：一次 wheel 只写一次 view store
    const second = await setup();
    const el = second.host.querySelector<HTMLElement>('.hx-canvas');
    let writes = 0;
    const off = second.stores.view.subscribe(() => {
      writes += 1;
    });
    act(() => {
      el?.dispatchEvent(
        new WheelEvent('wheel', { deltaY: 40, ctrlKey: true, bubbles: true, cancelable: true }),
      );
      flushFrame();
    });
    expect(writes).toBe(1);
    off();
    act(() => {
      second.root.unmount();
    });
  });
});
