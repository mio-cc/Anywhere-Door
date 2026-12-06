// W.05 §4.3、§6.3：在 GraphModel 上应用一条 Op（结构共享，不修改输入）。效果照 C.05.02。
import type { Edge, Node, Note, Op, OpKind, Subgraph, Ulid } from '@/lib/protocol';
import type { EdgeRec, GraphModel, NodeRec, NoteRec, ScopeRec } from '@/state/graphModel';
import type { Scope } from '@/state/types';

export type Touched = { nodes: Set<Ulid>; edges: Set<Ulid>; notes: Set<Ulid>; scopes: Set<Scope> };
export class ApplyError extends Error {
  constructor(
    readonly code: 'missing' | 'exists' | 'unsupported',
    msg: string,
  ) {
    super(msg);
    this.name = 'ApplyError';
  }
}
// applyOp 不读目录；调用方按 NodeDef 提供（缺省：输入端口按非多连处理，不删默认值）
export type ApplyOpts = {
  isMulti?: (node: NodeRec, port: string) => boolean;
  defaultOf?: (node: NodeRec, key: string) => unknown;
};

const OPTIMISTIC: ReadonlySet<OpKind> = new Set<OpKind>([
  'add_node',
  'remove_nodes',
  'connect',
  'disconnect',
  'set_param',
  'promote_param',
  'demote_param',
  'set_label',
  'set_tags',
  'set_lock',
  'move_nodes',
  'set_node_ui',
  'add_note',
  'update_note',
  'remove_notes',
  'set_graph_title',
  'set_graph_meta',
]);
export function isOptimistic(kind: OpKind): boolean {
  return OPTIMISTIC.has(kind);
}

// 可写的工作副本：只在第一次改某张表时复制它
class Draft {
  nodes: Map<Ulid, NodeRec> | null = null;
  edges: Map<Ulid, EdgeRec> | null = null;
  notes: Map<Ulid, NoteRec> | null = null;
  scopes: Map<Scope, ScopeRec> | null = null;
  head: GraphModel['head'];
  touched: Touched = { nodes: new Set(), edges: new Set(), notes: new Set(), scopes: new Set() };
  constructor(readonly m: GraphModel) {
    this.head = m.head;
  }
  N(): Map<Ulid, NodeRec> {
    return (this.nodes ??= new Map(this.m.nodes));
  }
  E(): Map<Ulid, EdgeRec> {
    return (this.edges ??= new Map(this.m.edges));
  }
  T(): Map<Ulid, NoteRec> {
    return (this.notes ??= new Map(this.m.notes));
  }
  S(): Map<Scope, ScopeRec> {
    return (this.scopes ??= new Map(this.m.scopes));
  }
  node(id: Ulid): NodeRec | undefined {
    return (this.nodes ?? this.m.nodes).get(id);
  }
  edge(id: Ulid): EdgeRec | undefined {
    return (this.edges ?? this.m.edges).get(id);
  }
  note(id: Ulid): NoteRec | undefined {
    return (this.notes ?? this.m.notes).get(id);
  }
  scope(s: Scope): ScopeRec | undefined {
    return (this.scopes ?? this.m.scopes).get(s);
  }
  must(id: Ulid): NodeRec {
    const n = this.node(id);
    if (n === undefined) throw new ApplyError('missing', `node ${id}`);
    return n;
  }
  editScope(s: Scope, f: (r: ScopeRec) => ScopeRec): void {
    const r = this.scope(s);
    if (r === undefined) throw new ApplyError('missing', `scope ${s}`);
    this.S().set(s, f(r));
    this.touched.scopes.add(s);
  }
  setNode(id: Ulid, f: (n: NodeRec) => NodeRec): void {
    this.N().set(id, f(this.must(id)));
    this.touched.nodes.add(id);
  }
  build(): GraphModel {
    return {
      ...this.m,
      head: this.head,
      nodes: this.nodes ?? this.m.nodes,
      edges: this.edges ?? this.m.edges,
      notes: this.notes ?? this.m.notes,
      scopes: this.scopes ?? this.m.scopes,
    };
  }
}

