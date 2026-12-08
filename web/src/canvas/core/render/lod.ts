// W.06.05 LOD：按缩放决定细节级别，只在缩放停下（或绑定、换层、适应画布）时切换（U.10.06-R2）。
// 根元素换类 lod-2 / lod-3（第 1 级不加类），并写 --_inv = 1 / k（保留 4 位小数）。样式在 lod.css。
import type { EngineCtx, Lod, LodApi } from '../types';
import { createCull } from './cull';

export const LOD_FULL = 0.55; // k ≥ 0.55：第 1 级（K94）
export const LOD_TITLE = 0.3; // k < 0.3：第 3 级；之间为第 2 级

export function lodOf(k: number): Lod {
  if (k >= LOD_FULL) return 1;
  if (k >= LOD_TITLE) return 2;
  return 3;
}

const CLS: Record<Lod, string | null> = { 1: null, 2: 'lod-2', 3: 'lod-3' };

export function createLod(
  ctx: EngineCtx,
): Omit<LodApi, 'visible' | 'culling' | 'onReveal' | 'pin'> & { sync(): void; dispose(): void } {
  const root = ctx.scene.root;
  const fns = new Set<(l: Lod) => void>();
  let level: Lod = 1;

  function writeInv(k: number): void {
    if (!(k > 0)) return;
    root.style.setProperty('--_inv', (1 / k).toFixed(4));
  }
  function setLevel(next: Lod): void {
    if (next === level) return;
    const prev = CLS[level];
    if (prev) root.classList.remove(prev);
    const cls = CLS[next];
    if (cls) root.classList.add(cls);
    level = next;
    for (const fn of [...fns]) fn(next);
  }
  function applyK(k: number): void {
    setLevel(lodOf(k));
    writeInv(k);
  }

  const offSettle =
    ctx.vp?.onSettle((k) => {
      applyK(k);
    }) ?? (() => undefined);

  return {
    level: () => level,
    onChange(fn) {
      fns.add(fn);
      return () => {
        fns.delete(fn);
      };
    },
    // §6.1-1：绑定、换层、fit 完成时直接按当前 k 设级别；缩放过程中不调用（Q92 方案 A）
    sync() {
      if (ctx.vp?.zooming()) return;
      applyK(ctx.view().k);
    },
    dispose() {
      offSettle();
      fns.clear();
      const cls = CLS[level];
      if (cls) root.classList.remove(cls);
      root.style.removeProperty('--_inv');
      level = 1;
    },
  };
}

// Q92 方案 A：合成 ModuleFactories.lod 所需的单个 LodApi（注入归后续接线）
export function createLodModule(ctx: EngineCtx): LodApi & { sync(): void; recull(): void; dispose(): void } {
  const lod = createLod(ctx);
  const cull = createCull(ctx);
  return {
    level: lod.level,
    onChange: lod.onChange,
    sync() {
      lod.sync();
      cull.recull();
    },
    visible: cull.visible,
    culling: cull.culling,
    onReveal: cull.onReveal,
    pin: cull.pin,
    recull: () => {
      cull.recull();
    },
    dispose() {
      cull.dispose();
      lod.dispose();
    },
  };
}
