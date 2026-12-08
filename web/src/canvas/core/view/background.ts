// W.06.02 §6.1 第 3 条、§6.8：背景层网格跟随视图、指针柔光。
import './background.css';
import { LAYOUT } from '@/lib/protocol';
import type { View } from '@/state/viewStore';
import type { EngineCtx } from '../types';

export function createBackground(ctx: EngineCtx): { apply(v: View): void; dispose(): void } {
  const bg = ctx.scene.bg;
  const root = ctx.scene.root;
  let lastSize = '';
  let lastPos = '';
  let ptr: { x: number; y: number } | null = null;
  let queued = false;

  const writePtr = (): void => {
    queued = false;
    if (!ptr || ctx.deps.theme.reducedMotion()) return;
    bg.style.setProperty('--_px', `${ptr.x.toFixed(0)}px`);
    bg.style.setProperty('--_py', `${ptr.y.toFixed(0)}px`);
  };

  const onMove = (e: PointerEvent): void => {
    if (ctx.deps.theme.reducedMotion()) return;
    ptr = { x: e.offsetX, y: e.offsetY };
    if (queued) return;
    queued = true;
    ctx.frame.request('overlay', writePtr);
  };
  root.addEventListener('pointermove', onMove);

  return {
    apply(v) {
      let step = LAYOUT.grid * v.k;
      if (v.k < 0.5) step *= 2;
      const size = `${String(Number(step.toFixed(2)))}px ${String(Number(step.toFixed(2)))}px`;
      const pos = `${v.x.toFixed(2)}px ${v.y.toFixed(2)}px`;
      if (size !== lastSize) {
        bg.style.backgroundSize = size;
        lastSize = size;
      }
      if (pos !== lastPos) {
        bg.style.backgroundPosition = pos;
        lastPos = pos;
      }
    },
    dispose() {
      root.removeEventListener('pointermove', onMove);
      ptr = null;
    },
  };
}
