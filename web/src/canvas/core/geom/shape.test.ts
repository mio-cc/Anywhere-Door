import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { describe, expect, it, vi } from 'vitest';
import { LAYOUT, type Graph, type NodeDef, type TypeRef } from '@/lib/protocol';
import { fromDoc, type GraphModel } from '@/state/graphModel';
import { COMPACT_TYPES, L } from './const';
import { computeShape, evalShowIf, promptVars } from './shape';

const root = (p: string): string => fileURLToPath(new URL(`../../../../../${p}`, import.meta.url));
const DEFS = JSON.parse(
  readFileSync(root('schema/examples/builtin_nodedefs_vectors.json'), 'utf8'),
) as (NodeDef & { name: string })[];
const def = (n: string): NodeDef => {
  const d = DEFS.find((x) => x.name === n);
  if (!d) throw new Error(n);
  return d;
};
const defOf = (t: string): NodeDef | null => DEFS.find((x) => x.name === t) ?? null;

type N = {
  id: string;
  type: string;
  params?: Record<string, unknown>;
  ui?: Record<string, unknown>;
  promoted?: string[];
  children?: { nodes: N[]; edges: E[] };
};
type E = { id: string; from: { node: string; port: string }; to: { node: string; port: string } };
function model(nodes: N[], edges: E[] = []): GraphModel {
  const fix = (n: N): unknown => ({
    pos: { x: 0, y: 0 },
    ...n,
    children: n.children ? { nodes: n.children.nodes.map(fix), edges: n.children.edges } : undefined,
  });
  return fromDoc({
    id: 'g',
    branch: 'main',
    version: 1,
    schema_version: '1.0',
    root: { nodes: nodes.map(fix), edges },
  } as unknown as Graph);
}
function shapeOf(
  m: GraphModel,
  id: string,
  o: { types?: ReadonlyMap<string, TypeRef>; foot?: boolean; d?: NodeDef | null } = {},
) {
  const rec = m.nodes.get(id as never);
  if (!rec) throw new Error(id);
  return computeShape({
    rec,
    def: o.d !== undefined ? o.d : defOf(rec.type),
    model: m,
    types: o.types ?? new Map(),
    foot: o.foot ?? false,
    defOf,
  });
}

describe('W0610-T1 常数一致', () => {
  it('L 等于 LAYOUT；COMPACT_TYPES 含 6 个类型', () => {
    const snake = (k: string): string => k.replace(/[A-Z]/g, (c) => `_${c.toLowerCase()}`);
    for (const [k, v] of Object.entries(L))
      expect(v).toBe((LAYOUT as unknown as Record<string, unknown>)[snake(k)]);
    expect(COMPACT_TYPES.size).toBe(6);
  });
});

describe('W0610-T2 测试向量', () => {
  const vecs = JSON.parse(readFileSync(root('schema/examples/layout_vectors.json'), 'utf8')) as {
    name: string;
    def: string;
    node: Partial<N>;
    expect: { w: number; h: number; in: string[]; out: string[]; widgets: string[] };
  }[];
  for (const v of vecs) {
    it(v.name, () => {
      const s = shapeOf(model([{ id: 'n', type: v.def, ...v.node }]), 'n');
      expect(s.w).toBe(v.expect.w);
      expect(s.h).toBe(v.expect.h);
      expect(s.inPorts.map((p) => p.name)).toEqual(v.expect.in);
      expect(s.outPorts.map((p) => p.name)).toEqual(v.expect.out);
      expect(s.widgets.map((w) => w.key)).toEqual(v.expect.widgets);
    });
  }
});

describe('W0610-T3 宽度', () => {
  it('ui.width=700 → 640；资源 → 184；扩展节点 → 236', () => {
    expect(shapeOf(model([{ id: 'a', type: 'Agent', ui: { width: 700 } }]), 'a').w).toBe(640);
    expect(shapeOf(model([{ id: 'r', type: '资源' }]), 'r').w).toBe(184);
    const ext = { ...def('Agent'), name: '扩展X' };
    expect(shapeOf(model([{ id: 'x', type: '扩展X' }]), 'x', { d: ext }).w).toBe(236);
  });
});

describe('W0610-T4 端口顺序', () => {
  it('声明 → 提升 → 变量', () => {
    const d = {
      ...def('资源'),
      ports: { inputs: { a: { type: '任意' } }, outputs: {} },
    } as unknown as NodeDef;
    const m = model([
      { id: 'r', type: '资源', promoted: ['pin'], params: { kind: '提示词', template: '{{x}} {{y}}' } },
    ]);
    const s = shapeOf(m, 'r', { d });
    expect(s.inPorts.map((p) => [p.name, p.promoted, p.variable])).toEqual([
      ['a', false, false],
      ['pin', true, false],
      ['x', false, true],
      ['y', false, true],
    ]);
  });
  it('汇合的动态端口有 2 条连线时 3 个输入', () => {
    const m = model(
      [
        { id: 'a', type: '资源' },
        { id: 'b', type: '资源' },
        { id: 'j', type: '汇合' },
      ],
      [
        { id: 'e1', from: { node: 'a', port: 'ref' }, to: { node: 'j', port: 'in[0]' } },
        { id: 'e2', from: { node: 'b', port: 'ref' }, to: { node: 'j', port: 'in[1]' } },
      ],
    );
    expect(shapeOf(m, 'j').inPorts.map((p) => p.name)).toEqual(['in[0]', 'in[1]', 'in[2]']);
  });
});

