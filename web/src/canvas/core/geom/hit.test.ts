import { describe, expect, it } from 'vitest';
import type { Ulid } from '@/lib/protocol';
import type { PortCand, Rect } from '../types';
import { GRID_CELL, GRID_INDEX_MIN, createGrid, intersects, nearest } from './hit';

function rng(seed: number): () => number {
  let s = seed >>> 0;
  return () => {
    s = (s * 1664525 + 1013904223) >>> 0;
    return s / 0x100000000;
  };
}

describe('W0610-T13 query', () => {
  it('600 节点（启用网格）与线性扫描结果相同（随机 100 个矩形）', () => {
    const rand = rng(42);
    const items: { id: Ulid; r: Rect }[] = [];
    for (let i = 0; i < 600; i++) {
      items.push({
        id: `n${String(i)}` as Ulid,
        r: {
          x: Math.round(rand() * 8000 - 4000),
          y: Math.round(rand() * 8000 - 4000),
          w: 184 + Math.round(rand() * 60),
          h: 60 + Math.round(rand() * 250),
        },
      });
    }
    expect(items.length).toBeGreaterThan(GRID_INDEX_MIN);
    const g = createGrid(GRID_CELL);
    g.rebuild(items);
    for (let q = 0; q < 100; q++) {
      const r: Rect = {
        x: rand() * 9000 - 4500,
        y: rand() * 9000 - 4500,
        w: rand() * 1500,
        h: rand() * 1500,
      };
      const linear = items
        .filter((it) => intersects(it.r, r))
        .map((it) => it.id)
        .sort();
      expect([...g.query(r)].sort()).toEqual(linear);
    }
  });

  it('update 移动和删除条目', () => {
    const g = createGrid(GRID_CELL);
    g.rebuild([{ id: 'a' as Ulid, r: { x: 0, y: 0, w: 10, h: 10 } }]);
    g.update('a' as Ulid, { x: 2000, y: 2000, w: 10, h: 10 });
    expect(g.query({ x: 0, y: 0, w: 50, h: 50 })).toEqual([]);
    expect(g.query({ x: 1990, y: 1990, w: 50, h: 50 })).toEqual(['a']);
    g.update('a' as Ulid, null);
    expect(g.query({ x: 1990, y: 1990, w: 50, h: 50 })).toEqual([]);
  });
});

describe('W0610-T14 nearestPort', () => {
  const cand = (port: string, x: number, y: number): PortCand => ({
    ref: { node: 'n' as Ulid, port },
    at: { x, y },
  });
  it('半径内两个候选取最近', () => {
    const c = [cand('a', 10, 0), cand('b', 4, 3)];
    expect(nearest(c, { x: 0, y: 0 }, 18)?.ref.port).toBe('b');
  });
  it('同距离取先出现的', () => {
    const c = [cand('a', 5, 0), cand('b', 0, 5)];
    expect(nearest(c, { x: 0, y: 0 }, 18)?.ref.port).toBe('a');
  });
  it('都在半径外 → null', () => {
    const c = [cand('a', 30, 0), cand('b', 0, 18)];
    expect(nearest(c, { x: 0, y: 0 }, 18)).toBeNull();
  });
});
