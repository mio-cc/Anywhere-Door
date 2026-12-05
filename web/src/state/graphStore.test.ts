import { readFileSync } from 'node:fs';
import { fileURLToPath, URL } from 'node:url';
import { ESLint, type Linter } from 'eslint';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { fromWire, type Actor, type Diag, type Graph, type Ulid } from '@/lib/protocol';
import type { RestClient } from './deps';
import { fromDoc } from './graphModel';
import { nodesIn } from './graphSelectors';
import { createGraphStore, type GraphChange } from './graphStore';

const U = (s: string): Ulid => s as unknown as Ulid;
function load(name: string): Graph {
  const p = fileURLToPath(new URL(`../../../schema/examples/${name}`, import.meta.url));
  return fromWire<Graph>('Graph', JSON.parse(readFileSync(p, 'utf8')) as unknown);
}
const LOOP = U('01JDNA00000000000000000005');
const SELF = 'inst-self';
const actor = (id: string, instanceId: string): Actor =>
  ({ kind: 'user', id, instanceId }) as unknown as Actor;
const diag = (code: string): Diag => ({ level: 'error', code, msg: code }) as unknown as Diag;
const change = (): Omit<GraphChange, 'seq'> => ({
  source: 'local',
  full: false,
  nodes: new Set(),
  edges: new Set(),
  notes: new Set(),
  scopes: new Set(),
});

