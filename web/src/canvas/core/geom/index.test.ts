import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import type { Graph, NodeDef, TypeRef, Ulid } from '@/lib/protocol';
import { fromDoc, type GraphModel } from '@/state/graphModel';
import type { EngineCtx, Pt } from '../types';
import { createGeom } from './index';

const DEFS = JSON.parse(
  readFileSync(
    fileURLToPath(new URL('../../../../../schema/examples/builtin_nodedefs_vectors.json', import.meta.url)),
    'utf8',
  ),
) as (NodeDef & { name: string })[];

function model(
  nodes: { id: string; type: string; pos?: Pt; label?: string }[],
  edges: { id: string; from: { node: string; port: string }; to: { node: string; port: string } }[] = [],
): GraphModel {
  return fromDoc({
    id: 'g',
    branch: 'main',
    version: 1,
    schema_version: '1.0',
    root: { nodes: nodes.map((n) => ({ pos: { x: 0, y: 0 }, ...n })), edges },
  } as unknown as Graph);
}

function fakeCtx(m: GraphModel, types: { v: ReadonlyMap<string, TypeRef> }) {
  const state = {
    defs: { registryHash: 'h', summaries: [], full: new Map(DEFS.map((d) => [d.name, d])), types: new Map() },
    libSigs: new Map(),
  };
  const live = new Map<Ulid, Pt>();
  const ctx = {
    deps: {
      catalog: {
        getState: () => state,
        subscribe: () => () => undefined,
        actions: { ensureLibSig: () => Promise.resolve() },
      },
    },
    doc: () => ({ stores: {}, ops: { portTypes: () => types.v } }),
    model: () => m,
    scope: () => 'root',
    live,
  } as unknown as EngineCtx;
  return { ctx, live };
}

describe('W0610-T6 推断类型', () => {
  it('portTypes 换成新 Map 引用 → 重算', () => {
    const m = model([{ id: 'n1', type: 'Agent' }]);
    const types = { v: new Map<string, TypeRef>() as ReadonlyMap<string, TypeRef> };
    const g = createGeom(fakeCtx(m, types).ctx);
    const a = g.shape('n1' as Ulid);
    expect(g.shape('n1' as Ulid)).toBe(a);
    types.v = new Map([['n1.result', '列表[方案@1]']]);
    const b = g.shape('n1' as Ulid);
    expect(b).not.toBe(a);
    expect(b.outPorts[0]?.cat).toBe('list');
  });
});

describe('W0610-T9 sig', () => {
  it('同一个 NodeRec → 同一个 shape 引用；setFoot → h 加 26、sig 不变', () => {
    const m = model([{ id: 'a', type: 'Agent' }]);
    const g = createGeom(fakeCtx(m, { v: new Map() }).ctx);
    const s = g.shape('a' as Ulid);
    expect(g.shape('a' as Ulid)).toBe(s);
    const p = g.portPos({ node: 'a' as Ulid, port: 'model' }, 'in');
    g.setFoot('a' as Ulid, true);
    const f = g.shape('a' as Ulid);
    expect(f.h).toBe(s.h + 26);
    expect(f.sig).toBe(s.sig);
    expect(g.portPos({ node: 'a' as Ulid, port: 'model' }, 'in')).toEqual(p);
  });
});

describe('W0610-T9 只改显示名', () => {
  it('只改显示名 → 同一个 shape 引用', () => {
    const m1 = model([{ id: 'a', type: 'Agent', label: 'x' }]);
    const m2 = model([{ id: 'a', type: 'Agent', label: 'y' }]);
    const holder = { m: m1 };
    const { ctx } = fakeCtx(m1, { v: new Map() });
    Object.assign(ctx, { model: () => holder.m });
    const g = createGeom(ctx);
    const s = g.shape('a' as Ulid);
    holder.m = m2;
    expect(m2.nodes.get('a' as Ulid)).not.toBe(m1.nodes.get('a' as Ulid));
    expect(g.shape('a' as Ulid)).toBe(s);
  });
});

describe('W0610-T12 拖动中', () => {
  it('ctx.live 有 a 的位置 → pos、portPos、edgePath 用它', () => {
    const m = model(
      [
        { id: 'a', type: 'Agent' },
        { id: 'b', type: 'Agent', pos: { x: 600, y: 0 } },
      ],
      [{ id: 'e', from: { node: 'a', port: 'result' }, to: { node: 'b', port: 'context' } }],
    );
    const { ctx, live } = fakeCtx(m, { v: new Map() });
    const g = createGeom(ctx);
    const before = g.edgePath('e' as Ulid);
    live.set('a' as Ulid, { x: 100, y: 40 });
    expect(g.pos('a' as Ulid)).toEqual({ x: 100, y: 40 });
    expect(g.portPos({ node: 'a' as Ulid, port: 'result' }, 'out').x).toBe(100 + 236);
    expect(g.edgePath('e' as Ulid)?.d).not.toBe(before?.d);
    expect(g.snap(37.4, true)).toBe(40);
    expect(g.snap(37.4, false)).toBe(37);
  });
});

describe('W0610-T15 forModel', () => {
  it('ghostGraph 里的 tmp:1 节点 → 形状和端口位置正确；不读 ctx.live', () => {
    const m = model([{ id: 'a', type: 'Agent' }]);
    const { ctx, live } = fakeCtx(m, { v: new Map() });
    const g = createGeom(ctx);
    const ghost = model([
      { id: 'a', type: 'Agent' },
      { id: 'tmp:1', type: '资源', pos: { x: 300, y: 100 } },
    ]);
    live.set('tmp:1' as Ulid, { x: 999, y: 999 });
    const v = g.forModel(ghost);
    expect(v.shape('tmp:1' as Ulid).w).toBe(184);
    expect(v.pos('tmp:1' as Ulid)).toEqual({ x: 300, y: 100 });
    expect(v.portPos({ node: 'tmp:1' as Ulid, port: 'ref' }, 'out').x).toBe(300 + 184);
    expect(g.forModel(ghost)).toBe(v);
  });
});
