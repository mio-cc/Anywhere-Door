// W.05 §4.3：C.04.02 Assignable 的前端移植（K90），与 schema/examples/assign_vectors.json 逐条一致。
import type { Assign, TypeDef, TypeRef, NodeDef } from '@/lib/protocol';
import { AGGREGATE_OPS } from '@/lib/protocol';
import { t } from '@/lib/i18n';
import type { GraphModel } from '@/state/graphModel';
import type { Scope } from '@/state/types';
import type { CatalogState } from '@/state/catalogStore';

export type AssignCtx = { srcNode?: string; dstContainer?: boolean };

// eslint-disable-next-line hx/no-cjk-literal -- 协议里的类型名（C.04.01），不是界面文案
const ANY = '任意';
type Parsed = { list: TypeRef } | { name: string; major: number; raw: string } | { any: true };

function parse(r: TypeRef): Parsed {
  if (r === ANY) return { any: true };
  const m = /^列表\[(.*)\]$/.exec(r);
  if (m) return { list: m[1] ?? '' };
  const at = r.lastIndexOf('@');
  const ver = at >= 0 ? r.slice(at + 1) : '1';
  return { name: at >= 0 ? r.slice(0, at) : r, major: Number(ver.split('.')[0]), raw: r };
}

// catalog 的键是 TypeItem.ref（名称@主.次）；测试向量用名称@主版本。两种都认，按 def 的 name、major 匹配
const byMajor = new WeakMap<ReadonlyMap<string, TypeDef>, Map<string, TypeDef>>();
function defOf(types: ReadonlyMap<string, TypeDef>, name: string, major: number): TypeDef | undefined {
  let idx = byMajor.get(types);
  if (idx === undefined) {
    idx = new Map();
    for (const d of types.values()) idx.set(`${d.name}@${String(d.major)}`, d);
    byMajor.set(types, idx);
  }
  return idx.get(`${name}@${String(major)}`);
}

function reaches(
  types: ReadonlyMap<string, TypeDef>,
  from: { name: string; major: number },
  to: { name: string; major: number },
): boolean {
  let cur = defOf(types, from.name, from.major);
  for (let i = 0; cur?.extends !== undefined && i < 64; i++) {
    const p = parse(cur.extends);
    if (!('name' in p)) return false;
    if (p.name === to.name && p.major === to.major) return true;
    cur = defOf(types, p.name, p.major);
  }
  return false;
}

const reject = (rule: Assign['rule'], vars: Record<string, string>): Assign => ({
  ok: false,
  rule,
  // assign.* 由 t.ts 按 ASSIGN 表解析（W.10），不在 zh 键的联合类型里
  reason: t(`assign.${rule}` as Parameters<typeof t>[0], vars),
});

export function assignable(
  src: TypeRef,
  dst: TypeRef,
  types: ReadonlyMap<string, TypeDef>,
  ctx: AssignCtx = {},
): Assign {
  const s = parse(src);
  const d = parse(dst);
  const vars = { src, dst };
  if ('any' in d) return { ok: true, rule: 'C0' };
  if ('any' in s) return reject('C1', vars);
  if ('name' in d) {
    const dd = defOf(types, d.name, d.major);
    if (dd?.producer !== undefined && ctx.srcNode !== dd.producer) {
      // eslint-disable-next-line @typescript-eslint/naming-convention -- 文案占位符名照 C.04.02 规则表
      return reject('C2', { ...vars, dst_name: d.name, producer: dd.producer });
    }
  }
  if ('name' in s && 'name' in d) {
    if (s.name === d.name) {
      if (s.major === d.major) return { ok: true, rule: 'C3' };
      const dd = defOf(types, d.name, d.major);
      if (dd?.migrateFrom !== undefined && String(s.major) in dd.migrateFrom) {
        return { ok: true, rule: 'C4', migrate: `${d.name}@${String(s.major)}→${String(d.major)}` };
      }
      return reject('C4', vars);
    }
    if (reaches(types, s, d)) return { ok: true, rule: 'C5' };
    if (reaches(types, d, s)) return reject('C6', vars);
    return reject('C10', vars);
  }
  if ('list' in s && 'name' in d) {
    if (ctx.dstContainer !== true && assignable(s.list, dst, types, { ...ctx, dstContainer: false }).ok) {
      return { ok: true, rule: 'C7', expand: true };
    }
    return reject('C10', vars);
  }
  if ('name' in s && 'list' in d) return reject('C8', vars);
  if ('list' in s && 'list' in d) {
    const r = assignable(s.list, d.list, types, ctx);
    const out: Assign = { ok: r.ok, rule: 'C9' };
    if (r.migrate !== undefined) out.migrate = r.migrate;
    if (r.reason !== undefined) out.reason = r.reason;
    return out;
  }
  return reject('C10', vars);
}