function insertSub(d: Draft, sg: Subgraph, scope: Scope): void {
  for (const n of sg.nodes) insertNode(d, n, scope);
  for (const e of sg.edges) insertEdge(d, e, scope);
  for (const t of sg.notes ?? []) insertNote(d, t, scope);
}
function insertNode(d: Draft, n: Node, scope: Scope): void {
  if (d.node(n.id) !== undefined) throw new ApplyError('exists', `node ${n.id}`);
  const { children, ...rest } = n;
  d.N().set(n.id, { ...rest, scope, isContainer: children !== undefined });
  d.touched.nodes.add(n.id);
  d.editScope(scope, (r) => ({ ...r, nodeIds: [...r.nodeIds, n.id] }));
  if (children !== undefined) {
    const parent = d.scope(scope);
    d.S().set(n.id, {
      parent: scope,
      depth: (parent?.depth ?? 0) + 1,
      nodeIds: [],
      edgeIds: [],
      noteIds: [],
    });
    insertSub(d, children, n.id);
  }
}
function insertEdge(d: Draft, e: Edge, scope: Scope): void {
  if (d.edge(e.id) !== undefined) throw new ApplyError('exists', `edge ${e.id}`);
  d.E().set(e.id, { ...e, scope });
  d.touched.edges.add(e.id);
  d.editScope(scope, (r) => ({ ...r, edgeIds: [...r.edgeIds, e.id] }));
}
function insertNote(d: Draft, t: Note, scope: Scope): void {
  if (d.note(t.id) !== undefined) throw new ApplyError('exists', `note ${t.id}`);
  d.T().set(t.id, { ...t, scope });
  d.touched.notes.add(t.id);
  d.editScope(scope, (r) => ({ ...r, noteIds: [...r.noteIds, t.id] }));
}
function dropEdges(d: Draft, ids: readonly Ulid[]): void {
  const byScope = new Map<Scope, Set<Ulid>>();
  for (const id of ids) {
    const e = d.edge(id);
    if (e === undefined) continue;
    d.E().delete(id);
    d.touched.edges.add(id);
    const s = byScope.get(e.scope) ?? new Set<Ulid>();
    s.add(id);
    byScope.set(e.scope, s);
  }
  for (const [s, gone] of byScope)
    d.editScope(s, (r) => ({ ...r, edgeIds: r.edgeIds.filter((x) => !gone.has(x)) }));
}
function dropNode(d: Draft, id: Ulid): void {
  const n = d.node(id);
  if (n === undefined) return;
  const sub = d.scope(id);
  if (sub !== undefined) {
    for (const c of sub.nodeIds) dropNode(d, c);
    dropEdges(d, sub.edgeIds);
    for (const t of sub.noteIds) d.T().delete(t);
    d.S().delete(id);
    d.touched.scopes.add(id);
  }
  const scopeRec = d.scope(n.scope);
  if (scopeRec !== undefined) {
    dropEdges(
      d,
      scopeRec.edgeIds.filter((eid) => {
        const e = d.edge(eid);
        return e !== undefined && (e.from.node === id || e.to.node === id);
      }),
    );
    d.editScope(n.scope, (r) => ({ ...r, nodeIds: r.nodeIds.filter((x) => x !== id) }));
  }
  d.N().delete(id);
  d.touched.nodes.add(id);
}
const portBase = (p: string): string => p.replace(/\[\d+\]$/, '');
function omit<T extends object, K extends keyof T>(v: T, k: K): Omit<T, K> {
  return Object.fromEntries(Object.entries(v).filter(([key]) => key !== k)) as Omit<T, K>;
}

