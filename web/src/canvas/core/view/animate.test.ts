import { expect, test } from 'vitest';
import { parseEase, parseMs } from './animate';

test('W0602-T10 令牌解析', () => {
  expect(parseMs('380ms')).toBe(380);
  expect(parseMs('.2s')).toBe(200);
  expect(parseMs('bad')).toBe(0);
  // 数值解：用牛顿法独立求 x(t)=0.5 的 t，再算 y(t)
  const x1 = 0.2,
    y1 = 0.8,
    x2 = 0.2,
    y2 = 1;
  const bx = (t: number) => 3 * (1 - t) ** 2 * t * x1 + 3 * (1 - t) * t * t * x2 + t ** 3;
  const dbx = (t: number) => 3 * (1 - t) ** 2 * x1 + 6 * (1 - t) * t * (x2 - x1) + 3 * t * t * (1 - x2);
  const by = (t: number) => 3 * (1 - t) ** 2 * t * y1 + 3 * (1 - t) * t * t * y2 + t ** 3;
  let t = 0.5;
  for (let i = 0; i < 20; i++) t -= (bx(t) - 0.5) / dbx(t);
  expect(Math.abs(parseEase('cubic-bezier(0.2,0.8,0.2,1)')(0.5) - by(t))).toBeLessThan(0.001);
});
