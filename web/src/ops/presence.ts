// W.05 §6.10：上报本页正在编辑的节点（B.05.04 §5）。尾随节流 500ms、每秒最多 2 次、编辑期间每 20 秒重发。
import type { Ulid } from '@/lib/protocol';
import type { Scope } from '@/state/types';

export const PRESENCE_TRAIL_MS = 500;
export const PRESENCE_RESEND_MS = 20_000;

export type PresenceDeps = {
  post: (body: { scope: Scope; editing: readonly Ulid[] }) => Promise<unknown>;
  online: () => boolean;
  setTimer: (f: () => void, ms: number) => unknown;
  clearTimer: (h: unknown) => void;
};

export function createPresence(d: PresenceDeps): {
  setEditing(scope: Scope, ids: readonly Ulid[]): void;
  dispose(): void;
} {
  let cur: { scope: Scope; editing: readonly Ulid[] } | null = null;
  let trail: unknown = null;
  let resend: unknown = null;

  const send = (): void => {
    if (cur === null || !d.online()) return;
    // 失败不提示、不重试（E 级信息）
    d.post(cur).catch(() => undefined);
  };
  const arm = (): void => {
    if (resend !== null) d.clearTimer(resend);
    resend = null;
    if (cur !== null && cur.editing.length > 0) {
      resend = d.setTimer(() => {
        resend = null;
        send();
        arm();
      }, PRESENCE_RESEND_MS);
    }
  };

  return {
    setEditing(scope, ids) {
      cur = { scope, editing: [...ids] };
      if (trail !== null) return; // 500ms 内只发最后一次：每秒最多 2 次
      trail = d.setTimer(() => {
        trail = null;
        send();
        arm();
      }, PRESENCE_TRAIL_MS);
    },
    dispose() {
      if (trail !== null) d.clearTimer(trail);
      if (resend !== null) d.clearTimer(resend);
      trail = resend = null;
    },
  };
}
