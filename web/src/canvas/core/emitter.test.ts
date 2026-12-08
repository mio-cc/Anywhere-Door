import { describe, expect, it, vi } from 'vitest';
import { createEmitter } from './emitter';

describe('emitter', () => {
  it('on / emit / 退订 / clear；监听函数抛错不影响其他监听者', () => {
    const e = createEmitter<{ a: number; b: string }>();
    const err = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const f1 = vi.fn(() => {
      throw new Error('boom');
    });
    const f2 = vi.fn();
    const off = e.on('a', f1);
    e.on('a', f2);
    e.emit('a', 1);
    expect(f2).toHaveBeenCalledWith(1);
    expect(err).toHaveBeenCalledTimes(1);
    off();
    e.emit('a', 2);
    expect(f1).toHaveBeenCalledTimes(1);
    e.clear();
    e.emit('a', 3);
    expect(f2).toHaveBeenCalledTimes(2);
    err.mockRestore();
  });
});
