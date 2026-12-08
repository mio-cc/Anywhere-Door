import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, test, vi } from 'vitest';
import type { EngineCtx } from '../types';
import { createLod, lodOf } from './lod';

const here = dirname(fileURLToPath(import.meta.url));
const css = readFileSync(resolve(here, 'lod.css'), 'utf8');

function makeCtx(k: number) {
  const root = document.createElement('div');
  root.className = 'hx-canvas';
  const settle = new Set<(k: number) => void>();
  let zooming = false;
  let view = { x: 0, y: 0, k };
  const ctx = {
    scene: { root },
    view: () => view,
    vp: {
      zooming: () => zooming,
      onSettle(fn: (k: number) => void) {
        settle.add(fn);
        return () => settle.delete(fn);
      },
    },
  } as unknown as EngineCtx;
  return {
    ctx,
    root,
    setZooming: (z: boolean) => (zooming = z),
    setK: (nk: number) => (view = { ...view, k: nk }),
    settle: (nk: number) => {
      zooming = false;
      for (const fn of settle) fn(nk);
    },
  };
}

describe('W.06.05 LOD', () => {
  test('W0605-T1 阈值', () => {
    expect(lodOf(0.55)).toBe(1);
    expect(lodOf(0.5499)).toBe(2);
    expect(lodOf(0.3)).toBe(2);
    expect(lodOf(0.2999)).toBe(3);
  });

  test('W0605-T2 只在停下切换', () => {
    const h = makeCtx(1);
    const lod = createLod(h.ctx);
    const before = h.root.className;
    h.setZooming(true);
    for (let k = 1; k >= 0.2; k -= 0.05) {
      h.setK(k);
      lod.sync();
      expect(h.root.className).toBe(before);
      expect(h.root.style.getPropertyValue('--_inv')).toBe('');
    }
    h.settle(0.2);
    expect(h.root.classList.contains('lod-3')).toBe(true);
    expect(h.root.style.getPropertyValue('--_inv')).toBe('5.0000');
    lod.dispose();
  });

  test('W0605-T3 绑定立即设置', () => {
    const h = makeCtx(0.4);
    const lod = createLod(h.ctx);
    lod.sync();
    expect(h.root.classList.contains('lod-2')).toBe(true);
    expect(lod.level()).toBe(2);
    lod.dispose();
  });

  test('W0605-T4 onChange', () => {
    const h = makeCtx(1);
    const lod = createLod(h.ctx);
    const fn = vi.fn();
    lod.onChange(fn);
    h.settle(1);
    h.settle(0.2);
    h.settle(0.25);
    h.settle(0.4);
    expect(fn.mock.calls).toEqual([[3], [2]]);
    lod.dispose();
  });

  test('W0605-T5 不用 display', () => {
    const rules = [...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{([^}]*)\}/g)].filter((m) =>
      /lod-[23]/.test(m[1] ?? ''),
    );
    expect(rules.length).toBeGreaterThan(0);
    for (const r of rules) {
      const props = (r[2] ?? '')
        .split(';')
        .map((d) => d.split(':')[0]?.trim())
        .filter((p): p is string => !!p);
      for (const p of props) {
        expect(p).not.toBe('display');
        expect(p).toMatch(/^(visibility|opacity|(background-)?color|pointer-events)$/);
      }
    }
  });
});
