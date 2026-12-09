import { describe, expect, it, vi } from 'vitest';
import type { Ulid } from '@/lib/protocol';
import { createCatalogStore } from './catalogStore';
import type { OpsHandle, RestClient, StateDeps, StreamClient, StreamSpec } from './deps';
import { createSessionStore } from './sessionStore';
import type { UiStoreApi } from './uiStore';
import { createWorkspaceManager } from './workspace';
import type * as RunStore from './runStore';

const setGraphSpy = vi.fn();
vi.mock('./runStore', async (orig) => {
  const m = await orig<typeof RunStore>();
  return {
    ...m,
    createRunStore: (o: Parameters<typeof m.createRunStore>[0]) => {
      const r = m.createRunStore(o);
      const setGraph = r.control.setGraph.bind(r.control);
      r.control.setGraph = (g, b) => {
        setGraphSpy(o.sessionId, g, b);
        setGraph(g, b);
      };
      return r;
    },
  };
});

const U = (s: string): Ulid => s as unknown as Ulid;
const sid = (i: number) => U(`01JDSES000000000000000000${String(i)}`);
const GA = U('01JDNG0000000000000000000A');
const GB = U('01JDNG0000000000000000000B');

type Handlers = { onResync?: () => void; onOpen?: (info: { reconnected: boolean }) => void };
type Opened = { spec: StreamSpec; close: ReturnType<typeof vi.fn>; seq: number; h?: Handlers };
function make() {
  const get = vi.fn((path: string): Promise<unknown> => {
    const m = /^\/sessions\/([^/]+)$/.exec(path);
    if (m) return Promise.resolve({ id: m[1], title: 't', activeGraphId: GA, createdAt: '', updatedAt: '' });
    if (path.endsWith('/messages')) return Promise.resolve({ items: [] });
    if (/^\/graphs\/[^/]+$/.test(path))
      return Promise.resolve({
        graph: { id: path.slice(8), nodes: [], edges: [], notes: [] },
        registryHash: 'h',
        diags: [],
      });
    if (path === '/runs') return Promise.resolve({ items: [] });
    return Promise.resolve([]);
  });
  const patch = vi.fn(() => Promise.resolve({}));
  const client = {
    get,
    patch,
    post: vi.fn(() => Promise.resolve({})),
    put: vi.fn(),
    del: vi.fn(),
    getText: vi.fn(),
    download: vi.fn(),
  } as unknown as RestClient;
  const opened: Opened[] = [];
  const open = vi.fn((spec: StreamSpec, handlers?: Handlers) => {
    const h: Opened = { spec, close: vi.fn(), seq: 57, ...(handlers ? { h: handlers } : {}) };
    opened.push(h);
    return { close: h.close, lastSeq: () => h.seq };
  });
  const streams = { open } as unknown as StreamClient;
  const opsMade: { graphId: Ulid; h: { [K in keyof OpsHandle]: ReturnType<typeof vi.fn> } }[] = [];
  const ops: StateDeps['ops'] = (ctx) => {
    const h = {
      ingestRemote: vi.fn(),
      onStreamOpen: vi.fn(),
      reload: vi.fn(() => Promise.resolve()),
      flush: vi.fn(() => Promise.resolve()),
      dispose: vi.fn(),
    };
    opsMade.push({ graphId: ctx.graphId, h });
    return h;
  };
  const dropSelection = vi.fn();
  const ui = {
    getState: () => ({ net: 'online' }),
    subscribe: () => () => undefined,
    actions: { dropSelection },
  } as unknown as UiStoreApi;
  const session = createSessionStore({ client, ui });
  const catalog = createCatalogStore({ client });
  const mgr = createWorkspaceManager(
    { client, streams, ops },
    { ui, session: session.store, sessionIngest: session.ingest, catalog },
  );
  const live = () => opened.filter((o) => o.close.mock.calls.length === 0);
  return { mgr, opened, live, opsMade, patch, session, dropSelection, open, get };
}
const flushAll = async () => {
  for (let i = 0; i < 20; i += 1) await Promise.resolve();
};