describe('W0610-T5 容器端口', () => {
  it('两个入口 → in、in_2；摘要 → 输出含 summary', () => {
    const m = model([
      {
        id: 'c',
        type: '子图引用',
        children: {
          nodes: [
            { id: 'p1', type: '子图端口', params: { role: 'entry' } },
            { id: 'p2', type: '子图端口', params: { role: 'entry' } },
            { id: 'p3', type: '子图端口', params: { role: 'summary' } },
          ],
          edges: [],
        },
      },
    ]);
    const s = shapeOf(m, 'c');
    expect(s.inPorts.map((p) => p.name)).toEqual(['in', 'in_2']);
    expect(s.outPorts.map((p) => p.name)).toContain('summary');
    expect(s.thumb).toBe(true);
  });
});

describe('W0610-T6 推断类型', () => {
  it('portTypes 给出 列表[方案@1] → type 为它、cat=list', () => {
    const m = model([{ id: 'n1', type: 'Agent' }]);
    const s = shapeOf(m, 'n1', { types: new Map([['n1.result', '列表[方案@1]']]) });
    expect(s.outPorts[0]?.type).toBe('列表[方案@1]');
    expect(s.outPorts[0]?.cat).toBe('list');
  });
});

describe('W0610-T7 控件', () => {
  it('5 个常用只取 4；提升的不在；show_if 为假不在；bind 有连线 → boundFrom', () => {
    const ag = shapeOf(model([{ id: 'a', type: 'Agent' }]), 'a');
    expect(ag.widgets.length).toBeLessThanOrEqual(4);
    const p = shapeOf(model([{ id: 'a', type: 'Agent', promoted: ['lifecycle'] }]), 'a');
    expect(p.widgets.map((w) => w.key)).not.toContain('lifecycle');
    const r = shapeOf(model([{ id: 'r', type: '资源', params: { kind: '模型' } }]), 'r');
    expect(r.widgets.map((w) => w.key)).not.toContain('template');
    const m = model(
      [
        { id: 'p', type: '资源' },
        { id: 'a', type: 'Agent' },
      ],
      [{ id: 'e', from: { node: 'p', port: 'ref' }, to: { node: 'a', port: 'prompt' } }],
    );
    expect(shapeOf(m, 'a').widgets.find((w) => w.key === 'instruction')?.boundFrom).toBe('p');
    const five = {
      ...def('汇合'),
      params: Object.fromEntries(
        ['a', 'b', 'c', 'd', 'e'].map((k) => [k, { type: 'string', ui: { group: '常用' } }]),
      ),
    } as unknown as NodeDef;
    expect(shapeOf(model([{ id: 'f', type: '汇合' }]), 'f', { d: five }).widgets.map((w) => w.key)).toEqual([
      'a',
      'b',
      'c',
      'd',
    ]);
  });
});

describe('W0610-T8 show_if', () => {
  it('内联四组表达式（K445）', () => {
    expect(evalShowIf("kind == '提示词'", { kind: '提示词' })).toBe(true);
    expect(evalShowIf("kind == '提示词'", { kind: '模型' })).toBe(false);
    expect(evalShowIf('a && !b', { a: true, b: false })).toBe(true);
    expect(evalShowIf('a && !b', { a: true, b: true })).toBe(false);
    expect(evalShowIf('n == 3', { n: 3 })).toBe(true);
    expect(evalShowIf('n == 3', { n: 4 })).toBe(false);
    expect(evalShowIf('x || y', { x: false, y: true })).toBe(true);
    expect(evalShowIf('x || y', { x: false, y: false })).toBe(false);
  });
  it('不认识的表达式 f(x) → true', () => {
    const w = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    expect(evalShowIf('f(x)', {})).toBe(true);
    w.mockRestore();
  });
});

describe('W0610-T9 sig', () => {
  it('加提升参数 → sig 变；foot → h+26、sig 不变', () => {
    const a = shapeOf(model([{ id: 'a', type: 'Agent' }]), 'a');
    const b = shapeOf(model([{ id: 'a', type: 'Agent', promoted: ['temperature'] }]), 'a');
    expect(b.sig).not.toBe(a.sig);
    const f = shapeOf(model([{ id: 'a', type: 'Agent' }]), 'a', { foot: true });
    expect(f.h).toBe(a.h + 26);
    expect(f.sig).toBe(a.sig);
  });
});

describe('W0610-T16 不读 DOM', () => {
  it('geom 源码里没有 document、window、getBoundingClientRect', () => {
    const dir = fileURLToPath(new URL('.', import.meta.url));
    for (const f of readdirSync(dir).filter((x) => x.endsWith('.ts') && !x.endsWith('.test.ts'))) {
      const src = readFileSync(`${dir}/${f}`, 'utf8');
      expect(src, f).not.toMatch(/\bdocument\b|\bwindow\b|getBoundingClientRect/);
    }
  });
});

describe('W0610-T17 参数展开', () => {
  const vecs = JSON.parse(readFileSync(root('schema/examples/schema_expand_vectors.json'), 'utf8')) as {
    name: string;
    expandable: boolean;
    params: { key: string; param: Record<string, unknown>; group: string; port: string }[];
  }[];
  for (const v of vecs) {
    it(v.name, () => {
      const params = Object.fromEntries(v.params.map((p) => [p.key, { ...p.param, ui: { group: p.group } }]));
      const d = { ...def('工具'), params, ports: { inputs: {}, outputs: {} } } as unknown as NodeDef;
      const s = shapeOf(model([{ id: 't', type: '工具' }]), 't', { d });
      const common = v.params.filter((p) => p.group === '常用').map((p) => p.key);
      expect(s.widgets.map((w) => w.key)).toEqual(common.slice(0, LAYOUT['max_widgets']));
      expect(s.inPorts).toEqual([]);
    });
  }
  it('提示词变量端口去重、按首次出现排序', () => {
    expect(promptVars('{{a}} {{b}} {{a}}', 8)).toEqual(['a', 'b']);
  });
});