function make(get: (...a: unknown[]) => Promise<unknown> = () => Promise.resolve({ items: [] })) {
  const client = { get: vi.fn(get), post: vi.fn(), del: vi.fn() } as unknown as RestClient;
  const h = createGraphStore({
    graphId: U('01JDNG00000000000000000001'),
    branch: 'main',
    client,
    selfInstance: SELF,
    now: () => Date.now(),
  });
  return { ...h, client };
}

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('graphStore', () => {
  it('W0301-T5/commit 后新数组', () => {
    const { store, writer, dispose } = make();
    const g = load('graph_loop.json');
    writer.load(g, { registryHash: 'h', diags: [] });
    const a = nodesIn(store.getState().model!, LOOP);
    expect(nodesIn(store.getState().model!, LOOP)).toBe(a);
    writer.commit(fromDoc(g), change());
    expect(nodesIn(store.getState().model!, LOOP)).not.toBe(a);
    dispose();
  });

  it('W0301-T6 commit 通知', () => {
    const { store, writer, dispose } = make();
    writer.load(load('graph_minimal.json'), { registryHash: 'h', diags: [] });
    const onChange = vi.fn();
    const onDiags = vi.fn();
    store.subscribe((s) => s.change, onChange);
    store.subscribe((s) => s.diags, onDiags);
    const seq0 = store.getState().change.seq;
    const m = store.getState().model!;
    writer.commit(m, change());
    expect(onChange).toHaveBeenCalledTimes(1);
    writer.commit(m, change());
    expect(onChange).toHaveBeenCalledTimes(2);
    expect(store.getState().change.seq).toBe(seq0 + 2);
    expect(onDiags).not.toHaveBeenCalled();
    dispose();
  });

  it('W0301-T7 confirm 单调', () => {
    const { store, writer, dispose } = make();
    writer.confirm(5);
    writer.confirm(3);
    expect(store.getState().serverVersion).toBe(5);
    dispose();
  });

  it('W0301-T8 validate 乱序', () => {
    const { store, ingest, dispose } = make();
    ingest.setDiags(7, [diag('a')]);
    ingest.setDiags(6, [diag('b')]);
    expect(store.getState().diags.version).toBe(7);
    expect(store.getState().diags.items).toEqual([diag('a')]);
    dispose();
  });

  it('W0301-T9 presence', () => {
    vi.useFakeTimers();
    const { store, ingest, dispose } = make();
    const n = U('01JDNB00000000000000000004');
    ingest.setPresence(actor('me', SELF), { editing: [n] });
    expect(store.getState().presence.size).toBe(0);
    ingest.setPresence(actor('bob', 'inst-b'), { editing: [n] });
    ingest.setPresence(actor('amy', 'inst-a'), { editing: [n] });
    expect(store.getState().presence.size).toBe(2);
    ingest.setPresence(actor('amy', 'inst-a'), { editing: [] });
    expect(store.getState().presence.size).toBe(1);
    vi.advanceTimersByTime(50_000);
    expect(store.getState().presence.size).toBe(1);
    vi.advanceTimersByTime(20_000);
    expect(store.getState().presence.size).toBe(0);
    dispose();
  });

  it('W0301-T11 操作历史', async () => {
    let fail = false;
    const { store, ingest, client, dispose } = make((_path, q) => {
      if (fail) return Promise.reject(new Error('x'));
      const cursor = (q as { cursor?: string } | undefined)?.cursor;
      return Promise.resolve(
        cursor === undefined ? { items: [{ id: 1 }], nextCursor: 'c2' } : { items: [{ id: 2 }] },
      );
    });
    await store.actions.loadHistory();
    await store.actions.loadHistory();
    expect(store.getState().history.items).toHaveLength(2);
    ingest.markHistoryStale();
    expect(store.getState().history.stale).toBe(true);
    await store.actions.loadHistory({ refresh: true });
    const calls = (client.get as unknown as ReturnType<typeof vi.fn>).mock.calls;
    expect((calls.at(-1)?.[1] as { cursor?: string }).cursor).toBeUndefined();
    expect(store.getState().history.items).toHaveLength(1);
    expect(store.getState().history.stale).toBe(false);
    fail = true;
    await store.actions.loadHistory({ refresh: true });
    expect(store.getState().history.status).toBe('error');
    dispose();
  });

  it('W0301-T13 ESLint', async () => {
    const mod = (await import('../../eslint.config.js')) as unknown as {
      createConfig(o: { enableTypeChecked: boolean }): Linter.Config[];
    };
    const cwd = fileURLToPath(new URL('../../', import.meta.url));
    const eslint = new ESLint({
      cwd,
      overrideConfigFile: true,
      overrideConfig: mod.createConfig({ enableTypeChecked: false }),
    });
    const lint = async (code: string, filePath: string) =>
      (await eslint.lintText(code, { filePath }))
        .flatMap((r) => r.messages)
        .filter((m) => m.ruleId === 'no-restricted-imports');
    expect(
      await lint(
        "import type { GraphWriter } from '@/state/graphStore';\nexport type X = GraphWriter;\n",
        'src/panels/bad.ts',
      ),
    ).toHaveLength(1);
    expect(
      await lint(
        "import { createGraphStore } from '@/state/graphStore';\nexport const f = createGraphStore;\n",
        'src/panels/bad.ts',
      ),
    ).toHaveLength(1);
    expect(
      await lint(
        "import type { GraphState } from '@/state/graphStore';\nexport type X = GraphState;\n",
        'src/panels/ok.ts',
      ),
    ).toHaveLength(0);
    expect(
      await lint(
        "import { useNavigate } from 'react-router';\nexport const f = useNavigate;\n",
        'src/panels/bad.ts',
      ),
    ).toHaveLength(1);
    // 评审 #10：canvas/core/、lib/protocol/ 各有覆盖块，限制同样要生效（W.03.01 §7）
    for (const file of ['src/canvas/core/bad.ts', 'src/lib/protocol/bad.ts']) {
      expect(
        await lint(
          "import type { GraphWriter } from '@/state/graphStore';\nexport type X = GraphWriter;\n",
          file,
        ),
      ).toHaveLength(1);
      expect(
        await lint(
          "import type { GraphIngest } from '@/state/graphStore';\nexport type X = GraphIngest;\n",
          file,
        ),
      ).toHaveLength(1);
      expect(
        await lint(
          "import { createGraphStore } from '@/state/graphStore';\nexport const f = createGraphStore;\n",
          file,
        ),
      ).toHaveLength(1);
    }
  }, 30_000);
});
