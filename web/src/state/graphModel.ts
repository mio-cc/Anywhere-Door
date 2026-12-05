// W.03.01 §4.1、§6.1：把嵌套的 Graph 规范化成按 ID 查找的 GraphModel；toDoc 反向重建。
// GraphModel 只是生成类型的索引，不是另一份协议结构（G.02.05-R2）。
import type { Edge, Graph, Node, Note, Subgraph, Ulid } from '@/lib/protocol';
import type { Scope } from './types';

export type NodeRec = Omit<Node, 'children'> & { scope: Scope; isContainer: boolean };
export type EdgeRec = Edge & { scope: Scope };
export type NoteRec = Note & { scope: Scope };
export type ScopeRec = {
  parent: Scope | null; // root 为 null；容器节点的子图，parent 是容器节点所在的层
  depth: number; // 层号：根图 0（C.02.04 §6）
  nodeIds: readonly Ulid[]; // 保持文档里的顺序
  edgeIds: readonly Ulid[];
  noteIds: readonly Ulid[];
};
export type GraphModel = {
  readonly id: Ulid;
  readonly branch: string;
  readonly version: number; // 含本地未确认的 Op 时 = 服务器版本 + 未确认条数，只用于显示
  readonly head: Omit<Graph, 'root'>; // title、mandates、packages、meta、schemaVersion…原样
  readonly nodes: ReadonlyMap<Ulid, NodeRec>;
  readonly edges: ReadonlyMap<Ulid, EdgeRec>;
  readonly notes: ReadonlyMap<Ulid, NoteRec>;
  readonly scopes: ReadonlyMap<Scope, ScopeRec>; // 键：'root' 和每个容器节点 ID
};

// 原文里显式写了 notes 键的层（Subgraph.notes 可选）。toDoc 据此决定空列表时是否输出 notes，
// 保证往返相等（§6.1 第 5 步）。不在 GraphModel 上加字段，避免改动 §4.1 的形状。
const hadNotesKey = new WeakSet<ScopeRec>();

function stripScope<T extends { scope: Scope }>(r: T): Omit<T, 'scope'> {
  const copy: Omit<T, 'scope'> & { scope?: Scope } = { ...r };
  delete copy.scope;
  return copy;
}

function stripNode(r: NodeRec): Omit<Node, 'children'> {
  const copy: Omit<Node, 'children'> & { scope?: Scope; isContainer?: boolean } = { ...r };
  delete copy.scope;
  delete copy.isContainer;
  return copy;
}

export function fromDoc(g: Graph): GraphModel {
  const nodes = new Map<Ulid, NodeRec>();
  const edges = new Map<Ulid, EdgeRec>();
  const notes = new Map<Ulid, NoteRec>();
  const scopes = new Map<Scope, ScopeRec>();
  let duplicateReported = false;

  const walk = (sg: Subgraph, scope: Scope, parent: Scope | null, depth: number): void => {
    const nodeIds: Ulid[] = [];
    const edgeIds: Ulid[] = [];
    const noteIds: Ulid[] = [];
    const rec: ScopeRec = { parent, depth, nodeIds, edgeIds, noteIds };
    scopes.set(scope, rec);
    if (sg.notes !== undefined) hadNotesKey.add(rec);

    for (const n of sg.nodes) {
      if (nodes.has(n.id)) {
        // C.02-R1：节点 ID 在整棵图树内唯一；后出现的丢弃（§6.1 第 4 步）
        if (!duplicateReported) {
          console.error(`graphModel: duplicate node id ${n.id}, later occurrence dropped`);
          duplicateReported = true;
        }
        continue;
      }
      const { children, ...rest } = n;
      nodes.set(n.id, { ...rest, scope, isContainer: children !== undefined });
      nodeIds.push(n.id);
      if (children !== undefined) walk(children, n.id, scope, depth + 1);
    }
    for (const e of sg.edges) {
      edges.set(e.id, { ...e, scope });
      edgeIds.push(e.id);
    }
    for (const t of sg.notes ?? []) {
      notes.set(t.id, { ...t, scope });
      noteIds.push(t.id);
    }
  };

  const { root, ...head } = g;
  walk(root, 'root', null, 0);
  return { id: g.id, branch: g.branch, version: g.version, head, nodes, edges, notes, scopes };
}

export function toDoc(m: GraphModel): Graph {
  const build = (scope: Scope): Subgraph => {
    const rec = m.scopes.get(scope);
    if (rec === undefined) return { nodes: [], edges: [] };
    const nodeList: Node[] = rec.nodeIds.flatMap((id) => {
      const r = m.nodes.get(id);
      if (r === undefined) return [];
      const node = stripNode(r);
      return [r.isContainer ? { ...node, children: build(id) } : node];
    });
    const edgeList: Edge[] = rec.edgeIds.flatMap((id) => {
      const r = m.edges.get(id);
      return r === undefined ? [] : [stripScope(r)];
    });
    if (!hadNotesKey.has(rec) && rec.noteIds.length === 0) return { nodes: nodeList, edges: edgeList };
    const noteList: Note[] = rec.noteIds.flatMap((id) => {
      const r = m.notes.get(id);
      return r === undefined ? [] : [stripScope(r)];
    });
    return { nodes: nodeList, edges: edgeList, notes: noteList };
  };
  return { ...m.head, root: build('root') };
}
