import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Ulid } from '@/lib/protocol';
import type { RestClient } from './deps';
import { createActivityPoller } from './activityPoller';
import { createSessionStore, type ActivityDiff } from './sessionStore';
import type { UiStoreApi } from './uiStore';

const U = (s: string): Ulid => s as unknown as Ulid;
const S1 = U('01JDSES0000000000000000001');
const R1 = U('01JDRVN000000000000000000A');

afterEach(() => {
  vi.useRealTimers();
});

describe('W.03.05 活动刷新', () => {
  it('W0305-T7 活动刷新：可见时每 5 秒 3 个请求；隐藏时 0；重新可见立即 1 次；onActivity 收到 runEnded', async () => {
    vi.useFakeTimers();
    let running = true;
    const get = vi.fn((path: string): Promise<unknown> => {
      if (path === '/runs') return Promise.resolve({ items: running ? [{ id: R1, sessionId: S1 }] : [] });
      if (path === '/approvals') return Promise.resolve({ groups: [] });
      return Promise.resolve({ global: false, runIds: [] });
    });
    const client = { get } as unknown as RestClient;
    const session = createSessionStore({ client });
    const ui = {
      getState: () => ({ net: 'online' }),
      subscribe: () => () => undefined,
    } as unknown as UiStoreApi;
    let visible = true;
    let onVis: () => void = () => undefined;
    const poller = createActivityPoller({
      client,
      ingest: session.ingest,
      ui,
      visibility: {
        visible: () => visible,
        onChange: (fn) => {
          onVis = fn;
          return () => undefined;
        },
      },
    });
    const diffs: ActivityDiff[] = [];
    session.store.actions.onActivity((d) => diffs.push(d));

    await vi.advanceTimersByTimeAsync(300); // 启动时立即一次
    expect(get).toHaveBeenCalledTimes(3);
    expect(session.store.getState().activity.bySession.get(S1)?.runningRunIds).toEqual([R1]);
    get.mockClear();
    await vi.advanceTimersByTimeAsync(4700);
    expect(get).toHaveBeenCalledTimes(3);

    get.mockClear();
    visible = false;
    onVis();
    await vi.advanceTimersByTimeAsync(20_000);
    expect(get).toHaveBeenCalledTimes(0);

    running = false;
    visible = true;
    onVis();
    await vi.advanceTimersByTimeAsync(300);
    expect(get).toHaveBeenCalledTimes(3);
    expect(diffs.some((d) => d.runEnded.some((r) => r.runId === R1 && r.sessionId === S1))).toBe(true);
    poller.dispose();
    session.dispose();
  });
});
