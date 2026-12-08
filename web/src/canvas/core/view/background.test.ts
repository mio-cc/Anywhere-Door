// W.06.02 §6.1 第 3 条：背景网格跟随视图。
import { expect, test } from 'vitest';
import type { EngineCtx } from '../types';
import { createBackground } from './background';

function makeCtx() {
  const root = document.createElement('div');
  const bg = document.createElement('div');
  root.append(bg);
  const ctx = {
    deps: { theme: { reducedMotion: () => false, subscribe: () => () => undefined } },
    scene: { root, bg },
    frame: { request: () => undefined },
  } as unknown as EngineCtx;
  return { ctx, bg };
}

test('W0602-T1/bg 网格间距与位置', () => {
  const { ctx, bg } = makeCtx();
  const b = createBackground(ctx);
  b.apply({ x: 12, y: -8, k: 0.4 });
  expect(bg.style.backgroundSize).toBe('16px 16px');
  expect(bg.style.backgroundPosition).toBe('12px -8px');
  b.apply({ x: 0, y: 0, k: 1 });
  expect(bg.style.backgroundSize).toBe('20px 20px');
  b.dispose();
});
