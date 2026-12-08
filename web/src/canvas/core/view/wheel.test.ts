import { expect, test } from 'vitest';
import { readWheel } from './wheel';

const ev = (
  o: Partial<{ deltaX: number; deltaY: number; deltaMode: number; ctrlKey: boolean; metaKey: boolean }>,
) => ({
  deltaX: 0,
  deltaY: 0,
  deltaMode: 0,
  ctrlKey: false,
  metaKey: false,
  ...o,
});

test('W0602-T3 滚轮判定', () => {
  const a = readWheel(ev({ deltaMode: 1, deltaY: 3 }));
  expect(a.kind).toBe('zoom');
  if (a.kind === 'zoom') expect(a.f).toBeCloseTo(1 / 1.1);
  const b = readWheel(ev({ deltaY: 100 }));
  expect(b.kind).toBe('zoom');
  if (b.kind === 'zoom') expect(b.f).toBeCloseTo(1 / 1.1);
  const c = readWheel(ev({ ctrlKey: true, deltaY: -4 }));
  expect(c.kind).toBe('zoom');
  if (c.kind === 'zoom') expect(c.f).toBeGreaterThan(1);
  expect(readWheel(ev({ deltaX: 12, deltaY: 8 }))).toEqual({ kind: 'pan', dx: -12, dy: -8 });
});