// OpsApi.fits 的纯函数实现（W.05 §4.1，K99）
export function fits(src: TypeRef, dst: TypeRef, types: ReadonlyMap<string, TypeDef>): boolean {
  return assignable(src, dst, types).ok;
}

// ---- C.04.03 推断（W.05 §4.3；缓存按“层 + 节点/连线对象引用”，C.04.03-R2、G.06.02-R6） ----
type Defs = NonNullable<CatalogState['defs']>;
type Vars = Map<string, TypeRef>;
// eslint-disable-next-line hx/no-cjk-literal -- 内置 NodeDef 名（C.03.01），不是界面文案
const PORT_NODE = '子图端口';
const VAR_RE = /\$([A-Z])/g;

function subst(type: TypeRef, vars: Vars): TypeRef | undefined {
  if (!type.includes('$')) return type;
  for (const mm of type.matchAll(VAR_RE)) if (!vars.has(mm[1] ?? '')) return undefined;
  return type.replace(VAR_RE, (_, v: string) => vars.get(v) ?? '');
}
const elemOf = (r: TypeRef | undefined): TypeRef | undefined => {
  if (r === undefined) return undefined;
  const m = /^列表\[(.*)\]$/.exec(r);
  return m ? m[1] : r === ANY ? ANY : undefined;
};
const typeName = (ref: string): string => {
  const at = ref.lastIndexOf('@');
  return at >= 0 ? ref.slice(0, at) : ref;
};

type FieldLike = { name: string; type?: string; fields?: FieldLike[] };
function fieldType(
  types: ReadonlyMap<string, TypeDef>,
  start: TypeRef,
  path: readonly string[],
): TypeRef | undefined {
  const p0 = parse(start);
  if (!('name' in p0)) return undefined;
  let fields = (defOf(types, p0.name, p0.major) as { fields?: FieldLike[] } | undefined)?.fields;
  let cur: FieldLike | undefined;
  for (const seg of path) {
    cur = fields?.find((f) => f.name === seg);
    if (cur === undefined) return undefined;
    fields = cur.fields;
    if (fields === undefined && cur.type !== undefined) {
      const inner = elemOf(cur.type) ?? cur.type;
      const pi = parse(inner);
      if ('name' in pi)
        fields = (defOf(types, pi.name, pi.major) as { fields?: FieldLike[] } | undefined)?.fields;
    }
  }
  const ft = cur?.type;
  if (ft === undefined) return undefined;
  const x = elemOf(ft);
  if (x === undefined) return undefined; // 不是列表：文档未定义，按不确定
  const px = parse(x);
  return 'name' in px && defOf(types, px.name, px.major) !== undefined ? x : ANY;
}

const defMemo = new WeakMap<Defs, Map<string, NodeDef | undefined>>();
function defFor(defs: Defs, ref: string): NodeDef | undefined {
  let memo = defMemo.get(defs);
  if (memo === undefined) defMemo.set(defs, (memo = new Map<string, NodeDef | undefined>()));
  if (memo.has(ref)) return memo.get(ref);
  let found = defs.full.get(ref);
  if (found === undefined) {
    const name = typeName(ref);
    for (const [k, d] of defs.full)
      if (typeName(k) === name || d.name === name) {
        found = d;
        break;
      }
  }
  memo.set(ref, found);
  return found;
}

