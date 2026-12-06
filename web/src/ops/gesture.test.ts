import { describe, expect, test } from 'vitest';
import type { Ulid } from '@/lib/protocol';
import { createGesture, type GestureDeps } from './gesture';
import type { OpDraft } from './types';

function clock() {
  let t = 0;
  let timers: { at: number; f: () => void; id: number }[] = [];
  let seq = 0;
  return {
    now: () => t,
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
const mv = (x: number): OpDraft =>
  ({ kind: 'move_nodes', payload: { moves: [{ id: 'N', to: { x, y: 0 } }] } }) as unknown as OpDraft;

function setup() {
  const c = clock();
  const sent: { op: OpDraft; groupId: Ulid; coalesceKey: string }[] = [];
  let n = 0;
  const d: GestureDeps = {
    send: (op, o) => {
      sent.push({ op, ...o });
      return Promise.resolve({ status: 'applied', version: 1 });
    },
    newId: () => `ID${String(++n)}` as unknown as Ulid,
    now: c.now,
    setTimer: c.setTimer,
    clearTimer: c.clearTimer,
  };
  return { c, sent, d };
}

describe('gesture', () => {
  test('W05-T14 手势节流', async () => {
    const s = setup();
    const g = createGesture('drag', mv(0), s.d);
    for (let i = 0; i < 180; i++) {
      g.update(mv(i));
      s.c.advance(3000 / 180);
    }
    expect(s.sent.length).toBeLessThanOrEqual(13);
    expect(new Set(s.sent.map((x) => x.coalesceKey)).size).toBe(1);
    expect(new Set(s.sent.map((x) => x.groupId)).size).toBe(1);
    const before = s.sent.length;
    await g.end(mv(999));
    expect(s.sent.length).toBe(before + 1);
    expect(s.sent.at(-1)?.op).toEqual(mv(999));

    const a = setup();
    const g2 = createGesture('drag', mv(-1), a.d);
    g2.update(mv(1));
    g2.cancel();
    expect(a.sent.map((x) => x.op)).toEqual([mv(1), mv(-1)]);

    const b = setup();
    const g3 = createGesture('slide', mv(-1), b.d);
    g3.cancel();
    expect(b.sent.length).toBe(0);
  });
});
