import { describe, expect, it } from 'vitest';
import { bezier, bezierBox } from './bezier';

function c1x(d: string): number {
  return Number(d.split(' ')[4]);
}

describe('W0610-T11 贝塞尔', () => {
  it('dx=400 偏移 180；dx=60 偏移 48；dx=-100 偏移 120', () => {
    expect(c1x(bezier({ x: 0, y: 0 }, { x: 400, y: 0 }).d)).toBe(180);
    expect(c1x(bezier({ x: 0, y: 0 }, { x: 60, y: 0 }).d)).toBe(48);
    expect(c1x(bezier({ x: 0, y: 0 }, { x: -100, y: 0 }).d)).toBe(120);
  });

  it('mid 与 (a + 3c1 + 3c2 + b) / 8 一致', () => {
    const a = { x: 10, y: 20 };
    const b = { x: 210, y: 120 };
    const off = 100;
    const { mid, d } = bezier(a, b);
    expect(d).toBe('M 10 20 C 110 20 110 120 210 120');
    expect(mid.x).toBeCloseTo((a.x + 3 * (a.x + off) + 3 * (b.x - off) + b.x) / 8);
    expect(mid.y).toBeCloseTo((a.y + 3 * a.y + 3 * b.y + b.y) / 8);
  });

  it('bezierBox 含控制点', () => {
    expect(bezierBox({ x: 0, y: 0 }, { x: -100, y: 50 })).toEqual({ x: -220, y: 0, w: 340, h: 50 });
  });
});
