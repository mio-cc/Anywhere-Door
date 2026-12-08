// W.06.10 §6.5：连线贝塞尔（两端切线水平）。纯函数，不读 DOM。
import type { Pt, Rect } from '../types';
import { BEZIER } from './const';

function offsetOf(a: Pt, b: Pt): number {
  const dx = b.x - a.x;
  if (dx < 0) return BEZIER.back;
  return Math.min(BEZIER.max, Math.max(BEZIER.min, Math.abs(dx) * BEZIER.ratio));
}

function f(n: number): string {
  return String(Math.round(n * 10) / 10);
}

export function bezier(a: Pt, b: Pt): { d: string; mid: Pt } {
  const off = offsetOf(a, b);
  const c1x = a.x + off;
  const c2x = b.x - off;
  const d = `M ${f(a.x)} ${f(a.y)} C ${f(c1x)} ${f(a.y)} ${f(c2x)} ${f(b.y)} ${f(b.x)} ${f(b.y)}`;
  const mid = { x: (a.x + 3 * c1x + 3 * c2x + b.x) / 8, y: (a.y + 3 * a.y + 3 * b.y + b.y) / 8 };
  return { d, mid };
}

// 四个点（端点 + 控制点）的包围盒；曲线总在控制点凸包内
export function bezierBox(a: Pt, b: Pt): Rect {
  const off = offsetOf(a, b);
  const xs = [a.x, a.x + off, b.x - off, b.x];
  const x = Math.min(...xs);
  const y = Math.min(a.y, b.y);
  return { x, y, w: Math.max(...xs) - x, h: Math.max(a.y, b.y) - y };
}