// 每个 NodeDef 只拆一次：类型变量来源按 | 拆好，端口表展平
type Compiled = {
  vars: readonly { name: string; src: string; alts: readonly string[] }[];
  ports: readonly [string, string][];
};
const compiledOf = new WeakMap<NodeDef, Compiled>();
function compile(def: NodeDef): Compiled {
  let c = compiledOf.get(def);
  if (c === undefined) {
    c = {
      vars: Object.entries(def.typeVars ?? {}).map(([name, src]) => ({
        name,
        src,
        alts: src.split('|').map((s) => s.trim()),
      })),
      ports: [...Object.entries(def.ports.inputs), ...Object.entries(def.ports.outputs)].map(
        ([p, pd]) => [p, pd.type] as [string, string],
      ),
    };
    compiledOf.set(def, c);
  }
  return c;
}

type CacheEntry = {
  nodes: readonly unknown[];
  edges: readonly unknown[];
  outer: string;
  result: ReadonlyMap<string, TypeRef>;
};
const cache = new WeakMap<Defs, Map<string, CacheEntry>>();

function sameRefs(a: readonly unknown[], b: readonly unknown[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
  return true;
}

export type V16 = { node: string; variable: string; suggest?: string };
const diagsOf = new WeakMap<ReadonlyMap<string, TypeRef>, readonly V16[]>();
// 本层推断后仍未确定的变量（V16）；与 inferScope 共用缓存
export function inferDiags(m: GraphModel, scope: Scope, defs: Defs): readonly V16[] {
  return diagsOf.get(inferScope(m, scope, defs)) ?? [];
}

export function inferScope(m: GraphModel, scope: Scope, defs: Defs): ReadonlyMap<string, TypeRef> {
  return inferWith(m, scope, defs, new Map());
}

// outer：容器外部传进来的变量（入口端口节点用），键 = 变量名
function inferWith(m: GraphModel, scope: Scope, defs: Defs, outer: Vars): ReadonlyMap<string, TypeRef> {
  const rec = m.scopes.get(scope);
  if (rec === undefined) return new Map();
  const nodeRefs = rec.nodeIds.map((id) => m.nodes.get(id));
  const edgeRefs = rec.edgeIds.map((id) => m.edges.get(id));
  const outerKey = [...outer].map(([k, v]) => `${k}=${v}`).join(';');
  let byScope = cache.get(defs);
  if (byScope === undefined) cache.set(defs, (byScope = new Map<string, CacheEntry>()));
  const hit = byScope.get(scope);
  if (
    hit !== undefined &&
    hit.outer === outerKey &&
    sameRefs(hit.nodes, nodeRefs) &&
    sameRefs(hit.edges, edgeRefs)
  )
    return hit.result;

  const incoming = new Map<string, string>(); // `${to.node}.${to.port}` → `${from.node}.${from.port}`
  for (const e of edgeRefs)
    if (e !== undefined) incoming.set(`${e.to.node}.${e.to.port}`, `${e.from.node}.${e.from.port}`);

  const vars = new Map<string, Vars>();
  const result = new Map<string, TypeRef>();
  const inner = new Map<string, ReadonlyMap<string, TypeRef>>();
  const upstream = (nodeId: string, port: string): TypeRef | undefined => {
    const src = incoming.get(`${nodeId}.${port}`);
    return src === undefined ? undefined : result.get(src);
  };

  const resolveSrc = (
    node: NonNullable<(typeof nodeRefs)[number]>,
    alts: readonly string[],
    v: Vars,
  ): TypeRef | undefined => {
    for (const alt of alts) {
      const [kind, rest] = [alt.slice(0, alt.indexOf(':')), alt.slice(alt.indexOf(':') + 1)];
      let r: TypeRef | undefined;
      if (kind === 'param') {
        const p = node.params?.[rest];
        r = typeof p === 'string' && p !== '' ? p : undefined;
      } else if (kind === 'input') {
        const [port = '', sub] = rest.split('.');
        const up = upstream(node.id, port);
        r = sub === 'elem' ? elemOf(up) : up;
        // 子图入口：本层没有上游时取容器传进来的类型
        if (r === undefined && typeName(node.type) === PORT_NODE && node.params?.['role'] === 'entry')
          r = outer.get('T');
      } else if (kind === 'body') {
        const sub = inner.get(node.id);
        const sr = m.scopes.get(node.id);
        if (sub !== undefined && sr !== undefined) {
          for (const id of sr.nodeIds) {
            const n = m.nodes.get(id);
            if (
              n !== undefined &&
              typeName(n.type) === PORT_NODE &&
              (n.params?.['role'] ?? 'entry') === rest
            ) {
              r = sub.get(`${id}.out`) ?? sub.get(`${id}.in`);
              break;
            }
          }
        }
      } else if (kind === 'op') {
        const mm = /^(\w+)\((\w)\)$/.exec(rest);
        const opName = mm ? node.params?.[mm[1] ?? ''] : undefined;
        const tpl =
          typeof opName === 'string' ? (AGGREGATE_OPS as Record<string, string>)[opName] : undefined;
        r = tpl === undefined ? undefined : subst(tpl, v);
      } else if (kind === 'field') {
        // C.04.03 §2：顺着上游类型的字段表走点分路径；字段是 列表[X] 取 X，X 不是已注册的命名类型按 任意。
        // 文档没写清楚的情况（上游不是命名类型、没有字段表、路径走不通）按“不确定”返回 undefined。
        const mm = /^(\w+)\((\w+)\)$/.exec(rest);
        const up = mm ? upstream(node.id, mm[1] ?? '') : undefined;
        const path = mm ? node.params?.[mm[2] ?? ''] : undefined;
        if (up !== undefined && typeof path === 'string' && path !== '')
          r = fieldType(defs.types, up, path.split('.'));
      }
      if (r !== undefined) return r;
    }
    return undefined;
  };

  const live = nodeRefs.filter((n): n is NonNullable<typeof n> => n !== undefined);
  for (let round = 0; round <= live.length; round++) {
    let changed = false;
    for (const node of live) {
      const def = defFor(defs, node.type);
      if (def === undefined) continue;
      let v = vars.get(node.id);
      if (v === undefined) vars.set(node.id, (v = new Map<string, TypeRef>()));
      const cd = compile(def);
      for (const { name, alts } of cd.vars) {
        const r = resolveSrc(node, alts, v);
        if (r !== undefined && v.get(name) !== r) {
          v.set(name, r);
          changed = true; // C.04.03-R1：新类型覆盖旧类型，由连线检查报 V06
        }
      }
      if (node.isContainer) {
        const sub = inferWith(m, node.id, defs, v);
        if (inner.get(node.id) !== sub) {
          inner.set(node.id, sub);
          changed = true;
        }
      }
      for (const [port, pt] of cd.ports) {
        const r = subst(pt, v);
        const key = `${node.id}.${port}`;
        if (r !== undefined && result.get(key) !== r) {
          result.set(key, r);
          changed = true;
        }
      }
    }
    if (!changed) break;
  }
  // V16：记下仍未确定的变量（C.04.03 §3 第 6 步）；建议参数取 param:* 来源的参数名
  const v16: V16[] = [];
  for (const node of live) {
    const def = defFor(defs, node.type);
    if (def === undefined) continue;
    const got = vars.get(node.id);
    for (const [name, src] of Object.entries(def.typeVars ?? {})) {
      if (got?.has(name) === true) continue;
      const pm = /(?:^|\|)\s*param:(\w+)/.exec(src);
      v16.push(
        pm?.[1] !== undefined
          ? { node: node.id, variable: name, suggest: pm[1] }
          : { node: node.id, variable: name },
      );
    }
  }
  diagsOf.set(result, v16);
  // 未确定的端口按 任意 显示和检查
  for (const node of live) {
    const def = defFor(defs, node.type);
    if (def === undefined) continue;
    for (const [port, pd] of [...Object.entries(def.ports.inputs), ...Object.entries(def.ports.outputs)]) {
      const key = `${node.id}.${port}`;
      if (!result.has(key))
        result.set(
          key,
          pd.type.includes('$') ? (subst(pd.type.replace(VAR_RE, ANY), new Map()) ?? ANY) : pd.type,
        );
    }
  }
  byScope.set(scope, { nodes: nodeRefs, edges: edgeRefs, outer: outerKey, result });
  return result;
}
