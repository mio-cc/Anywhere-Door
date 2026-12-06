// W.05 §4.3、§6.2：预检 P1–P11（提示性，W-R4）。文案键照 W.10 §4.4.4。
import type { Edge, Ulid } from '@/lib/protocol';
import type { CatalogState } from '@/state/catalogStore';
import type { GraphModel } from '@/state/graphModel';
import type { Scope } from '@/state/types';
import { assignable, inferScope } from './typecheck';
import type { OpDraft, Precheck, PrecheckReason } from './types';

export type CheckCtx = { scope: Scope; readonly: boolean; defs: CatalogState['defs'] };

/* eslint-disable @typescript-eslint/naming-convention -- 键名就是 PrecheckReason 的取值（W.05 §4.1） */
const KEY: Record<Exclude<PrecheckReason, 'incompatible'>, string> = {
  readonly: 'ops.precheck.readonly',
  frozen: 'ops.precheck.frozen',
  param_locked: 'ops.precheck.paramLocked',
  unknown_type: 'ops.precheck.unknownType',
  no_port: 'ops.precheck.noPort',
  direction: 'ops.precheck.direction',
  cross_scope: 'ops.precheck.crossScope',
  cycle: 'ops.precheck.cycle',
  duplicate_edge: 'ops.precheck.duplicateEdge',
  group_invalid: 'ops.precheck.groupInvalid',
  label_length: 'ops.precheck.labelLength',
  too_many_tags: 'ops.precheck.tooManyTags',
};
/* eslint-enable @typescript-eslint/naming-convention */
const OK: Precheck = { ok: true };
const UNCERTAIN: Precheck = { ok: true, uncertain: true };
const no = (reason: Exclude<PrecheckReason, 'incompatible'>, vars?: Record<string, string>): Precheck =>
  vars === undefined
    ? { ok: false, reason, textKey: KEY[reason] }
    : { ok: false, reason, textKey: KEY[reason], vars };

const NODE_KINDS = new Set([
  'remove_nodes',
  'set_param',
  'promote_param',
  'demote_param',
  'set_label',
  'set_tags',
  'move_nodes',
  'set_node_ui',
  'connect',
  'group',
]);

function typeName(ref: string): string {
  const at = ref.lastIndexOf('@');
  return at >= 0 ? ref.slice(0, at) : ref;
}
function defOf(defs: NonNullable<CatalogState['defs']>, ref: string) {
  const hit = defs.full.get(ref);
  if (hit !== undefined) return hit;
  const name = typeName(ref);
  for (const [k, d] of defs.full) if (typeName(k) === name || d.name === name) return d;
  return undefined;
}

// P2：节点或任一上层容器 frozen
function frozenOf(m: GraphModel, id: Ulid): string | undefined {
  let cur = m.nodes.get(id);
  while (cur !== undefined) {
    if (cur.lock === 'frozen') return cur.label ?? cur.type;
    cur = cur.scope === 'root' ? undefined : m.nodes.get(cur.scope);
  }
  return undefined;
}

function targetsOf(op: OpDraft): Ulid[] {
  const p = op.payload as Record<string, unknown>;
  const out: Ulid[] = [];
  const push = (v: unknown): void => {
    if (typeof v === 'string') out.push(v as Ulid);
  };
  push(p['node']);
  for (const k of ['ids', 'node_ids']) if (Array.isArray(p[k])) (p[k] as unknown[]).forEach(push);
  if (Array.isArray(p['moves'])) for (const mv of p['moves'] as { id: unknown }[]) push(mv.id);
  if (op.kind === 'connect') {
    const e = p['edge'] as Edge | undefined;
    if (e !== undefined) {
      push(e.from.node);
      push(e.to.node);
    }
  }
  if (op.kind === 'add_node' && typeof p['scope'] === 'string' && p['scope'] !== 'root') push(p['scope']);
  return out;
}

// P7：加上 from→to 后本层是否成环（从 to 出发能否走到 from）
function makesCycle(m: GraphModel, scope: Scope, from: Ulid, to: Ulid): boolean {
  if (from === to) return true;
  const next = new Map<Ulid, Ulid[]>();
  for (const id of m.scopes.get(scope)?.edgeIds ?? []) {
    const e = m.edges.get(id);
    if (e === undefined) continue;
    const arr = next.get(e.from.node) ?? [];
    arr.push(e.to.node);
    next.set(e.from.node, arr);
  }
  const seen = new Set<Ulid>();
  const stack = [to];
  while (stack.length > 0) {
    const n = stack.pop() as Ulid;
    if (n === from) return true;
    if (seen.has(n)) continue;
    seen.add(n);
    stack.push(...(next.get(n) ?? []));
  }
  return false;
}

