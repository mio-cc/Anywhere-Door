// W.06.10 §6.4：端口的世界坐标。纯函数，不读 DOM；y 只取决于 index（W.06.05 §7）。
import type { NodeShape, Pt } from '../types';
import { L } from './const';

export function portPosOf(pos: Pt, shape: NodeShape, port: string, dir: 'in' | 'out'): Pt | null {
  const list = dir === 'in' ? shape.inPorts : shape.outPorts;
  const slot = list.find((p) => p.name === port);
  if (slot === undefined) return null;
  const x = dir === 'in' ? pos.x : pos.x + shape.w;
  if (shape.collapsed) return { x, y: pos.y + L.head / 2 };
  return { x, y: pos.y + L.head + L.pad + slot.index * L.row + L.row / 2 };
}
