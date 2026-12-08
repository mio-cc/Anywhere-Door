// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { Ulid } from '@/lib/protocol';
import type { ViewStoreLike } from './types';
import { createViewStore, ZOOM_MAX, type ViewStoreApi } from './viewStore';

class MemStorage implements Storage {
  m = new Map<string, string>();
  gets = 0;
  sets = 0;
  throwOnSet = false;
  get length(): number {
    return this.m.size;
  }
  clear(): void {
    this.m.clear();
  }
  getItem(k: string): string | null {
    this.gets++;
    return this.m.get(k) ?? null;
  }
  key(i: number): string | null {
    return [...this.m.keys()][i] ?? null;
  }
  removeItem(k: string): void {
    this.m.delete(k);
  }
  setItem(k: string, v: string): void {
    this.sets++;
    if (this.throwOnSet) throw new DOMException('full', 'QuotaExceededError');
    this.m.set(k, v);
  }
}

const G = 'G1' as unknown as Ulid;
const A = 'NODEA' as unknown as Ulid;
let clock = 1_000;
const now = (): number => clock;

function mk(storage: Storage, persist = true, scope: 'root' | Ulid = 'root'): ViewStoreApi {
  return createViewStore({ graphId: G, scope, persist, storage, now });
}

beforeEach(() => {
  vi.useFakeTimers();
  clock = 1_000;
});
afterEach(() => {
  vi.useRealTimers();
});

describe('viewStore', () => {
  test('W0302-T1 内存恢复', () => {
    const s = mk(new MemStorage(), false);
    s.actions.markFitted({ x: 10, y: 20, k: 0.8 });
    s.actions.enterScope(A);
    expect(s.getState().needsFit).toBe(true);
    s.actions.enterScope('root');
    expect(s.getState().view).toEqual({ x: 10, y: 20, k: 0.8 });
    expect(s.getState().needsFit).toBe(false);
    const like: ViewStoreLike = s;
    expect(like.getState().scope).toBe('root');
  });

  test('W0302-T2 跨实例恢复', () => {
    const st = new MemStorage();
    const s1 = mk(st);
    s1.actions.setView({ x: -120.5, y: 40, k: 0.8 });
    s1.actions.dispose();
    const s2 = mk(st);
    expect(s2.getState().view).toEqual({ x: -120.5, y: 40, k: 0.8 });
    expect(s2.getState().needsFit).toBe(false);
  });

  test('W0302-T3 非法记录', () => {
    const bad = ['abc', '{"x":1}', '{"x":0,"y":0,"k":9}', '{"x":1e9,"y":0,"k":1}'];
    for (const raw of bad) {
      const st = new MemStorage();
      st.m.set('hx:view:G1:root', raw);
      const s = mk(st);
      expect(s.getState().needsFit, raw).toBe(true);
      expect(s.getState().view, raw).toEqual({ x: 0, y: 0, k: 1 });
    }
  });

  test('W0302-T4 防抖写盘', () => {
    const st = new MemStorage();
    const s = mk(st);
    for (let i = 0; i < 60; i++) {
      s.actions.setView({ x: i, y: 0, k: 1 });
      vi.advanceTimersByTime(16);
    }
    expect(st.sets).toBe(0);
    vi.advanceTimersByTime(500);
    expect(st.sets).toBe(1);
    expect(JSON.parse(st.m.get('hx:view:G1:root') ?? '{}')).toMatchObject({ x: 59, y: 0, k: 1 });
    s.actions.setView({ x: 1, y: 1, k: 1 });
    s.actions.enterScope(A);
    expect(st.sets).toBe(2);
  });

  test('W0302-T5 清理', () => {
    const st = new MemStorage();
    for (let i = 0; i < 300; i++) {
      st.m.set(`hx:view:OLD:N${String(i)}`, JSON.stringify({ x: 0, y: 0, k: 1, t: 1_000_000 + i }));
    }
    st.m.set('hx:other', 'keep');
    clock = 9_999_999;
    const s = mk(st);
    s.actions.setView({ x: 1, y: 2, k: 1 });
    s.actions.flush();
    const keys = [...st.m.keys()].filter((k) => k.startsWith('hx:view:'));
    expect(keys).toHaveLength(251);
    for (let i = 0; i < 50; i++) expect(st.m.has(`hx:view:OLD:N${String(i)}`)).toBe(false);
    expect(st.m.has('hx:view:OLD:N50')).toBe(true);
    expect(st.m.has('hx:view:G1:root')).toBe(true);
    expect(st.m.get('hx:other')).toBe('keep');
  });

  test('W0302-T6 zoomPct 防抖', () => {
    const s = mk(new MemStorage(), false);
    let calls = 0;
    s.subscribe((n, p) => {
      if (n.zoomPct !== p.zoomPct) calls++;
    });
    for (let t = 0; t < 1000; t += 16) {
      s.actions.setView({ x: 0, y: 0, k: 1 + t / 2000 });
      vi.advanceTimersByTime(16);
    }
    expect(calls).toBe(0);
    vi.advanceTimersByTime(150);
    expect(calls).toBe(1);
    expect(s.getState().zoomPct).toBe(Math.round(s.getState().view.k * 100));
    calls = 0;
    for (let i = 0; i < 30; i++) s.actions.setView({ x: i, y: 0, k: s.getState().view.k });
    vi.advanceTimersByTime(1000);
    expect(calls).toBe(0);
  });

  test('W0302-T7 不持久化', () => {
    const st = new MemStorage();
    const s = mk(st, false);
    s.actions.setView({ x: 1, y: 1, k: 1 });
    s.actions.enterScope(A);
    s.actions.flush();
    document.dispatchEvent(new Event('visibilitychange'));
    vi.advanceTimersByTime(1000);
    s.actions.dispose();
    expect(st.gets).toBe(0);
    expect(st.sets).toBe(0);
  });

  test('W0302-T8 存储抛错', () => {
    const st = new MemStorage();
    st.throwOnSet = true;
    const s = mk(st);
    s.actions.setView({ x: 5, y: 6, k: 1.2 });
    expect(() => vi.advanceTimersByTime(500)).not.toThrow();
    expect(st.sets).toBe(1);
    s.actions.setView({ x: 7, y: 8, k: 1.2 });
    vi.advanceTimersByTime(500);
    expect(() => {
      s.actions.enterScope(A);
    }).not.toThrow();
    s.actions.flush();
    expect(st.sets).toBe(1);
    s.actions.enterScope('root');
    expect(s.getState().view).toEqual({ x: 7, y: 8, k: 1.2 });
  });

  test('W0302-T9 页面隐藏', () => {
    const st = new MemStorage();
    const s = mk(st);
    s.actions.setView({ x: 3, y: 4, k: 1 });
    expect(st.sets).toBe(0);
    const prev = Object.getOwnPropertyDescriptor(document, 'visibilityState');
    Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true });
    document.dispatchEvent(new Event('visibilitychange'));
    expect(st.sets).toBe(1);
    if (prev) Object.defineProperty(document, 'visibilityState', prev);
    else delete (document as unknown as Record<string, unknown>)['visibilityState'];
    s.actions.dispose();
  });

  test('W0302-T10 夹紧', () => {
    const err = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const s = mk(new MemStorage(), false);
    s.actions.setView({ x: 1, y: 2, k: 5 });
    expect(s.getState().view.k).toBe(ZOOM_MAX);
    s.actions.setView({ x: NaN, y: 0, k: 1 });
    expect(s.getState().view).toEqual({ x: 1, y: 2, k: 2.5 });
    err.mockRestore();
  });
});
