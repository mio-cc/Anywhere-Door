import { describe, expect, it, vi } from 'vitest';
import type { CatalogStoreApi } from './catalogStore';
import type { RestClient } from './deps';
import { createHubStore } from './hubStore';

function make() {
  let t = 0;
  const get = vi.fn(() => Promise.resolve([{ id: 'p1' }]));
  const post = vi.fn((path: string, body?: unknown): Promise<unknown> => {
    if (path === '/connections') {
      const b = body as { type: string; name: string };
      return Promise.resolve({ id: `c-${b.name}`, type: b.type, name: b.name, secretTails: { key: 'abcd' } });
    }
    if (path.startsWith('/packages/')) return Promise.resolve({ registryHash: 'h9' });
    return Promise.resolve({});
  });
  const patch = vi.fn(() => Promise.resolve({ settings: { theme: 'dark' } }));
  const client = { get, post, patch, put: vi.fn(), del: vi.fn(), download: vi.fn() } as unknown as RestClient;
  const ensureDefs = vi.fn(() => Promise.resolve());
  const setSettings = vi.fn();
  const catalog = {
    actions: {
      ensureDefs,
      loadPresets: vi.fn(() => Promise.resolve()),
      loadSkills: vi.fn(() => Promise.resolve()),
      setSettings,
    },
  } as unknown as CatalogStoreApi;
  const hub = createHubStore({ client, catalog, now: () => t });
  return { hub, get, ensureDefs, setSettings, advance: (ms: number) => (t += ms) };
}

describe('W.03.05 hub store', () => {
  it('W0305-HUB 实施卡第 3 条：60 秒内不重复加载；secrets 不进状态和日志；启停包调 ensureDefs；seq 递增；patchSettings 调 setSettings', async () => {
    const { hub, get, ensureDefs, setSettings, advance } = make();
    await hub.actions.load('packages');
    advance(59_000);
    await hub.actions.load('packages');
    expect(get).toHaveBeenCalledTimes(1);
    advance(2_000);
    await hub.actions.load('packages');
    expect(get).toHaveBeenCalledTimes(2);

    const log = vi.spyOn(console, 'log');
    const dbg = vi.spyOn(console, 'debug');
    await hub.actions.createConnection({
      type: 'openai',
      name: 'a',
      values: {},
      secrets: { key: 'SECRET-123' },
    });
    expect(hub.getState().lastCreatedConnection).toEqual({ id: 'c-a', type: 'openai', seq: 1 });
    await hub.actions.createConnection({
      type: 'openai',
      name: 'b',
      values: {},
      secrets: { key: 'SECRET-456' },
    });
    expect(JSON.stringify(hub.getState().connections)).not.toContain('SECRET');
    expect(JSON.stringify(hub.getState().lastCreatedConnection)).not.toContain('SECRET');
    for (const call of [...log.mock.calls, ...dbg.mock.calls])
      expect(JSON.stringify(call)).not.toContain('SECRET');
    expect(hub.getState().lastCreatedConnection).toEqual({ id: 'c-b', type: 'openai', seq: 2 });
    log.mockRestore();
    dbg.mockRestore();

    await hub.actions.setPackageEnabled('p1', true);
    expect(ensureDefs).toHaveBeenCalledWith('h9');
    expect(hub.getState().packages.at).toBe(0);

    await hub.actions.patchSettings({ theme: 'dark' });
    expect(setSettings).toHaveBeenCalledWith({ theme: 'dark' });
  });
});