function step(d: Draft, op: Op, o: ApplyOpts): void {
  const p = op.payload as unknown as Record<string, unknown>;
  switch (op.kind) {
    case 'add_node':
      insertNode(d, op.payload.node, op.payload.scope as Scope);
      return;
    case 'remove_nodes':
      for (const id of op.payload.ids) d.must(id);
      for (const id of op.payload.ids) dropNode(d, id);
      return;
    case 'restore_nodes':
      for (const r of op.payload.removed.nodes) insertNode(d, r.node, r.scope as Scope);
      for (const r of op.payload.removed.edges) insertEdge(d, r.edge, r.scope as Scope);
      return;
    case 'connect': {
      const e = op.payload.edge;
      const to = d.must(e.to.node);
      d.must(e.from.node);
      const multi = o.isMulti?.(to, portBase(e.to.port)) ?? false;
      if (!multi) {
        const old = (d.scope(to.scope)?.edgeIds ?? []).filter((id) => {
          const x = d.edge(id);
          return x !== undefined && x.to.node === e.to.node && x.to.port === e.to.port;
        });
        dropEdges(d, old);
      }
      insertEdge(d, e, to.scope);
      return;
    }
    case 'disconnect':
      dropEdges(d, op.payload.ids);
      return;
    case 'set_param': {
      const { node, key, to, path } = op.payload;
      d.setNode(node, (n) => {
        let params: Record<string, unknown> = { ...(n.params ?? {}) };
        if (path !== undefined && path.length > 0) {
          const obj = { ...((params[key] as Record<string, unknown> | undefined) ?? {}) };
          obj[path.join('.')] = to;
          params[key] = obj;
        } else if (o.defaultOf !== undefined && JSON.stringify(o.defaultOf(n, key)) === JSON.stringify(to)) {
          params = Object.fromEntries(Object.entries(params).filter(([k]) => k !== key));
        } else {
          params[key] = to;
        }
        const base = omit(n, 'params');
        return Object.keys(params).length === 0 ? base : { ...base, params };
      });
      return;
    }
    case 'promote_param':
      d.setNode(op.payload.node, (n) => ({
        ...n,
        promoted: [...new Set([...(n.promoted ?? []), op.payload.key])],
      }));
      return;
    case 'demote_param': {
      const { node, key } = op.payload;
      d.setNode(node, (n) => {
        const promoted = (n.promoted ?? []).filter((k) => k !== key);
        const base = omit(n, 'promoted');
        return promoted.length === 0 ? base : { ...base, promoted };
      });
      const n = d.must(node);
      dropEdges(
        d,
        (d.scope(n.scope)?.edgeIds ?? []).filter((id) => {
          const x = d.edge(id);
          return x !== undefined && x.to.node === node && x.to.port === key;
        }),
      );
      return;
    }
    case 'set_label':
      d.setNode(op.payload.node, (n) => ({ ...n, label: op.payload.to }));
      return;
    case 'set_tags':
      d.setNode(op.payload.node, (n) => ({ ...n, tags: op.payload.to }));
      return;
    case 'set_lock':
      d.setNode(op.payload.node, (n) => ({ ...n, lock: op.payload.to }));
      return;
    case 'move_nodes':
      for (const mv of op.payload.moves) d.setNode(mv.id, (n) => ({ ...n, pos: mv.to }));
      return;
    case 'set_node_ui':
      d.setNode(op.payload.node, (n) => ({ ...n, ui: op.payload.to }));
      return;
    case 'add_note':
      insertNote(d, op.payload.note, op.payload.scope as Scope);
      return;
    case 'update_note': {
      const t = d.note(op.payload.id);
      if (t === undefined) throw new ApplyError('missing', `note ${op.payload.id}`);
      d.T().set(t.id, { ...t, ...op.payload.to });
      d.touched.notes.add(t.id);
      return;
    }
    case 'remove_notes':
      for (const id of op.payload.ids) {
        const t = d.note(id);
        if (t === undefined) continue;
        d.T().delete(id);
        d.touched.notes.add(id);
        d.editScope(t.scope, (r) => ({ ...r, noteIds: r.noteIds.filter((x) => x !== id) }));
      }
      return;
    case 'set_graph_title':
      d.head = { ...d.head, title: op.payload.to };
      return;
    case 'set_graph_meta':
      d.head = { ...d.head, meta: { ...d.head.meta, ...op.payload.to } };
      return;
    case 'set_mandate': {
      const { anchor, to } = op.payload;
      const rest = (d.head.mandates ?? []).filter((x) => x.anchor !== anchor);
      d.head = { ...d.head, mandates: to === null ? rest : [...rest, { anchor, mandateId: to }] };
      return;
    }
    case 'set_subgraph_ref': {
      const { node, to, children } = op.payload;
      const n = d.must(node);
      const sub = d.scope(node);
      if (sub !== undefined && children !== undefined) {
        for (const c of sub.nodeIds) dropNode(d, c);
        dropEdges(d, sub.edgeIds);
      }
      d.setNode(node, (x) => {
        const next = { ...x, isContainer: x.isContainer || children !== undefined };
        if (to === null) delete next.ref;
        else next.ref = to;
        return next;
      });
      if (children !== undefined) {
        if (d.scope(node) === undefined)
          d.S().set(node, {
            parent: n.scope,
            depth: (d.scope(n.scope)?.depth ?? 0) + 1,
            nodeIds: [],
            edgeIds: [],
            noteIds: [],
          });
        insertSub(d, children, node);
      }
      return;
    }
    case 'apply_patch':
    case 'import_apply':
      for (const sub of op.payload.ops) step(d, sub, o);
      return;
    case 'revert_to':
      for (const sub of op.payload.ops ?? []) step(d, sub, o);
      return;
    case 'group':
    case 'ungroup':
      applyGroup(d, op, p);
      return;
    default:
      // 分支 Op、revert_op（服务端以子 Op 回声）、migrate：不改图
      return;
  }
}

