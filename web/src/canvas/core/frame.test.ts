import { describe, expect, it, vi } from 'vitest';
import { createFrame, PHASES } from './frame';

function fakeRaf() {
  let id = 0;
  const cbs = new Map<number, FrameRequestCallback>();
  const raf = vi.fn((cb: FrameRequestCallback) => {
    id += 1;
    cbs.set(id, cb);
    return id;
  });
  const caf = vi.fn((h: number) => {
    cbs.delete(h);
  });
  const tick = () => {
    const list = [...cbs.values()];
    cbs.clear();
    for (const cb of list) cb(0);
  };
  return { raf, caf, tick, pending: () => cbs.size };
}

describe('frame', () => {
  it('PHASES 顺序与 W.06 §6.2 一致', () => {
    expect(PHASES).toEqual(['input', 'view', 'struct', 'patch', 'run', 'geom', 'cull', 'overlay']);
  });

  it('W0601-T3 帧顺序', () => {
    const r = fakeRaf();
    const f = createFrame({ raf: r.raf, caf: r.caf, onError: vi.fn() });
    const log: string[] = [];
    const view = () => log.push('view');
    const overlay = () => log.push('overlay');
    const once = () => log.push('once');
    f.request('patch', () => {
      log.push('patch');
      f.request('view', view);
      f.request('overlay', overlay);
    });
    f.request('geom', once);
    f.request('geom', once);
    f.request('geom', once);
    r.tick();
    expect(log).toEqual(['patch', 'once', 'overlay']);
    expect(r.pending()).toBe(1);
    r.tick();
    expect(log).toEqual(['patch', 'once', 'overlay', 'view']);
    expect(r.raf).toHaveBeenCalledTimes(2);
  });

  it('W0601-T4 空闲不申请帧', () => {
    vi.useFakeTimers();
    try {
      const r = fakeRaf();
      const f = createFrame({ raf: r.raf, caf: r.caf, onError: vi.fn() });
      vi.advanceTimersByTime(5000);
      expect(r.raf).toHaveBeenCalledTimes(0);
      f.request('view', () => undefined);
      r.tick();
      vi.advanceTimersByTime(5000);
      expect(r.raf).toHaveBeenCalledTimes(1);
      f.dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it('任务抛错不影响同帧其他任务；flushNow 同步执行；dispose 取消待办', () => {
    const r = fakeRaf();
    const onError = vi.fn();
    const f = createFrame({ raf: r.raf, caf: r.caf, onError });
    const ok = vi.fn();
    f.request('struct', () => {
      throw new Error('x');
    });
    f.request('struct', ok);
    f.flushNow();
    expect(onError).toHaveBeenCalledWith('struct', expect.any(Error));
    expect(ok).toHaveBeenCalledTimes(1);
    f.request('view', ok);
    f.dispose();
    expect(r.caf).toHaveBeenCalled();
    expect(r.pending()).toBe(0);
    f.dispose();
  });

  it('W0601-T15 帧性能标记', () => {
    const marks: string[] = [];
    const spy = vi.spyOn(performance, 'mark').mockImplementation((n: string) => {
      marks.push(n);
      return undefined as unknown as PerformanceMark;
    });
    try {
      vi.stubGlobal('__HX_PERF__', true);
      const r = fakeRaf();
      const f = createFrame({ raf: r.raf, caf: r.caf, onError: vi.fn() });
      f.request('overlay', () => undefined);
      f.request('view', () => undefined);
      r.tick();
      expect(marks).toEqual([
        'hx:frame:view:s',
        'hx:frame:view:e',
        'hx:frame:overlay:s',
        'hx:frame:overlay:e',
        'hx:frame:end',
      ]);
      marks.length = 0;
      vi.stubGlobal('__HX_PERF__', false);
      f.request('view', () => undefined);
      r.tick();
      expect(marks).toEqual([]);
      f.dispose();
    } finally {
      vi.unstubAllGlobals();
      spy.mockRestore();
    }
  });
});
