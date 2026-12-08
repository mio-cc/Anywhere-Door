// W.06.02 §4、§6.3、§6.5、§6.7：视图计算的纯函数（适应画布、移进视口、以光标为中心缩放、侧栏补偿）。
import { ZOOM_MAX, ZOOM_MIN, type View } from '@/state/viewStore';
import type { Pt, Rect } from '../types';

export type Insets = { top: number; right: number; bottom: number; left: number };
export const FIT_PAD = 40;

const MIN_W = 200;
const MIN_H = 160;

function clampK(k: number, max = ZOOM_MAX): number {
  return Math.min(max, Math.max(ZOOM_MIN, k));
}

function visible(vp: { w: number; h: number }, ins: Insets): { x: number; y: number; w: number; h: number } {
  return {
    x: ins.left,
    y: ins.top,
    w: Math.max(MIN_W, vp.w - ins.left - ins.right),
    h: Math.max(MIN_H, vp.h - ins.top - ins.bottom),
  };
}

export function fitTarget(
  b: Rect | null,
  vp: { w: number; h: number },
  ins: Insets,
  o?: { maxK?: number },
): View {
  const a = visible(vp, ins);
  const cx = a.x + a.w / 2;
  const cy = a.y + a.h / 2;
  if (!b) return { x: cx, y: cy, k: 1 };
  const k = clampK(
    Math.min(a.w / (b.w + 2 * FIT_PAD), a.h / (b.h + 2 * FIT_PAD)),
    Math.min(ZOOM_MAX, o?.maxK ?? 1),
  );
  return { x: cx - (b.x + b.w / 2) * k, y: cy - (b.y + b.h / 2) * k, k };
}

export function revealTarget(cur: View, r: Rect, vp: { w: number; h: number }, ins: Insets): View | null {
  const a = visible(vp, ins);
  const sx = r.x * cur.k + cur.x;
  const sy = r.y * cur.k + cur.y;
  const sw = r.w * cur.k;
  const sh = r.h * cur.k;
  if (sx >= a.x && sy >= a.y && sx + sw <= a.x + a.w && sy + sh <= a.y + a.h) return null;
  if (sw <= a.w && sh <= a.h) {
    return {
      x: a.x + a.w / 2 - (r.x + r.w / 2) * cur.k,
      y: a.y + a.h / 2 - (r.y + r.h / 2) * cur.k,
      k: cur.k,
    };
  }
  return fitTarget(r, vp, ins);
}

export function zoomAround(cur: View, s: Pt, f: number): View {
  const k = clampK(cur.k * f);
  const r = k / cur.k;
  return { x: s.x - (s.x - cur.x) * r, y: s.y - (s.y - cur.y) * r, k };
}

export function compensate(cur: View, dLeft: number): View {
  if (dLeft === 0) return cur;
  return { x: cur.x - dLeft, y: cur.y, k: cur.k };
}
