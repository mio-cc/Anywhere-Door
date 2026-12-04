// @vitest-environment jsdom
// 原因（W.12 §6.2）：W0405-T6 需要控制 document.visibilityState 并派发 visibilitychange 事件。
import { afterEach, describe, expect, test, vi } from 'vitest';
import { expectConsole, memStorage, useFakeTime } from '@tests/kit';
import { createUiStore, type NetState } from '@/state/uiStore';
import { bindNet, createConnectivity, type Connectivity } from './offline';

type FetchCall = {
  url: string;
  init: RequestInit | undefined;
  at: number;
};

function inputUrl(input: string | URL | Request): string {
  if (typeof input === 'string') return input;
  if (input instanceof URL) return input.toString();
  return input.url;
}

function okHealthResponse(version = '0.1.0'): Response {
  return {
    status: 200,
    ok: true,
    json: () => Promise.resolve({ ok: true, version }),
  } as unknown as Response;
}

function jsonResponse(status: number, body: unknown): Response {
  return {
    status,
    ok: status >= 200 && status < 300,
    json: () => Promise.resolve(body),
  } as unknown as Response;
}

function setVisibility(value: DocumentVisibilityState): void {
  Object.defineProperty(document, 'visibilityState', {
    configurable: true,
    get: () => value,
  });
  document.dispatchEvent(new Event('visibilitychange'));
}

const active: Connectivity[] = [];
function track(c: Connectivity): Connectivity {
  active.push(c);
  return c;
}

afterEach(() => {
  while (active.length > 0) {
    active.pop()?.dispose();
  }
  Object.defineProperty(document, 'visibilityState', {
    configurable: true,
    get: () => 'visible',
  });
  vi.restoreAllMocks();
});

