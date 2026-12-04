import type { NetState } from '@/state/uiStore';

const HEALTH_PATH = '/api/v1/health';
const PROBE_TIMEOUT_MS = 2000;
const DEFAULT_FAST_MS = 1000;
const DEFAULT_SLOW_MS = 5000;
const DEFAULT_RECONNECTING_AFTER_MS = 3000;
const DEFAULT_DOWN_AFTER_MS = 30000;

export type Connectivity = {
  state(): NetState;
  subscribe(fn: (s: NetState) => void): () => void;
  onOnline(fn: () => void): () => void;
  whenOnline(): Promise<void>;
  reportOk(): void;
  reportFailure(src: 'rest' | 'stream' | 'shutdown'): void;
  reportUnauthorized(): void;
  dispose(): void;
};

function isDocumentHidden(): boolean {
  return typeof document !== 'undefined' && document.visibilityState === 'hidden';
}

function isHealthOk(body: unknown): boolean {
  return typeof body === 'object' && body !== null && 'ok' in body && body.ok === true;
}

function createTimeoutError(): Error {
  if (typeof DOMException !== 'undefined') {
    return new DOMException('Health probe timed out', 'TimeoutError');
  }
  const err = new Error('Health probe timed out');
  err.name = 'TimeoutError';
  return err;
}

