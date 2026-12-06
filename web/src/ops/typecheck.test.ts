import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { describe, expect, test } from 'vitest';
import { fromWire, type Assign, type Graph, type NodeDef, type TypeDef } from '@/lib/protocol';
import { fromDoc } from '@/state/graphModel';
import { assignable, fits, inferDiags, inferScope } from './typecheck';
import type { Ulid } from '@/lib/protocol';
import type { CatalogStoreApi } from '@/state/catalogStore';
import type { RestClient } from '@/state/deps';
import type { GraphStoreApi } from '@/state/graphStore';
import type { UiStoreApi } from '@/state/uiStore';
import { createOpsFactory, opsFor } from './index';

type VType = {
  name: string;
  major: number;
  minor: number;
  extends?: string;
  migrate_from?: string[];
  producer?: string;
};
type Vec = {
  name: string;
  src: string;
  dst: string;
  src_node?: string;
  dst_container?: boolean;
  want: Assign;
};

function load(): { types: Map<string, TypeDef>; vectors: Vec[] } {
  const p = fileURLToPath(new URL('../../../schema/examples/assign_vectors.json', import.meta.url));
  const raw = JSON.parse(readFileSync(p, 'utf8')) as { types: VType[]; vectors: Vec[] };
  const types = new Map<string, TypeDef>();
  for (const x of raw.types) {
    const def = { name: x.name, major: x.major, minor: x.minor } as TypeDef;
    if (x.extends !== undefined) def.extends = x.extends;
    if (x.producer !== undefined) def.producer = x.producer;
    if (x.migrate_from !== undefined)
      def.migrateFrom = Object.fromEntries(x.migrate_from.map((k) => [k, '']));
    types.set(`${x.name}@${String(x.major)}`, def);
  }
  return { types, vectors: raw.vectors };
}

