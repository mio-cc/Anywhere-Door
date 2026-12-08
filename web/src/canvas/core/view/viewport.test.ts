// W.06.02 视口模块测试（jsdom，假帧、假时钟）。
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { View } from '@/state/viewStore';
import type { EngineCtx } from '../types';
import { createViewport } from './viewport';

type Opt = { reduced?: boolean; peek?: boolean };

function makeCtx(o: Opt = {}) {
  const root = document.createElement('div');
  const bg = document.createElement('div');
  const world = document.createElement('div');
  root.append(bg, world);
  document.body.append(root);
  const tasks: (() => void)[] = [];
  const frame = { request: (_p: string, t: () => void) => void tasks.push(t) };
  const flush = () => {
    for (let i = 0; i < 5 && tasks.length; i++) for (const t of tasks.splice(0)) t();
  };
  const state: { view: View } = { view: { x: 0, y: 0, k: 1 } };
  const setView = vi.fn((v: View) => {
    state.view = { ...v };
  });
  const store = { getState: () => state, actions: { setView } };
  const clock = { t: 0 };
  const closePeek = vi.fn();
  const ctx = {
    deps: {
      theme: { reducedMotion: () => o.reduced ?? false, subscribe: () => () => undefined },
      ui: { getState: () => ({ layout: { fitInsets: { top: 0, right: 0, bottom: 0, left: 0 } } }) },
      now: () => clock.t,
    },
    scene: { root, bg, world },
    frame,
    doc: () => ({ stores: { view: store } }),
    view: () => ({ x: 0, y: 0, k: 1 }),
    viewport: () => ({ w: 1000, h: 800 }),
    nest: o.peek ? { peekOpen: () => true, closePeek } : undefined,
  } as unknown as EngineCtx;
  return { ctx, root, bg, world, flush, setView, clock, closePeek };
}

const wheel = (o: WheelEventInit) => new WheelEvent('wheel', { bubbles: true, cancelable: true, ...o });

beforeEach(() => {
  vi.useFakeTimers();
  // 测试环境没有加载 design/tokens.css：默认给出合法的动效令牌，避免解析失败告警
  vi.spyOn(window, 'getComputedStyle').mockReturnValue({
    getPropertyValue: (p: string) => (p === '--hx-t-4' ? '0ms' : 'cubic-bezier(0.2,0.8,0.2,1)'),
  } as unknown as CSSStyleDeclaration);
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  document.body.innerHTML = '';
});

describe('viewport', () => {
  test('W0602-T1 apply', () => {
    const { ctx, world, bg } = makeCtx();
    let n = 0;
    Object.defineProperty(world.style, 'transform', {
      configurable: true,
      get: () => '',
      set: () => {
        n++;
      },
    });
    const vp = createViewport(ctx);
    vp.apply({ x: 1, y: 2, k: 0.4 });
    vp.apply({ x: 1, y: 2, k: 0.4 });
    expect(n).toBe(1);
    expect(bg.style.backgroundSize).toBe('16px 16px');
    vp.dispose();
  });

  test('W0602-T4 一帧合并', () => {
    const { ctx, root, flush, setView } = makeCtx();
    const vp = createViewport(ctx);
    for (let i = 0; i < 5; i++)
      root.dispatchEvent(wheel({ deltaMode: 1, deltaY: -1, clientX: 100, clientY: 50 }));
    flush();
    expect(setView).toHaveBeenCalledTimes(1);
    expect(setView.mock.calls[0]?.[0].k).toBeCloseTo(1.1 ** 5);
    vp.dispose();
  });

  test('W0602-T5 settle', () => {
    const { ctx, root } = makeCtx();
    const vp = createViewport(ctx);
    const settle = vi.fn();
    vp.onSettle(settle);
    for (let t = 0; t <= 1000; t += 50) {
      vp.zoomAt({ x: 0, y: 0 }, 1.01);
      expect(root.classList.contains('is-zooming')).toBe(true);
      vi.advanceTimersByTime(50);
      expect(settle).not.toHaveBeenCalled();
    }
    vi.advanceTimersByTime(69);
    expect(settle).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(settle).toHaveBeenCalledTimes(1);
    expect(root.classList.contains('is-zooming')).toBe(false);
    vp.dispose();
  });

  test('W0602-T9 过渡', async () => {
    vi.spyOn(window, 'getComputedStyle').mockReturnValue({
      getPropertyValue: (p: string) => (p === '--hx-t-4' ? '380ms' : 'cubic-bezier(0.2,0.8,0.2,1)'),
    } as unknown as CSSStyleDeclaration);
    const { ctx, root, world, flush, clock } = makeCtx();
    const vp = createViewport(ctx);
    const p = vp.animateTo({ x: 100, y: 0, k: 1 });
    flush();
    clock.t = 100;
    flush();
    root.dispatchEvent(new Event('pointerdown'));
    const v = await p;
    expect(v.x).toBeGreaterThan(0);
    expect(v.x).toBeLessThan(100);
    flush();
    const before = world.style.transform;
    clock.t = 1000;
    flush();
    expect(world.style.transform).toBe(before);
    vp.dispose();

    const r = makeCtx({ reduced: true });
    const vp2 = createViewport(r.ctx);
    await expect(vp2.animateTo({ x: 30, y: 40, k: 2 })).resolves.toEqual({ x: 30, y: 40, k: 2 });
    vp2.dispose();
  });

  test('W0602-T11 预览关闭', () => {
    const { ctx, root, flush, setView, closePeek } = makeCtx({ peek: true });
    const vp = createViewport(ctx);
    root.dispatchEvent(wheel({ deltaMode: 1, deltaY: -1, clientX: 10, clientY: 10 }));
    expect(closePeek).toHaveBeenCalledTimes(1);
    expect(setView).not.toHaveBeenCalled();
    flush();
    expect(setView).toHaveBeenCalledTimes(1);
    vp.dispose();
  });

  test('W0602-T12 文本框滚轮', () => {
    const { ctx, root, flush, setView } = makeCtx();
    const vp = createViewport(ctx);
    const host = document.createElement('div');
    host.setAttribute('data-ctl', 'area');
    const ta = document.createElement('textarea');
    host.append(ta);
    root.append(host);
    const e = wheel({ deltaMode: 1, deltaY: -1 });
    ta.dispatchEvent(e);
    flush();
    expect(e.defaultPrevented).toBe(false);
    expect(setView).not.toHaveBeenCalled();
    vp.dispose();
  });
});
