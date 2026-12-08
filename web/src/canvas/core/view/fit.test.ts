import { describe, expect, test } from 'vitest';
import { FIT_PAD, compensate, fitTarget, revealTarget, zoomAround } from './fit';

const vp = { w: 1440, h: 900 };
const ins = { top: 28, right: 28, bottom: 200, left: 64 };

describe('fit', () => {
  test('W0602-T2 以光标为中心', () => {
    const v = zoomAround({ x: 0, y: 0, k: 1 }, { x: 100, y: 50 }, 2);
    expect(100 * v.k + v.x).toBeCloseTo(100);
    expect(50 * v.k + v.y).toBeCloseTo(50);
    const c = zoomAround({ x: 0, y: 0, k: 2 }, { x: 100, y: 50 }, 2);
    expect(c.k).toBe(2.5);
    expect((100 / 2) * c.k + c.x).toBeCloseTo(100);
  });

  test('W0602-T6 适应画布', () => {
    const b = { x: 0, y: 0, w: 1000, h: 500 };
    const W = 1440 - 64 - 28;
    const H = 900 - 28 - 200;
    const want = Math.min(1, Math.min(W / (1000 + 2 * FIT_PAD), H / (500 + 2 * FIT_PAD)));
    const v = fitTarget(b, vp, ins);
    expect(v.k).toBeCloseTo(want);
    expect(500 * v.k + v.x).toBeCloseTo(64 + W / 2);
    expect(250 * v.k + v.y).toBeCloseTo(28 + H / 2);
    const small = fitTarget(b, vp, ins, { maxK: 2.5 });
    expect(small.k).toBeCloseTo(Math.min(W / 1080, H / 580));
    const e = fitTarget(null, vp, ins);
    expect(e).toEqual({ x: 64 + W / 2, y: 28 + H / 2, k: 1 });
  });

  test('W0602-T7 reveal', () => {
    const cur = { x: 0, y: 0, k: 1 };
    expect(revealTarget(cur, { x: 200, y: 100, w: 100, h: 100 }, vp, ins)).toBeNull();
    const p = revealTarget(cur, { x: 3000, y: 3000, w: 100, h: 100 }, vp, ins);
    expect(p).not.toBeNull();
    expect(p?.k).toBe(1);
    const z = revealTarget(cur, { x: 0, y: 0, w: 5000, h: 3000 }, vp, ins);
    expect(z?.k).toBeLessThan(1);
  });

  test('W0602-T8 补偿', () => {
    expect(compensate({ x: 10, y: 5, k: 1 }, 208)).toEqual({ x: -198, y: 5, k: 1 });
    const v = { x: 10, y: 5, k: 1 };
    expect(compensate(v, 0)).toBe(v);
  });
});
