// W.06.02 §6.7（P.09 K97）：观察根元素尺寸与左边缘位移；只在 ResizeObserver 回调里测量，不在帧任务里。
import type { EngineCtx } from '../types';

export function watchResize(
  ctx: EngineCtx,
  onResize: (size: { w: number; h: number }, dLeft: number) => void,
): () => void {
  const root = ctx.scene.root;
  if (typeof ResizeObserver === 'undefined') return () => undefined;
  let left = root.getBoundingClientRect().left;
  const ro = new ResizeObserver((es) => {
    const r = es[es.length - 1]?.contentRect;
    if (!r) return;
    const now = root.getBoundingClientRect().left;
    const dLeft = now - left;
    left = now;
    onResize({ w: r.width, h: r.height }, dLeft);
  });
  ro.observe(root);
  return () => {
    ro.disconnect();
  };
}
