import { afterEach, describe, expect, test, vi } from 'vitest';
import * as proto from '@/lib/protocol';
import { createProtocol } from './assemble';
import { newUlid } from './ulid';

afterEach(() => {
  vi.restoreAllMocks();
});

describe('W.04.02 协议组装', () => {
  test('W0402-T17 协议组装', async () => {
    const calls: string[] = [];
    const fetchFn: typeof fetch = (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      calls.push(url);
      return Promise.resolve(
        new Response(JSON.stringify({ error: { code: 'unauthorized', message: 'x' } }), {
          status: 401,
          headers: { 'Content-Type': 'application/json' },
        }),
      );
    };
    const p = createProtocol({ buildVersion: '0.0.0-test', fetch: fetchFn });
    try {
      await p.client.get('/runs').catch(() => undefined);
      expect(p.net.state()).toBe('closed');

      const states: string[] = [];
      const before = calls.filter((u) => u.includes('/events')).length;
      p.streams.open(
        { kind: 'run', id: newUlid() },
        {
          onEvent: () => undefined,
          onResync: () => undefined,
          onState: (s) => {
            states.push(s);
          },
        },
      );
      await Promise.resolve();
      expect(states).toContain('ended');
      expect(calls.filter((u) => u.includes('/events')).length).toBe(before);
    } finally {
      p.net.dispose();
    }

    const names = [
      'createProtocol',
      'createRestClient',
      'ApiError',
      'NetError',
      'isApiError',
      'isNetError',
      'errorReport',
      'apiPath',
      'newUlid',
      'isUlid',
      'createStreamClient',
      'createConnectivity',
      'bindNet',
    ];
    const exp = proto as Record<string, unknown>;
    expect(names.filter((n) => typeof exp[n] !== 'function')).toEqual([]);
  });
});
