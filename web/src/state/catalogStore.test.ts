import { describe, expect, it, vi } from 'vitest';
import type { RestClient } from './deps';
import { createCatalogStore, settingOf, type Settings } from './catalogStore';

function make() {
  const get = vi.fn((path: string): Promise<unknown> => {
    if (path === '/nodedefs')
      return Promise.resolve([{ ref: 'agent', package: 'core', def: { kind: 'atomic' } }]);
    if (path === '/types')
      return Promise.resolve([{ ref: 'text@1.0', package: 'core', def: { layer: 'system' } }]);
    return Promise.resolve([]);
  });
  const client = { get, post: vi.fn() } as unknown as RestClient;
  return { store: createCatalogStore({ client }), get };
}

describe('W.03.05 目录 store', () => {
  it('W0305-T16 目录 store：ensureDefs 同一哈希只请求一次，哈希变了重新请求；settingOf 映射路径', async () => {
    const { store, get } = make();
    await Promise.all([store.actions.ensureDefs('h1'), store.actions.ensureDefs('h1')]);
    await store.actions.ensureDefs('h1');
    const count = (p: string) => get.mock.calls.filter((c) => c[0] === p).length;
    expect(count('/nodedefs')).toBe(1);
    expect(count('/types')).toBe(1);
    expect(store.getState().defs?.registryHash).toBe('h1');
    expect(store.getState().defs?.full.has('agent')).toBe(true);
    expect(store.getState().defs?.types.has('text@1.0')).toBe(true);

    await store.actions.ensureDefs('h2');
    expect(count('/nodedefs')).toBe(2);
    expect(count('/types')).toBe(2);
    expect(store.getState().defs?.registryHash).toBe('h2');

    const s: Settings = {
      chat: { entryGraph: 'g1' },
      packages: { 'acme.tools': { max_rounds: 3 } },
    };
    expect(settingOf(s, 'chat.entry_graph', '')).toBe('g1');
    expect(settingOf(s, 'packages.acme.tools', null)).toBeNull();
    expect(settingOf({ packages: { acme: { max_rounds: 3 } } }, 'packages.acme.max_rounds', 0)).toBe(3);
    expect(settingOf(s, 'chat.missing_key', 'dflt')).toBe('dflt');
    expect(settingOf(null, 'chat.entry_graph', 'dflt')).toBe('dflt');
  });
});