describe('typecheck', () => {
  test('W05-T15/assign 向量全集', () => {
    const { types, vectors } = load();
    expect(vectors.length).toBeGreaterThanOrEqual(40);
    for (const v of vectors) {
      const ctx = {
        ...(v.src_node !== undefined ? { srcNode: v.src_node } : {}),
        ...(v.dst_container === true ? { dstContainer: true } : {}),
      };
      expect(assignable(v.src, v.dst, types, ctx), v.name).toEqual(v.want);
    }
  });

  test('W05-T15/资源 ref 接 context 规则 C2', () => {
    const { types } = load();
    const r = assignable('资源引用@1', '上下文包@1', types, { srcNode: '资源' });
    expect(r).toEqual({ ok: false, rule: 'C2', reason: '上下文包只能来自上下文装配节点' });
  });

  test('W05-T25 portTypes 与 fits', () => {
    const { types, vectors } = load();
    for (const v of vectors) {
      if (v.src_node !== undefined || v.dst_container === true) continue;
      expect(fits(v.src, v.dst, types), v.name).toBe(assignable(v.src, v.dst, types).ok);
    }

    const p = fileURLToPath(new URL('../../../schema/examples/graph_loop.json', import.meta.url));
    const m = fromDoc(fromWire<Graph>('Graph', JSON.parse(readFileSync(p, 'utf8')) as unknown));
    const agent = {
      name: 'Agent',
      typeVars: { T: 'param:output_schema' },
      ports: { inputs: {}, outputs: { out: { type: '$T' } } },
    } as unknown as NodeDef;
    const branch = {
      name: '分支',
      typeVars: { T: 'input:value' },
      ports: { inputs: { value: { type: '$T' } }, outputs: { yes: { type: '$T' }, no: { type: '$T' } } },
    } as unknown as NodeDef;
    const defs = {
      registryHash: 'h',
      summaries: [],
      full: new Map([
        ['Agent', agent],
        ['分支', branch],
      ]),
      types,
    };
    const a = inferScope(m, 'root', defs);
    expect(inferScope(m, 'root', defs)).toBe(a);

    const g = fromDoc({
      ...fromWire<Graph>('Graph', JSON.parse(readFileSync(p, 'utf8')) as unknown),
      root: {
        nodes: [
          { id: 'A', type: 'Agent', pos: { x: 0, y: 0 }, params: { output_schema: '方案@1' } },
          { id: 'B', type: '分支', pos: { x: 0, y: 0 } },
        ],
        edges: [{ id: 'E', from: { node: 'A', port: 'out' }, to: { node: 'B', port: 'value' } }],
      },
    } as unknown as Graph);
    const r = inferScope(g, 'root', defs);
    expect(r.get('A.out')).toBe('方案@1');
    expect(r.get('B.yes')).toBe('方案@1');

    // 工厂接入：portTypes(scope) 与 inferScope 结果相同，同一 model 下两次调用返回同一个 Map
    const store = {
      getState: () => ({ model: g, serverVersion: 1 }),
      subscribe: () => () => undefined,
      actions: {},
    } as unknown as GraphStoreApi;
    const handle = createOpsFactory()({
      graphId: 'G1' as unknown as Ulid,
      branch: 'main',
      store,
      writer: {
        load: () => undefined,
        commit: () => undefined,
        confirm: () => undefined,
        setSync: () => undefined,
        fail: () => undefined,
      },
      client: {
        get: () => Promise.resolve({ items: [] }),
        post: () => Promise.resolve({}),
      } as unknown as RestClient,
      ui: {
        getState: () => ({ net: 'online' }),
        subscribe: () => () => undefined,
        actions: { notify: () => '' },
      } as unknown as UiStoreApi,
      catalog: {
        getState: () => ({ defs }),
        subscribe: () => () => undefined,
        actions: {},
      } as unknown as CatalogStoreApi,
    });
    const api = opsFor(store);
    expect(api).not.toBeNull();
    const pt = api?.portTypes('root');
    expect(pt).toBe(inferScope(g, 'root', defs));
    expect(api?.portTypes('root')).toBe(pt);
    expect(api?.fits('方案@1', '方案@1')).toBe(fits('方案@1', '方案@1', types));
    handle.dispose();
  });

  // 手写 NodeDef：Agent 的 T 取自 param:output_schema，分支的 T 取自输入
  function v16Defs(): Parameters<typeof inferScope>[2] {
    const { types } = load();
    const agent = {
      name: 'Agent',
      typeVars: { T: 'param:output_schema' },
      ports: { inputs: {}, outputs: { out: { type: '$T' } } },
    } as unknown as NodeDef;
    const branch = {
      name: '分支',
      typeVars: { T: 'input:value' },
      ports: { inputs: { value: { type: '$T' } }, outputs: { yes: { type: '$T' }, no: { type: '$T' } } },
    } as unknown as NodeDef;
    return {
      registryHash: 'h',
      summaries: [],
      full: new Map([
        ['Agent', agent],
        ['分支', branch],
      ]),
      types,
    };
  }
  function v16Graph(nodes: unknown[], edges: unknown[]): ReturnType<typeof fromDoc> {
    const p = fileURLToPath(new URL('../../../schema/examples/graph_loop.json', import.meta.url));
    const base = fromWire<Graph>('Graph', JSON.parse(readFileSync(p, 'utf8')) as unknown);
    return fromDoc({ ...base, root: { nodes, edges } } as unknown as Graph);
  }
  const pos = { x: 0, y: 0 };

  test('W05-T15/V16正例 参数没填，T 未确定并建议 output_schema', () => {
    const defs = v16Defs();
    const g = v16Graph(
      [
        { id: 'A', type: 'Agent', pos },
        { id: 'B', type: '分支', pos },
      ],
      [{ id: 'E', from: { node: 'A', port: 'out' }, to: { node: 'B', port: 'value' } }],
    );
    const d = inferDiags(g, 'root', defs);
    expect(d).toContainEqual({ node: 'A', variable: 'T', suggest: 'output_schema' });
    expect(d).toContainEqual({ node: 'B', variable: 'T' });
  });

  test('W05-T15/V16反例 参数填了，没有 V16', () => {
    const defs = v16Defs();
    const g = v16Graph(
      [
        { id: 'A', type: 'Agent', pos, params: { output_schema: '方案@1' } },
        { id: 'B', type: '分支', pos },
      ],
      [{ id: 'E', from: { node: 'A', port: 'out' }, to: { node: 'B', port: 'value' } }],
    );
    expect(inferDiags(g, 'root', defs)).toEqual([]);
  });

  test('W05-T15/500 节点全图推断 10ms 内', () => {
    const defs = v16Defs();
    const nodes: unknown[] = [{ id: 'N0', type: 'Agent', pos, params: { output_schema: '方案@1' } }];
    const edges: unknown[] = [];
    for (let i = 1; i < 500; i++) {
      nodes.push({ id: `N${String(i)}`, type: '分支', pos });
      edges.push({
        id: `E${String(i)}`,
        from: { node: `N${String(i - 1)}`, port: i === 1 ? 'out' : 'yes' },
        to: { node: `N${String(i)}`, port: 'value' },
      });
    }
    // 预热一次（另建 model，避开缓存），再计时
    inferScope(v16Graph(nodes, edges), 'root', defs);
    let g = v16Graph(nodes, edges);
    let r = inferScope(g, 'root', defs);
    let ms = Infinity;
    for (let k = 0; k < 20; k++) {
      g = v16Graph(nodes, edges);
      const t0 = performance.now();
      r = inferScope(g, 'root', defs);
      ms = Math.min(ms, performance.now() - t0);
    }
    console.info(`W05-T15 500 节点推断最短 ${ms.toFixed(2)}ms`);
    expect(r.get('N499.yes')).toBe('方案@1');
    expect(inferDiags(g, 'root', defs)).toEqual([]);
    // K413：10ms 只在 ANYDOOR_PERF=1 时判定（全量并行跑会抢 CPU），平时只记录耗时
    if (process.env.ANYDOOR_PERF === '1') expect(ms).toBeLessThan(10);
  }, 30_000);

  // K410 ②、K417：内置 NodeDef 读 E.03.01 导出的 builtin_nodedefs_vectors.json（前端不解析 YAML）
  test('W05-T15/闭环模板全图推断后没有 V16', () => {
    const p = fileURLToPath(
      new URL('../../../schema/examples/builtin_nodedefs_vectors.json', import.meta.url),
    );
    const raw = JSON.parse(readFileSync(p, 'utf8')) as unknown[];
    const list = raw.map((x) => fromWire<NodeDef>('NodeDef', x));
    const names = list.map((d) => d.name);
    expect(names).toHaveLength(13);
    expect(names).toEqual([...names].sort());
    expect(new Set(names).size).toBe(names.length);

    const { types } = load();
    const defs = {
      registryHash: 'h',
      summaries: [],
      full: new Map(list.map((d) => [d.name, d])),
      types,
    };
    expect(defs.full.get('Agent')?.typeVars).toEqual({ T: 'param:output_schema' });
    expect(defs.full.get('循环')?.typeVars).toEqual({ T: 'input:init' });

    const gp = fileURLToPath(new URL('../../../schema/examples/graph_loop.json', import.meta.url));
    const doc = fromWire<Graph>('Graph', JSON.parse(readFileSync(gp, 'utf8')) as unknown);
    const used = new Set(doc.root.nodes.map((n) => n.type));
    expect(used.size).toBeGreaterThan(0);
    for (const t of used) expect(defs.full.has(t), t).toBe(true);

    const m = fromDoc(doc);
    expect(inferDiags(m, 'root', defs)).toEqual([]);
    const scope = inferScope(m, 'root', defs);
    expect(scope.size).toBeGreaterThan(0);
  });
});
