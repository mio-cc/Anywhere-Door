// W.06.05 §6.2–§6.4 视口裁剪：当前层节点数 > 150 时只渲染视口附近的节点和连线。
// 节点加 is-culled（content-visibility: hidden，仍在 DOM 里）；连线 display: none（连线层唯一例外）。
import type { Ulid } from '@/lib/protocol';
import type { View } from '@/state/viewStore';
import { edgesIn, nodesIn } from '@/state/graphSelectors';
import type { EngineCtx, LodApi, Pt, Rect } from '../types';

export const CULL_MIN_NODES = 150; // 超过才裁剪（U.10.06-R3、U.17-R7）
export const CULL_MARGIN = 200; // 视口外留的缓冲，屏幕像素
const CTRL_MAX = 180; // 贝塞尔控制点水平偏移上限（W.06.10）
const PAN_EVERY = 4; // 连续平移期间每 4 帧裁剪一次
const SETTLE_MS = 80; // 视图停止变化 80ms 后再裁剪一次

export function visibleRect(v: View, vp: { w: number; h: number }, margin: number): Rect {
  const m = margin / v.k;
  return { x: -v.x / v.k - m, y: -v.y / v.k - m, w: vp.w / v.k + 2 * m, h: vp.h / v.k + 2 * m };
}

export function edgeBox(a: Pt, b: Pt): Rect {
  const off = Math.min(CTRL_MAX, Math.max(Math.abs(b.x - a.x) / 2, 0)) || 0;
  const x0 = Math.min(a.x, b.x) - off;
  const x1 = Math.max(a.x, b.x) + off;
  const y0 = Math.min(a.y, b.y);
  const y1 = Math.max(a.y, b.y);
  return { x: x0, y: y0, w: x1 - x0, h: y1 - y0 };
}

const hit = (a: Rect, b: Rect): boolean =>
  a.x <= b.x + b.w && b.x <= a.x + a.w && a.y <= b.y + b.h && b.y <= a.y + a.h;

export function createCull(
  ctx: EngineCtx,
): Pick<LodApi, 'visible' | 'culling' | 'onReveal' | 'pin'> & { recull(): void; dispose(): void } {
  const culled = new Set<Ulid>();
  const hiddenEdges = new Set<Ulid>();
  const pinned = new Map<Ulid, number>();
  const reveals = new Set<(ids: readonly Ulid[]) => void>();
  let on = false;
  let lastView: View | null = null;
  let frameCount = 0;
  let timer: ReturnType<typeof setTimeout> | null = null;
  let disposed = false;
  let erred = false;

  function edgeEl(id: Ulid): SVGGElement | undefined {
    return ctx.pool?.has('edge', id) ? ctx.pool.edge(id) : undefined;
  }

  function restoreAll(): void {
    for (const id of culled) ctx.nodes?.el(id)?.classList.remove('is-culled');
    for (const id of hiddenEdges) edgeEl(id)?.style.removeProperty('display');
    culled.clear();
    hiddenEdges.clear();
  }

  function run(): void {
    if (disposed) return;
    const m = ctx.model();
    const geom = ctx.geom;
    if (!m || !geom) return;
    const nodes = nodesIn(m, ctx.scope());
    if (nodes.length <= CULL_MIN_NODES) {
      if (on) restoreAll();
      on = false;
      return;
    }
    on = true;
    const vp = ctx.viewport();
    if (vp.w <= 0 || vp.h <= 0) return; // §8：保持上一次的结果
    const range = visibleRect(ctx.view(), vp, CULL_MARGIN);
    let vis: Set<Ulid>;
    try {
      vis = new Set(geom.query(range));
    } catch (err) {
      if (!erred) console.error('[canvas] cull: geom.query', err);
      erred = true;
      vis = new Set(nodes.map((n) => n.id));
    }
    for (const id of pinned.keys()) vis.add(id);
    const revealed: Ulid[] = [];
    for (const n of nodes) {
      const was = culled.has(n.id);
      const now = !vis.has(n.id);
      if (was === now) continue;
      const el = ctx.nodes?.el(n.id);
      if (now) {
        culled.add(n.id);
        el?.classList.add('is-culled');
      } else {
        culled.delete(n.id);
        el?.classList.remove('is-culled');
        revealed.push(n.id);
      }
    }
    for (const e of edgesIn(m, ctx.scope())) {
      const hide =
        culled.has(e.from.node) &&
        culled.has(e.to.node) &&
        !hit(edgeBox(geom.portPos(e.from, 'out'), geom.portPos(e.to, 'in')), range);
      if (hide === hiddenEdges.has(e.id)) continue;
      const el = edgeEl(e.id);
      if (hide) {
        hiddenEdges.add(e.id);
        el?.style.setProperty('display', 'none');
      } else {
        hiddenEdges.delete(e.id);
        el?.style.removeProperty('display');
      }
    }
    if (revealed.length > 0) for (const fn of [...reveals]) fn(revealed);
  }

  // 每帧在 cull 阶段观察视图：变化中每 4 帧裁剪一次；停下 80ms 后再一次
  function watch(): void {
    if (disposed) return;
    const v = ctx.view();
    if (
      lastView !== null &&
      v !== lastView &&
      (v.x !== lastView.x || v.y !== lastView.y || v.k !== lastView.k)
    ) {
      frameCount++;
      if (frameCount % PAN_EVERY === 0) run();
      if (timer) clearTimeout(timer);
      timer = setTimeout(() => {
        timer = null;
        frameCount = 0;
        ctx.frame.request('cull', run);
      }, SETTLE_MS);
    }
    lastView = v;
    ctx.frame.request('cull', watch);
  }
  ctx.frame.request('cull', watch);

  return {
    visible: (id) => !on || !culled.has(id),
    culling: () => on,
    onReveal(fn) {
      reveals.add(fn);
      return () => {
        reveals.delete(fn);
      };
    },
    pin(ids) {
      const list = [...ids];
      for (const id of list) pinned.set(id, (pinned.get(id) ?? 0) + 1);
      if (on) ctx.frame.request('cull', run);
      let done = false;
      return () => {
        if (done) return;
        done = true;
        for (const id of list) {
          const c = (pinned.get(id) ?? 1) - 1;
          if (c <= 0) pinned.delete(id);
          else pinned.set(id, c);
        }
      };
    },
    // 结构变化、视口尺寸变化、绑定 / 换层后：下一帧裁剪一次
    recull() {
      ctx.frame.request('cull', run);
    },
    dispose() {
      disposed = true;
      if (timer) clearTimeout(timer);
      restoreAll();
      pinned.clear();
      reveals.clear();
    },
  };
}