// eslint-disable-next-line hx/no-cjk-literal -- 内置 NodeDef 名（C.03.01），不是界面文案
const SUBGRAPH_REF = '子图引用';
function stripRec(r: NodeRec): Node {
  const copy: Partial<NodeRec> = { ...r };
  delete copy.scope;
  delete copy.isContainer;
  return copy as Node;
}
function stripEdge(r: EdgeRec): Edge {
  const copy: Partial<EdgeRec> = { ...r };
  delete copy.scope;
  return copy as Edge;
}

// group / ungroup 只在服务端回声时应用（M1 服务端不收，W05-T19 用合成回声）：
// group 的回声 payload 带服务端填写的 children（容器节点含入口 / 出口）和 rewire
function applyGroup(d: Draft, op: Op, p: Record<string, unknown>): void {
  const rewire = (p['rewire'] as { removed: Edge; added: Edge[] }[] | undefined) ?? [];
  if (op.kind === 'group') {
    const { nodeIds: ids, newId: id, label } = op.payload;
    const scope = op.payload.scope as Scope;
    const children = p['children'] as Subgraph | undefined;
    const moved: Node[] = ids.map((nid) => stripRec(d.must(nid)));
    const inner = new Set(ids);
    const innerEdges = (d.scope(scope)?.edgeIds ?? [])
      .map((e) => d.edge(e))
      .filter((e): e is EdgeRec => e !== undefined && inner.has(e.from.node) && inner.has(e.to.node));
    dropEdges(
      d,
      rewire.map((r) => r.removed.id),
    );
    for (const nid of ids) dropNode(d, nid);
    const container: Node = {
      id,
      type: SUBGRAPH_REF,
      label,
      pos: moved[0]?.pos ?? { x: 0, y: 0 },
      children: {
        nodes: [...moved, ...(children?.nodes ?? [])],
        edges: [...innerEdges.map(stripEdge), ...(children?.edges ?? [])],
      },
    };
    insertNode(d, container, scope);
    for (const r of rewire) for (const e of r.added) insertEdge(d, e, d.node(e.from.node)?.scope ?? scope);
    return;
  }
  if (op.kind === 'ungroup') throw new ApplyError('unsupported', 'ungroup echo (M2)');
}

export function applyOp(m: GraphModel, op: Op, o: ApplyOpts = {}): { next: GraphModel; touched: Touched } {
  const d = new Draft(m);
  step(d, op, o);
  return { next: d.build(), touched: d.touched };
}
