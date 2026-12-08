// W.06.10 §4、§6.4：矩形相交、均匀网格空间索引、最近端口。纯函数，不读 DOM。
import type { Ulid } from '@/lib/protocol';
import type { PortCand, Pt, Rect } from '../types';

export const GRID_INDEX_MIN = 500; // 当前层节点 + 便签超过它才启用网格索引
export const GRID_CELL = 400; // 世界像素

export function intersects(a: Rect, b: Rect): boolean {
  return a.x <= b.x + b.w && b.x <= a.x + a.w && a.y <= b.y + b.h && b.y <= a.y + a.h;
}

export function createGrid(cell: number): {
  rebuild(items: Iterable<{ id: Ulid; r: Rect }>): void;
  update(id: Ulid, r: Rect | null): void;
  query(r: Rect): Ulid[];
} {
  const cells = new Map<string, Set<Ulid>>();
  const rects = new Map<Ulid, Rect>();

  const span = (r: Rect): [number, number, number, number] => [
    Math.floor(r.x / cell),
    Math.floor((r.x + r.w) / cell),
    Math.floor(r.y / cell),
    Math.floor((r.y + r.h) / cell),
  ];
  const each = (r: Rect, fn: (key: string) => void): void => {
    const [x0, x1, y0, y1] = span(r);
    for (let cx = x0; cx <= x1; cx++) for (let cy = y0; cy <= y1; cy++) fn(`${String(cx)},${String(cy)}`);
  };
  const add = (id: Ulid, r: Rect): void => {
    rects.set(id, r);
    each(r, (k) => {
      let s = cells.get(k);
      if (s === undefined) {
        s = new Set();
        cells.set(k, s);
      }
      s.add(id);
    });
  };
  const remove = (id: Ulid): void => {
    const old = rects.get(id);
    if (old === undefined) return;
    rects.delete(id);
    each(old, (k) => {
      const s = cells.get(k);
      if (s === undefined) return;
      s.delete(id);
      if (s.size === 0) cells.delete(k);
    });
  };

  return {
    rebuild(items) {
      cells.clear();
      rects.clear();
      for (const it of items) add(it.id, it.r);
    },
    update(id, r) {
      remove(id);
      if (r !== null) add(id, r);
    },
    query(r) {
      const seen = new Set<Ulid>();
      const out: Ulid[] = [];
      each(r, (k) => {
        const s = cells.get(k);
        if (s === undefined) return;
        for (const id of s) {
          if (seen.has(id)) continue;
          seen.add(id);
          const ir = rects.get(id);
          if (ir !== undefined && intersects(ir, r)) out.push(id);
        }
      });
      return out;
    },
  };
}

// 平方距离最小且 < r² 的候选；同距离取先出现的
export function nearest(c: readonly PortCand[], p: Pt, r: number): PortCand | null {
  let best: PortCand | null = null;
  let bestD = r * r;
  for (const cand of c) {
    const dx = cand.at.x - p.x;
    const dy = cand.at.y - p.y;
    const d = dx * dx + dy * dy;
    if (d < bestD) {
      bestD = d;
      best = cand;
    }
  }
  return best;
}
