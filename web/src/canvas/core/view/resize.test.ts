// W.06.02 §6.7（K97）：根元素左边缘位移。
import { afterEach, expect, test, vi } from 'vitest';
import type { EngineCtx } from '../types';
import { watchResize } from './resize';

afterEach(() => {
  vi.unstubAllGlobals();
});

test('W0602-T8/resize 左边缘位移', () => {
  let cb: ((es: { contentRect: { width: number; height: number } }[]) => void) | null = null;
  const disconnect = vi.fn();
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(f: typeof cb) {
        cb = f;
      }
      observe() {}
      disconnect = disconnect;
    },
  );
  const root = document.createElement('div');
  let left = 0;
  root.getBoundingClientRect = () => ({ left }) as DOMRect;
  const ctx = { scene: { root } } as unknown as EngineCtx;
  const on = vi.fn();
  const stop = watchResize(ctx, on);
  left = 208;
  cb!([{ contentRect: { width: 1232, height: 900 } }]);
  expect(on).toHaveBeenLastCalledWith({ w: 1232, h: 900 }, 208);
  cb!([{ contentRect: { width: 892, height: 900 } }]);
  expect(on).toHaveBeenLastCalledWith({ w: 892, h: 900 }, 0);
  stop();
  expect(disconnect).toHaveBeenCalledTimes(1);
});