export function createConnectivity(o?: {
  fetch?: typeof fetch;
  now?: () => number;
  probeEveryMs?: { fast: number; slow: number };
  reconnectingAfterMs?: number;
  downAfterMs?: number;
}): Connectivity {
  const fetchFn: typeof fetch = o?.fetch ?? ((input, init) => fetch(input, init));
  const now: () => number = o?.now ?? (() => Date.now());
  const fastMs = o?.probeEveryMs?.fast ?? DEFAULT_FAST_MS;
  const slowMs = o?.probeEveryMs?.slow ?? DEFAULT_SLOW_MS;
  const reconnectingAfterMs = o?.reconnectingAfterMs ?? DEFAULT_RECONNECTING_AFTER_MS;
  const downAfterMs = o?.downAfterMs ?? DEFAULT_DOWN_AFTER_MS;

  let state: NetState = 'online';
  let suspect = false;
  let since: number | null = null;
  let probeTimer: ReturnType<typeof setTimeout> | null = null;
  let thresholdTimer: ReturnType<typeof setTimeout> | null = null;
  let probeAbort: AbortController | null = null;
  let probeInFlight = false;
  let lastProbeAt: number | null = null;
  let nextProbeAt: number | null = null;
  let probeGen = 0;
  let disposed = false;

  const subscribers = new Set<(s: NetState) => void>();
  const onlineListeners = new Set<() => void>();
  let waiters: Array<() => void> = [];

  const clearProbeTimer = (): void => {
    if (probeTimer !== null) {
      clearTimeout(probeTimer);
      probeTimer = null;
    }
    nextProbeAt = null;
  };

  const clearThresholdTimer = (): void => {
    if (thresholdTimer !== null) {
      clearTimeout(thresholdTimer);
      thresholdTimer = null;
    }
  };

  const abortInFlightProbe = (): void => {
    probeGen += 1;
    if (probeAbort !== null) {
      const controller = probeAbort;
      probeAbort = null;
      controller.abort();
    }
    probeInFlight = false;
  };

  const stopAllTimersAndProbes = (): void => {
    clearProbeTimer();
    clearThresholdTimer();
    abortInFlightProbe();
  };

  const emitState = (next: NetState): void => {
    for (const fn of [...subscribers]) {
      try {
        fn(next);
      } catch (err) {
        console.error('[offline] subscriber threw:', err);
      }
    }
  };

  const emitOnline = (): void => {
    for (const fn of [...onlineListeners]) {
      try {
        fn();
      } catch (err) {
        console.error('[offline] onOnline listener threw:', err);
      }
    }
  };

  const resolveWaiters = (): void => {
    if (waiters.length === 0) return;
    const pending = waiters;
    waiters = [];
    for (const resolve of pending) {
      resolve();
    }
  };

  const isProbingActive = (): boolean =>
    !disposed && state !== 'closed' && (suspect || state === 'reconnecting' || state === 'down');

  const currentIntervalMs = (): number => (state === 'down' || isDocumentHidden() ? slowMs : fastMs);

  const scheduleProbeAfter = (delayMs: number): void => {
    clearProbeTimer();
    if (!isProbingActive() || probeInFlight) return;
    const clamped = Math.max(0, delayMs);
    nextProbeAt = now() + clamped;
    probeTimer = setTimeout(() => {
      probeTimer = null;
      nextProbeAt = null;
      void runProbe();
    }, clamped);
  };

  const adjustScheduledProbeForSlowdown = (): void => {
    if (!isProbingActive() || probeInFlight || probeTimer === null) return;
    const interval = currentIntervalMs();
    const anchor = lastProbeAt ?? now();
    const targetAt = anchor + interval;
    if (nextProbeAt === null || nextProbeAt < targetAt) {
      scheduleProbeAfter(targetAt - now());
    }
  };

  const scheduleNextThreshold = (): void => {
    clearThresholdTimer();
    if (disposed || state === 'closed' || since === null) return;
    if (state === 'online' && suspect) {
      const delay = Math.max(0, since + reconnectingAfterMs - now());
      thresholdTimer = setTimeout(() => {
        thresholdTimer = null;
        syncThresholds();
      }, delay);
    } else if (state === 'reconnecting') {
      const delay = Math.max(0, since + downAfterMs - now());
      thresholdTimer = setTimeout(() => {
        thresholdTimer = null;
        syncThresholds();
      }, delay);
    }
  };

  const syncThresholds = (): void => {
    if (disposed || state === 'closed' || since === null) return;
    const elapsed = now() - since;
    if (state === 'online' && suspect && elapsed >= reconnectingAfterMs) {
      state = 'reconnecting';
      emitState(state);
    }
    if (state === 'reconnecting' && elapsed >= downAfterMs) {
      state = 'down';
      adjustScheduledProbeForSlowdown();
      emitState(state);
    }
    scheduleNextThreshold();
  };

  const recoverToOnline = (): void => {
    if (disposed || state === 'closed') return;
    const wasReconnectingOrDown = state === 'reconnecting' || state === 'down';
    const wasSuspect = suspect;
    if (!wasReconnectingOrDown && !wasSuspect) return;

    state = 'online';
    suspect = false;
    since = null;
    lastProbeAt = null;
    stopAllTimersAndProbes();

    if (wasReconnectingOrDown) {
      emitState('online');
    }
    emitOnline();
    resolveWaiters();
  };

  const probeOnce = async (controller: AbortController): Promise<boolean> => {
    let rejectTimeout: ((reason: Error) => void) | undefined;
    const timeoutPromise = new Promise<never>((_, reject) => {
      rejectTimeout = reject;
    });
    const timeoutId = setTimeout(() => {
      const err = createTimeoutError();
      controller.abort(err);
      rejectTimeout?.(err);
    }, PROBE_TIMEOUT_MS);

    try {
      const res = await Promise.race([
        fetchFn(HEALTH_PATH, {
          method: 'GET',
          cache: 'no-store',
          signal: controller.signal,
        }),
        timeoutPromise,
      ]);
      if (res.status !== 200) return false;
      const body: unknown = await Promise.race([res.json(), timeoutPromise]);
      return isHealthOk(body);
    } catch {
      return false;
    } finally {
      clearTimeout(timeoutId);
    }
  };

  const runProbe = async (): Promise<void> => {
    if (!isProbingActive()) return;
    syncThresholds();
    if (!isProbingActive()) return;

    clearProbeTimer();
    const gen = ++probeGen;
    const controller = new AbortController();
    probeAbort = controller;
    probeInFlight = true;
    lastProbeAt = now();

    const ok = await probeOnce(controller);
    if (probeGen !== gen || disposed || state === 'closed') {
      return;
    }
    probeAbort = null;
    probeInFlight = false;

    if (ok) {
      recoverToOnline();
      return;
    }

    syncThresholds();
    if (!isProbingActive()) return;
    const interval = currentIntervalMs();
    const remaining = lastProbeAt + interval - now();
    scheduleProbeAfter(remaining > 0 ? remaining : interval);
  };

  const onVisibilityChange = (): void => {
    if (!isProbingActive()) return;
    syncThresholds();
    if (!isProbingActive()) return;
    if (isDocumentHidden()) {
      adjustScheduledProbeForSlowdown();
    } else {
      if (probeInFlight) {
        abortInFlightProbe();
      }
      clearProbeTimer();
      void runProbe();
    }
  };

  let visibilityBound = false;
  const detachVisibility = (): void => {
    if (visibilityBound && typeof document !== 'undefined') {
      document.removeEventListener('visibilitychange', onVisibilityChange);
      visibilityBound = false;
    }
  };

  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', onVisibilityChange);
    visibilityBound = true;
  }

  return {
    state(): NetState {
      return state;
    },

    subscribe(fn: (s: NetState) => void): () => void {
      if (disposed) return () => {};
      subscribers.add(fn);
      return () => {
        subscribers.delete(fn);
      };
    },

    onOnline(fn: () => void): () => void {
      if (disposed) return () => {};
      onlineListeners.add(fn);
      return () => {
        onlineListeners.delete(fn);
      };
    },

    whenOnline(): Promise<void> {
      if (state === 'online') {
        return Promise.resolve();
      }
      if (state === 'closed' || disposed) {
        return new Promise<void>(() => {});
      }
      return new Promise<void>((resolve) => {
        waiters.push(resolve);
      });
    },

    reportOk(): void {
      recoverToOnline();
    },

    reportFailure(): void {
      if (disposed || state === 'closed') return;
      if (state === 'online' && !suspect) {
        suspect = true;
        since = now();
        syncThresholds();
        if (isProbingActive()) {
          void runProbe();
        }
        return;
      }
      syncThresholds();
      if (isProbingActive() && !probeInFlight && probeTimer === null) {
        void runProbe();
      }
    },

    reportUnauthorized(): void {
      if (disposed || state === 'closed') return;
      state = 'closed';
      suspect = false;
      since = null;
      lastProbeAt = null;
      waiters = [];
      stopAllTimersAndProbes();
      detachVisibility();
      emitState('closed');
    },

    dispose(): void {
      if (disposed) return;
      disposed = true;
      stopAllTimersAndProbes();
      detachVisibility();
      subscribers.clear();
      onlineListeners.clear();
      waiters = [];
    },
  };
}

export function bindNet(c: Connectivity, ui: { setNet(n: NetState): void }): () => void {
  ui.setNet(c.state());
  return c.subscribe((next) => {
    ui.setNet(next);
  });
}
