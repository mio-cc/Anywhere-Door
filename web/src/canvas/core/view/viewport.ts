// W.06.02 §6.1–§6.7：视口模块。只写世界容器的 transform 和背景层；每帧最多一次 setView（W.06-R3）。
import type { View } from '@/state/viewStore';
import type { EngineCtx, Pt, Rect, ViewportApi } from '../types';
import { parseEase, parseMs } from './animate';
import { createBackground } from './background';
import { compensate, revealTarget, zoomAround } from './fit';
import { watchResize } from './resize';
import { readWheel } from './wheel';

const SETTLE_MS = 120; // U.10.01-R4
// U.10.07-R2：这些元素里的滚轮交给元素自己处理
const OWN_WHEEL = '[data-ctl="area"], [data-scroll], .hx-canvas__ui';

type Anim = { from: View; to: View; t0: number; ms: number; resolve: (v: View) => void };

const same = (a: View, b: View): boolean => a.x === b.x && a.y === b.y && a.k === b.k;
const finite = (v: View): boolean => Number.isFinite(v.x) && Number.isFinite(v.y) && Number.isFinite(v.k);

export function createViewport(ctx: EngineCtx): ViewportApi & { dispose(): void } {
  const { root, world } = ctx.scene;
  const now = ctx.deps.now ?? (() => performance.now());
  const bg = createBackground(ctx);
  const settleFns = new Set<(k: number) => void>();

  let cur: View = ctx.view();
  let written: View | null = null;
  let viewQueued = false;
  let anim: Anim | null = null;
  let zoomTimer: ReturnType<typeof setTimeout> | null = null;
  let zooming = false;
  let origin = root.getBoundingClientRect(); // 只在构造和尺寸回调里测量
  let warned = false;
  let dur = 0;
  let ease = parseEase('');

  // 滚轮在一帧内合并（§6.4）
  let wf = 1;
  let wdx = 0;
  let wdy = 0;
  let wAt: Pt | null = null;
  let wheelQueued = false;

  function readTokens(): void {
    const cs = getComputedStyle(root);
    const t = cs.getPropertyValue('--hx-t-4').trim();
    const e = cs.getPropertyValue('--hx-ease-out').trim();
    dur = parseMs(t);
    ease = parseEase(e);
    const bad = (t !== '' && dur === 0 && !/^0+(\.0+)?m?s$/.test(t)) || !/^cubic-bezier\(/.test(e);
    if (bad && !warned) {
      warned = true;
      console.warn('[canvas] motion token parse failed', { t, e });
    }
  }
  readTokens();
  const unTheme = ctx.deps.theme.subscribe((changed) => {
    if (changed.includes('motion')) readTokens();
  });

  function write(): void {
    if (written && same(written, cur)) return;
    world.style.transform = `translate3d(${cur.x.toFixed(2)}px, ${cur.y.toFixed(2)}px, 0) scale(${cur.k.toFixed(4)})`;
    bg.apply(cur);
    written = { ...cur };
  }

  const viewTask = (): void => {
    viewQueued = false;
    write();
    const store = ctx.doc()?.stores.view;
    if (store && !same(store.getState().view, cur)) store.actions.setView(cur);
  };
  function request(): void {
    if (viewQueued) return;
    viewQueued = true;
    ctx.frame.request('view', viewTask);
  }

  function set(v: View): void {
    if (!finite(v)) return;
    cur = { x: v.x, y: v.y, k: v.k };
    request();
  }

  function stopAnim(): void {
    if (!anim) return;
    const a = anim;
    anim = null;
    a.resolve({ ...cur });
  }

  function markZoom(): void {
    if (!zooming) {
      zooming = true;
      root.classList.add('is-zooming');
    }
    if (zoomTimer !== null) clearTimeout(zoomTimer);
    zoomTimer = setTimeout(() => {
      zoomTimer = null;
      zooming = false;
      root.classList.remove('is-zooming');
      for (const fn of settleFns) fn(cur.k);
    }, SETTLE_MS);
  }

  function panBy(dx: number, dy: number): void {
    set({ x: cur.x + dx, y: cur.y + dy, k: cur.k });
  }

  function zoomAt(s: Pt, f: number): void {
    if (!Number.isFinite(f) || f <= 0) return;
    set(zoomAround(cur, s, f));
    markZoom();
  }

  const wheelTask = (): void => {
    wheelQueued = false;
    const f = wf;
    const at = wAt;
    const dx = wdx;
    const dy = wdy;
    wf = 1;
    wdx = 0;
    wdy = 0;
    wAt = null;
    if (dx !== 0 || dy !== 0) panBy(dx, dy);
    if (f !== 1 && at) zoomAt(at, f);
    viewTask(); // 本帧 view 阶段直接写
  };

  const onWheel = (e: WheelEvent): void => {
    const t = e.target as Element | null;
    if (t && typeof t.closest === 'function' && t.closest(OWN_WHEEL)) return;
    if (!Number.isFinite(e.deltaX) || !Number.isFinite(e.deltaY)) return;
    e.preventDefault();
    stopAnim();
    const it = readWheel(e);
    if (it.kind === 'zoom') {
      if (ctx.nest?.peekOpen()) ctx.nest.closePeek(); // U.13.06 §2：先关预览
      wf *= it.f;
      wAt = { x: e.clientX - origin.left, y: e.clientY - origin.top };
    } else {
      wdx += it.dx;
      wdy += it.dy;
    }
    if (wheelQueued) return;
    wheelQueued = true;
    ctx.frame.request('view', wheelTask);
  };
  const onStop = (): void => {
    stopAnim();
  };
  root.addEventListener('wheel', onWheel, { passive: false });
  root.addEventListener('pointerdown', onStop);
  // 键盘平移经快捷键注册中心调用 panBy，panBy 先 stopAnim（§6.6），这里不直接监听 keydown（W.02.04 §7）

  const step = (): void => {
    const a = anim;
    if (!a) return;
    const p = Math.min(1, (now() - a.t0) / a.ms);
    const e = ease(p);
    const k = Math.exp(Math.log(a.from.k) + (Math.log(a.to.k) - Math.log(a.from.k)) * e);
    set({ x: a.from.x + (a.to.x - a.from.x) * e, y: a.from.y + (a.to.y - a.from.y) * e, k });
    if (p >= 1) {
      anim = null;
      a.resolve({ ...cur });
      return;
    }
    ctx.frame.request('input', step);
  };

  function animateTo(v: View): Promise<View> {
    stopAnim();
    if (!finite(v)) return Promise.resolve({ ...cur });
    if (ctx.deps.theme.reducedMotion() || dur <= 0) {
      set(v);
      return Promise.resolve({ ...cur });
    }
    return new Promise<View>((resolve) => {
      anim = { from: { ...cur }, to: { ...v }, t0: now(), ms: dur, resolve };
      ctx.frame.request('input', step);
    });
  }

  function reveal(r: Rect): Promise<View> {
    const ins = ctx.deps.ui.getState().layout.fitInsets;
    const t = revealTarget(cur, r, ctx.viewport(), ins);
    return t ? animateTo(t) : Promise.resolve({ ...cur });
  }

  const unResize = watchResize(ctx, (_size, dLeft) => {
    origin = root.getBoundingClientRect();
    if (dLeft !== 0) set(compensate(cur, dLeft));
  });

  return {
    apply(v) {
      if (!finite(v)) return;
      cur = { x: v.x, y: v.y, k: v.k };
      write();
    },
    panBy(dx, dy) {
      stopAnim();
      panBy(dx, dy);
    },
    zoomAt,
    animateTo,
    reveal,
    zooming: () => zooming,
    onSettle(fn) {
      settleFns.add(fn);
      return () => {
        settleFns.delete(fn);
      };
    },
    dispose() {
      stopAnim();
      root.removeEventListener('wheel', onWheel);
      root.removeEventListener('pointerdown', onStop);
      if (zoomTimer !== null) clearTimeout(zoomTimer);
      zoomTimer = null;
      root.classList.remove('is-zooming');
      settleFns.clear();
      unResize();
      unTheme();
      bg.dispose();
    },
  };
}
