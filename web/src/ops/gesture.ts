// W.05 §6.8：连续拖动、步进、滑块的手势（C.05.04 §4、U.13.02-R1）。最多每 250ms 提交一次。
import type { Ulid } from '@/lib/protocol';
import type { DispatchResult, Gesture, OpDraft } from './types';

export const GESTURE_THROTTLE_MS = 250;

export type GestureDeps = {
  send: (op: OpDraft, o: { groupId: Ulid; coalesceKey: string }) => Promise<DispatchResult>;
  newId: () => Ulid;
  now: () => number;
  setTimer: (f: () => void, ms: number) => unknown;
  clearTimer: (h: unknown) => void;
};

export function createGesture(kind: 'drag' | 'step' | 'slide', revert: OpDraft, d: GestureDeps): Gesture {
  const groupId = d.newId();
  const coalesceKey = `${kind}:${String(d.newId())}`;
  let last = -Infinity;
  let latest: OpDraft | null = null;
  let timer: unknown = null;
  let sent = false;
  let closed = false;

  const fire = (op: OpDraft): Promise<DispatchResult> => {
    last = d.now();
    sent = true;
    latest = null;
    return d.send(op, { groupId, coalesceKey });
  };
  const stopTimer = (): void => {
    if (timer !== null) d.clearTimer(timer);
    timer = null;
  };

  return {
    groupId,
    update(op) {
      if (closed) return;
      latest = op;
      const wait = last + GESTURE_THROTTLE_MS - d.now();
      if (wait <= 0) {
        stopTimer();
        void fire(op);
      } else if (timer === null) {
        timer = d.setTimer(() => {
          timer = null;
          if (latest !== null && !closed) void fire(latest);
        }, wait);
      }
    },
    end(op) {
      closed = true;
      stopTimer();
      const final = op ?? latest;
      if (final === null) return Promise.resolve({ status: 'applied', version: 0 });
      return fire(final);
    },
    cancel() {
      closed = true;
      stopTimer();
      latest = null;
      if (sent) void d.send(revert, { groupId, coalesceKey });
    },
  };
}
