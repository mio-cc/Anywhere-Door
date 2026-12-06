import { describe, expect, test } from 'vitest';
import type { Ulid } from '@/lib/protocol';
import { createPresence } from './presence';

function clock() {
  let t = 0;
  let timers: { at: number; f: () => void; id: number }[] = [];
  let seq = 0;
  return {
    setTimer: (f: () => void, ms: number) => {
      const id = ++seq;
      timers.push({ at: t + ms, f, id });
      return id;
    },
    clearTimer: (h: unknown) => {
      timers = timers.filter((x) => x.id !== h);
    },
    advance(ms: number) {
      const end = t + ms;
      for (;;) {
        const next = timers.filter((x) => x.at <= end).sort((a, b) => a.at - b.at)[0];
        if (next === undefined) break;
        timers = timers.filter((x) => x !== next);
        t = next.at;
        next.f();
      }
      t = end;
    },
  };
}
const U = (s: string): Ulid => s as unknown as Ulid;

describe('presence', () => {
  test('W05-T21 presence', () => {
    const c = clock();
    const posts: (readonly Ulid[])[] = [];
    const p = createPresence({
      post: (b) => {
        posts.push(b.editing);
        return Promise.resolve();
      },
      online: () => true,
      setTimer: c.setTimer,
      clearTimer: c.clearTimer,
    });
    for (let i = 0; i < 10; i++) {
      p.setEditing('root', [U('N1')]);
      c.advance(100);
    }
    expect(posts.length).toBeLessThanOrEqual(2);
    const after1s = posts.length;
    c.advance(45_000);
    expect(posts.length - after1s).toBe(2);
    p.setEditing('root', []);
    c.advance(1000);
    expect(posts.at(-1)).toEqual([]);
    const n = posts.length;
    c.advance(60_000);
    expect(posts.length).toBe(n);
    p.dispose();
  });
});