describe('W.03.05 会话工作区', () => {
  it('W0305-T9 五个上限：依次 activate 6 个会话 → 第 1 个被释放', async () => {
    const t = make();
    const first = await t.mgr.activate(sid(1));
    const onDispose = vi.fn();
    first.onDispose(onDispose);
    expect(t.session.store.getState().conversations.has(sid(1))).toBe(true);
    for (let i = 2; i <= 6; i += 1) await t.mgr.activate(sid(i));
    expect(t.mgr.get(sid(1))).toBeUndefined();
    expect(t.mgr.get(sid(2))).toBeDefined();
    expect(onDispose).toHaveBeenCalledTimes(1);
    expect(t.opsMade[0]?.h.dispose).toHaveBeenCalled();
    expect(t.session.store.getState().conversations.has(sid(1))).toBe(false);
    expect(t.dropSelection).not.toHaveBeenCalled(); // ui 选中保留
  });

  it('W0305-T10 只有当前连流：切换后旧工作区句柄都 close；新工作区 ≤ 3', async () => {
    const t = make();
    await t.mgr.activate(sid(1));
    const old = [...t.opened];
    expect(old.length).toBeGreaterThan(0);
    await t.mgr.activate(sid(2));
    for (const o of old) expect(o.close).toHaveBeenCalled();
    expect(t.live().length).toBeLessThanOrEqual(3);
    expect(t.live().every((o) => o.spec.kind !== 'session' || o.spec.id === sid(2))).toBe(true);
  });

  it('W0305-T11 续传位置：停用时记下 lastSeq=57 → 再启用以 since=57 打开', async () => {
    const t = make();
    await t.mgr.activate(sid(1));
    await t.mgr.activate(sid(2));
    await t.mgr.activate(sid(1));
    const sessOpens = t.opened.filter((o) => o.spec.kind === 'session' && o.spec.id === sid(1));
    expect(sessOpens).toHaveLength(2);
    expect(sessOpens[0]?.spec).not.toHaveProperty('since');
    expect(sessOpens[1]?.spec).toMatchObject({ since: 57 });
  });

  it('W0305-T12 切换不等网络：内存里的工作区 activate 在流打开前就通知订阅者', async () => {
    const t = make();
    await t.mgr.activate(sid(1));
    await t.mgr.activate(sid(2));
    const seen: (Ulid | null)[] = [];
    t.mgr.subscribe((ws) => seen.push(ws?.sessionId ?? null));
    const slow = t.open as unknown as ReturnType<typeof vi.fn>;
    const orig = slow.getMockImplementation() as ((spec: StreamSpec, h: unknown) => unknown) | undefined;
    let streamOpenedAt = 0;
    slow.mockImplementation((spec: StreamSpec, h: unknown) => {
      setTimeout(() => (streamOpenedAt = performance.now()), 2000); // 假流 2 秒后才连上
      return orig?.(spec, h);
    });
    const t0 = performance.now();
    const p = t.mgr.activate(sid(1));
    expect(seen).toEqual([sid(1)]); // 同步通知，未等流
    await p;
    expect(performance.now() - t0).toBeLessThanOrEqual(50);
    expect(streamOpenedAt).toBe(0);
  });

  it('W0305-T13 换图：A 的 store dispose、图协同流关闭、PATCH active_graph_id、run 收到 setGraph(B)', async () => {
    const t = make();
    const ws = await t.mgr.activate(sid(1));
    const graphA = t.opened.find((o) => o.spec.kind === 'graph' && o.spec.id === GA);
    const opsA = t.opsMade.find((o) => o.graphId === GA);
    expect(graphA && opsA).toBeTruthy();
    setGraphSpy.mockClear();
    await ws.setLocation({ graphId: GB, scope: 'root' });
    expect(opsA?.h.flush).toHaveBeenCalled();
    expect(opsA?.h.dispose).toHaveBeenCalled();
    expect(graphA?.close).toHaveBeenCalled();
    expect(t.patch).toHaveBeenCalledWith(`/sessions/${sid(1)}`, { activeGraphId: GB });
    expect(setGraphSpy).toHaveBeenCalledWith(sid(1), GB, 'main');
    expect(ws.canvas()?.graph.getState().graphId).toBe(GB);
    expect(t.live().some((o) => o.spec.kind === 'graph' && o.spec.id === GB)).toBe(true);
  });
});

describe('W.03.07 工作区元数据刷新', () => {
  it('W0307-T5 重连与重新启用', async () => {
    const t = make();
    const metaGets = () => t.get.mock.calls.filter((a) => a[0] === `/sessions/${sid(1)}`).length;
    const resync = vi.spyOn(t.session.ingest, 'resyncConversation');
    const inval = vi.spyOn(t.session.ingest, 'invalidateSessionMetadata');
    await t.mgr.activate(sid(1));
    await flushAll();
    expect(metaGets()).toBe(1); // enable 与 activate 复用同一个 GET
    const stream = t.live().find((o) => o.spec.kind === 'session' && o.spec.id === sid(1));
    stream?.h?.onResync?.();
    await flushAll();
    expect(metaGets()).toBe(2);
    expect(resync).toHaveBeenLastCalledWith(sid(1), true); // 仍做消息恢复
    expect(inval.mock.invocationCallOrder[0]).toBeLessThan(resync.mock.invocationCallOrder[0] ?? 0);
    stream?.h?.onOpen?.({ reconnected: true });
    await flushAll();
    expect(metaGets()).toBe(3);
    expect(resync).toHaveBeenLastCalledWith(sid(1), false);
    expect(inval.mock.invocationCallOrder[1]).toBeLessThan(resync.mock.invocationCallOrder[1] ?? 0);
    stream?.h?.onOpen?.({ reconnected: false });
    await flushAll();
    expect(metaGets()).toBe(3);
    expect(resync).toHaveBeenCalledTimes(2);
    await t.mgr.activate(sid(2));
    await t.mgr.activate(sid(1)); // 重新启用
    await flushAll();
    expect(metaGets()).toBe(4);
  });
});