function checkConnect(m: GraphModel, e: Edge, ctx: CheckCtx): Precheck {
  const a = m.nodes.get(e.from.node);
  const b = m.nodes.get(e.to.node);
  if (a === undefined || b === undefined) return no('no_port');
  if (a.scope !== b.scope || a.scope !== ctx.scope) return no('cross_scope');
  const defs = ctx.defs;
  if (defs === null) return UNCERTAIN;
  const da = defOf(defs, a.type);
  const db = defOf(defs, b.type);
  if (da === undefined || db === undefined) return UNCERTAIN;
  const base = (p: string): string => p.replace(/\[\d+\]$/, '');
  const srcOut = da.ports.outputs[base(e.from.port)];
  const dstIn = db.ports.inputs[base(e.to.port)];
  if (srcOut === undefined || dstIn === undefined) {
    // V05：方向反了也算这里
    if (da.ports.inputs[base(e.from.port)] !== undefined || db.ports.outputs[base(e.to.port)] !== undefined)
      return no('direction');
    return no('no_port');
  }
  const types = inferScope(m, ctx.scope, defs);
  const st = types.get(`${a.id}.${base(e.from.port)}`) ?? srcOut.type;
  const dt = types.get(`${b.id}.${base(e.to.port)}`) ?? dstIn.type;
  const r = assignable(st, dt, defs.types, { srcNode: typeName(a.type), dstContainer: b.isContainer });
  if (!r.ok) {
    const vars: Record<string, string> = { src: st, dst: dt };
    return { ok: false, reason: 'incompatible', textKey: `assign.${r.rule}`, vars };
  }
  if (makesCycle(m, ctx.scope, a.id, b.id)) return no('cycle');
  let replaces: Ulid | undefined;
  for (const id of m.scopes.get(ctx.scope)?.edgeIds ?? []) {
    const x = m.edges.get(id);
    if (x === undefined || x.to.node !== e.to.node || x.to.port !== e.to.port) continue;
    if (x.from.node === e.from.node && x.from.port === e.from.port) return no('duplicate_edge');
    if (dstIn.multi !== true) replaces = x.id;
  }
  const out: Precheck = { ok: true, assign: r };
  if (replaces !== undefined) out.replaces = replaces;
  return out;
}

export function precheck(m: GraphModel, op: OpDraft, ctx: CheckCtx): Precheck {
  // P1
  if (ctx.readonly) return no('readonly');
  const p = op.payload as Record<string, unknown>;
  // P2（set_lock 例外）
  if (op.kind !== 'set_lock' && (NODE_KINDS.has(op.kind) || op.kind === 'add_node')) {
    for (const id of targetsOf(op)) {
      const label = frozenOf(m, id);
      if (label !== undefined) return no('frozen', { label });
    }
  }
  switch (op.kind) {
    case 'set_param':
    case 'promote_param': {
      // P3
      const n = m.nodes.get(p['node'] as Ulid);
      if (n === undefined) return OK;
      if (ctx.defs === null) return UNCERTAIN;
      const d = defOf(ctx.defs, n.type);
      if (d === undefined) return UNCERTAIN;
      const lock = d.params[p['key'] as string]?.lock;
      return lock === 'def' || lock === 'kernel' ? no('param_locked') : OK;
    }
    case 'add_node': {
      // P4
      const type = (p['node'] as { type: string }).type;
      if (ctx.defs === null) return UNCERTAIN;
      return defOf(ctx.defs, type) === undefined ? no('unknown_type', { type }) : OK;
    }
    case 'connect':
      return checkConnect(m, p['edge'] as Edge, ctx);
    case 'group': {
      // P10
      const ids = (p['node_ids'] as Ulid[] | undefined) ?? [];
      const scopes = new Set(ids.map((id) => m.nodes.get(id)?.scope));
      return ids.length >= 2 && scopes.size === 1 && !scopes.has(undefined) ? OK : no('group_invalid');
    }
    case 'set_label': {
      // P11
      const to = p['to'] ?? p['label'];
      // eslint-disable-next-line @typescript-eslint/no-misused-spread -- 按码点计“字”（P11），与服务端一致
      const len = typeof to === 'string' ? [...to].length : 0;
      return len >= 1 && len <= 80 ? OK : no('label_length');
    }
    case 'set_tags': {
      const to = p['to'] ?? p['tags'];
      return Array.isArray(to) && to.length > 16 ? no('too_many_tags') : OK;
    }
    default:
      return OK;
  }
}