describe('W.04.05 离线与重连', () => {
  test('W0405-T1 短暂中断：reportFailure 后 2 秒内探测成功保持 online，onOnline 一次，订阅者 0 次', async () => {
    const clock = useFakeTime();
    const calls: FetchCall[] = [];
    let attempt = 0;

    const fakeFetch: typeof fetch = (input, init) => {
      calls.push({ url: inputUrl(input), init, at: clock.now() });
      attempt += 1;
      if (attempt === 1) {
        return Promise.reject(new TypeError('Failed to fetch'));
      }
      return Promise.resolve(okHealthResponse());
    };

    const net = track(createConnectivity({ fetch: fakeFetch, now: () => clock.now() }));
    const states: NetState[] = [];
    const onOnline = vi.fn();
    net.subscribe((s) => states.push(s));
    net.onOnline(onOnline);

    net.reportFailure('rest');
    await clock.advance(0);

    expect(calls).toHaveLength(1);
    expect(calls[0]?.url).toBe('/api/v1/health');
    expect(calls[0]?.init?.cache).toBe('no-store');
    expect(calls[0]?.init?.signal).toBeInstanceOf(AbortSignal);
    expect(net.state()).toBe('online');

    // 1 秒后第 2 次探测成功（仍在 2 秒内）
    await clock.advance(1000);
    expect(calls).toHaveLength(2);
    expect(net.state()).toBe('online');
    expect(onOnline).toHaveBeenCalledTimes(1);
    expect(states).toEqual([]);

    // 在线后不再有任何定时器和探测请求
    await clock.advance(10000);
    expect(calls).toHaveLength(2);
    expect(net.state()).toBe('online');
    expect(states).toEqual([]);
  });

  test('W0405-T2 进入重连：一直失败在第 3000ms 变 reconnecting，第 30000ms 变 down，down 后探测间隔 5000ms', async () => {
    const clock = useFakeTime();
    const start = clock.now();
    const probeTimes: number[] = [];

    const fakeFetch: typeof fetch = () => {
      probeTimes.push(clock.now() - start);
      return Promise.reject(new TypeError('connection refused'));
    };

    const net = track(createConnectivity({ fetch: fakeFetch, now: () => clock.now() }));
    const transitions: Array<{ state: NetState; at: number }> = [];
    net.subscribe((s) => transitions.push({ state: s, at: clock.now() - start }));

    net.reportFailure('stream');
    await clock.advance(0);
    expect(net.state()).toBe('online');

    await clock.advance(2999);
    expect(net.state()).toBe('online');
    expect(transitions).toEqual([]);

    await clock.advance(1);
    expect(net.state()).toBe('reconnecting');
    expect(transitions).toEqual([{ state: 'reconnecting', at: 3000 }]);

    await clock.advance(26999);
    expect(net.state()).toBe('reconnecting');

    await clock.advance(1);
    expect(net.state()).toBe('down');
    expect(transitions).toEqual([
      { state: 'reconnecting', at: 3000 },
      { state: 'down', at: 30000 },
    ]);

    const countAtDown = probeTimes.length;
    await clock.advance(15000);
    const afterDown = probeTimes.slice(countAtDown);
    expect(afterDown).toHaveLength(3);
    const prevTime = probeTimes[countAtDown - 1] ?? 0;
    expect((afterDown[0] ?? 0) - prevTime).toBe(5000);
    expect((afterDown[1] ?? 0) - (afterDown[0] ?? 0)).toBe(5000);
    expect((afterDown[2] ?? 0) - (afterDown[1] ?? 0)).toBe(5000);
  });

  test('W0405-T2/非200与超时视为失败：503、ok=false 与 2 秒挂起超时均继续探测并按时进入 reconnecting', async () => {
    const clock = useFakeTime();
    let step = 0;
    let thirdSignal: AbortSignal | null | undefined;

    const fakeFetch: typeof fetch = (_input, init) => {
      step += 1;
      if (step === 1) return Promise.resolve(jsonResponse(503, { ok: false }));
      if (step === 2) return Promise.resolve(jsonResponse(200, { ok: false }));
      if (step === 3) {
        thirdSignal = init?.signal;
        // 第 3 次探测永远不返回，由 2 秒超时判定失败
        return new Promise<Response>(() => {});
      }
      return Promise.reject(new TypeError('offline'));
    };

    const net = track(createConnectivity({ fetch: fakeFetch, now: () => clock.now() }));
    net.reportFailure('rest');
    await clock.advance(0);
    expect(step).toBe(1);
    expect(net.state()).toBe('online');

    await clock.advance(1000);
    expect(step).toBe(2);
    expect(net.state()).toBe('online');

    await clock.advance(1000);
    expect(step).toBe(3);
    expect(thirdSignal?.aborted).toBe(false);

    // 到达 3000ms 时即便第 3 次探测尚未超时，状态仍准时变为 reconnecting
    await clock.advance(1000);
    expect(net.state()).toBe('reconnecting');
    expect(thirdSignal?.aborted).toBe(false);

    // 第 3 次探测在 t=2000 发起，2000ms 后（t=4000）超时中止，再按间隔 1000ms（t=5000）发起第 4 次探测
    await clock.advance(1000);
    expect(thirdSignal?.aborted).toBe(true);
    expect(step).toBe(3);

    await clock.advance(1000);
    expect(step).toBe(4);
  });

  test('W0405-T3 恢复：reconnecting 时 reportOk 立即回到 online、停止探测且 whenOnline 完成', async () => {
    const clock = useFakeTime();
    let probeCount = 0;

    const fakeFetch: typeof fetch = () => {
      probeCount += 1;
      return Promise.reject(new TypeError('offline'));
    };

    const net = track(createConnectivity({ fetch: fakeFetch, now: () => clock.now() }));
    const states: NetState[] = [];
    const onOnline = vi.fn();
    net.subscribe((s) => states.push(s));
    net.onOnline(onOnline);

    // 在线时 whenOnline 立即完成
    let immediateResolved = false;
    void net.whenOnline().then(() => {
      immediateResolved = true;
    });
    await Promise.resolve();
    expect(immediateResolved).toBe(true);

    net.reportFailure('rest');
    await clock.advance(3000);
    expect(net.state()).toBe('reconnecting');

    let waiterResolved = false;
    const waitPromise = net.whenOnline().then(() => {
      waiterResolved = true;
    });
    await Promise.resolve();
    expect(waiterResolved).toBe(false);

    const probesBeforeOk = probeCount;
    net.reportOk();
    expect(net.state()).toBe('online');
    expect(states).toEqual(['reconnecting', 'online']);
    expect(onOnline).toHaveBeenCalledTimes(1);

    await waitPromise;
    expect(waiterResolved).toBe(true);

    // 恢复后停止探测
    await clock.advance(10000);
    expect(probeCount).toBe(probesBeforeOk);
  });

  test('W0405-T3/down时探测成功恢复：down 后探测返回 ok=true 回到 online 并完成 whenOnline', async () => {
    const clock = useFakeTime();
    let recover = false;
    let probeCount = 0;

    const fakeFetch: typeof fetch = () => {
      probeCount += 1;
      if (recover) {
        return Promise.resolve(okHealthResponse('0.2.0'));
      }
      return Promise.reject(new TypeError('down'));
    };

    const net = track(createConnectivity({ fetch: fakeFetch, now: () => clock.now() }));
    const onOnline = vi.fn();
    net.onOnline(onOnline);

    net.reportFailure('stream');
    await clock.advance(30000);
    expect(net.state()).toBe('down');

    let resolved = false;
    const wait = net.whenOnline().then(() => {
      resolved = true;
    });

    recover = true;
    await clock.advance(5000);
    await wait;
    expect(resolved).toBe(true);
    expect(net.state()).toBe('online');
    expect(onOnline).toHaveBeenCalledTimes(1);

    const countAfterRecover = probeCount;
    await clock.advance(15000);
    expect(probeCount).toBe(countAfterRecover);
  });

  test('W0405-T4 401：任意状态 reportUnauthorized 进入 closed，之后 reportOk 无效、不再探测且 whenOnline 永不完成', async () => {
    const clock = useFakeTime();
    let probeCount = 0;
    const fakeFetch: typeof fetch = () => {
      probeCount += 1;
      return Promise.reject(new TypeError('offline'));
    };

    // 从 online 直接进入 closed
    const netFromOnline = track(createConnectivity({ fetch: fakeFetch, now: () => clock.now() }));
    netFromOnline.reportUnauthorized();
    expect(netFromOnline.state()).toBe('closed');
    netFromOnline.reportOk();
    netFromOnline.reportFailure('rest');
    expect(netFromOnline.state()).toBe('closed');

    // 从 reconnecting 进入 closed
    const net = track(createConnectivity({ fetch: fakeFetch, now: () => clock.now() }));
    const states: NetState[] = [];
    const onOnline = vi.fn();
    net.subscribe((s) => states.push(s));
    net.onOnline(onOnline);

    net.reportFailure('rest');
    await clock.advance(3000);
    expect(net.state()).toBe('reconnecting');

    let beforeResolved = false;
    void net.whenOnline().then(() => {
      beforeResolved = true;
    });

    net.reportUnauthorized();
    expect(net.state()).toBe('closed');
    expect(states).toEqual(['reconnecting', 'closed']);

    const countAtClose = probeCount;
    let afterResolved = false;
    void net.whenOnline().then(() => {
      afterResolved = true;
    });

    net.reportOk();
    net.reportFailure('stream');
    net.reportUnauthorized();
    setVisibility('hidden');
    setVisibility('visible');
    await clock.advance(60000);

    expect(net.state()).toBe('closed');
    expect(states).toEqual(['reconnecting', 'closed']);
    expect(onOnline).not.toHaveBeenCalled();
    expect(probeCount).toBe(countAtClose);
    expect(beforeResolved).toBe(false);
    expect(afterResolved).toBe(false);
  });

  test('W0405-T5 关闭帧：reportFailure(shutdown) 后 1 秒服务回来不显示 reconnecting', async () => {
    const clock = useFakeTime();
    let up = false;

    const fakeFetch: typeof fetch = () => {
      if (up) {
        return Promise.resolve(okHealthResponse());
      }
      return Promise.reject(new TypeError('restarting'));
    };

    const net = track(createConnectivity({ fetch: fakeFetch, now: () => clock.now() }));
    const states: NetState[] = [];
    const onOnline = vi.fn();
    net.subscribe((s) => states.push(s));
    net.onOnline(onOnline);

    net.reportFailure('shutdown');
    await clock.advance(0);
    expect(net.state()).toBe('online');

    up = true;
    await clock.advance(1000);
    expect(net.state()).toBe('online');
    expect(states).toEqual([]);
    expect(onOnline).toHaveBeenCalledTimes(1);

    await clock.advance(5000);
    expect(net.state()).toBe('online');
    expect(states).toEqual([]);
  });

  test('W0405-T6 可见性：隐藏期间探测间隔 5000ms，变为可见立即探测一次', async () => {
    const clock = useFakeTime();
    const start = clock.now();
    const probeTimes: number[] = [];

    const fakeFetch: typeof fetch = () => {
      probeTimes.push(clock.now() - start);
      return Promise.reject(new TypeError('offline'));
    };

    const net = track(createConnectivity({ fetch: fakeFetch, now: () => clock.now() }));
    setVisibility('hidden');

    net.reportFailure('rest');
    await clock.advance(0);
    expect(probeTimes).toEqual([0]);

    // 隐藏期间按 5000ms 间隔探测
    await clock.advance(4999);
    expect(probeTimes).toEqual([0]);

    await clock.advance(1);
    expect(probeTimes).toEqual([0, 5000]);

    await clock.advance(5000);
    expect(probeTimes).toEqual([0, 5000, 10000]);

    // 仅过 1200ms 时重新可见：立即探测一次，随后恢复 1000ms 间隔
    await clock.advance(1200);
    expect(probeTimes).toEqual([0, 5000, 10000]);

    setVisibility('visible');
    await clock.advance(0);
    expect(probeTimes).toEqual([0, 5000, 10000, 11200]);

    await clock.advance(1000);
    expect(probeTimes).toEqual([0, 5000, 10000, 11200, 12200]);

    // 再次隐藏：间隔放慢回 5000ms
    setVisibility('hidden');
    await clock.advance(4999);
    expect(probeTimes).toEqual([0, 5000, 10000, 11200, 12200]);

    await clock.advance(1);
    expect(probeTimes).toEqual([0, 5000, 10000, 11200, 12200, 17200]);
  });

  test('W0405-T7 bindNet：绑定时同步一次，状态变化时调用 setNet，解绑后不再调用', async () => {
    const clock = useFakeTime();
    const fakeFetch: typeof fetch = () => Promise.reject(new TypeError('offline'));
    const net = track(createConnectivity({ fetch: fakeFetch, now: () => clock.now() }));

    const ui = createUiStore({ width: 1280, storage: memStorage() });
    const spy = vi.fn((next: NetState) => {
      ui.actions.setNet(next);
    });

    const unbind = bindNet(net, { setNet: spy });
    expect(spy).toHaveBeenCalledTimes(1);
    expect(spy).toHaveBeenLastCalledWith('online');
    expect(ui.getState().net).toBe('online');

    net.reportFailure('rest');
    await clock.advance(3000);
    expect(spy).toHaveBeenCalledTimes(2);
    expect(spy).toHaveBeenLastCalledWith('reconnecting');
    expect(ui.getState().net).toBe('reconnecting');

    net.reportOk();
    expect(spy).toHaveBeenCalledTimes(3);
    expect(spy).toHaveBeenLastCalledWith('online');
    expect(ui.getState().net).toBe('online');

    unbind();
    net.reportUnauthorized();
    expect(spy).toHaveBeenCalledTimes(3);
    expect(ui.getState().net).toBe('online');
  });

  test('W0405-T7/订阅回调抛错与dispose：订阅者异常记录 console.error 且不阻断其他订阅者，dispose 后停止一切活动', async () => {
    const clock = useFakeTime();
    let probeCount = 0;
    const fakeFetch: typeof fetch = () => {
      probeCount += 1;
      return Promise.reject(new TypeError('offline'));
    };

    const net = track(createConnectivity({ fetch: fakeFetch, now: () => clock.now() }));
    const received: NetState[] = [];
    expectConsole('error', /\[offline\] subscriber threw/, 1);

    net.subscribe(() => {
      throw new Error('boom');
    });
    net.subscribe((s) => {
      received.push(s);
    });

    net.reportFailure('rest');
    await clock.advance(3000);
    expect(received).toEqual(['reconnecting']);

    const countBeforeDispose = probeCount;
    net.dispose();
    net.reportOk();
    net.reportUnauthorized();
    setVisibility('hidden');
    setVisibility('visible');
    await clock.advance(60000);
    expect(probeCount).toBe(countBeforeDispose);
    expect(received).toEqual(['reconnecting']);
  });
});
