// W.03.01 §4.3：纯函数选择器，按 model 对象缓存（WeakMap），同一个 model 返回同一个引用（G.06.02-R6）。
import { ActorKind, NodeType, type Actor, type Diag, type Ulid } from '@/lib/protocol';
import type { EdgeRec, GraphModel, NodeRec, NoteRec } from './graphModel';
import type { GraphState, Presence } from './graphStore';
import type { Scope } from './types';

export type Crumb = { scope: Scope; label: string };
export type BoundaryLink = {
  dir: 'in' | 'out';
  outer: { nodeId: Ulid; label: string; port: string };
  inner: string; // 容器节点上的端口名
};
export type TreeItem = {
  scope: Scope;
  nodeId: Ulid | null;
  label: string;
  type: string;
  depth: number;
  nodeCount: number;
  children: readonly TreeItem[];
};

const EMPTY: readonly never[] = Object.freeze([]);

function perScope<T>(): (m: GraphModel, scope: Scope, make: () => T) => T {
  const cache = new WeakMap<GraphModel, Map<Scope, T>>();
  return (m, scope, make) => {
    let byScope = cache.get(m);
    if (byScope === undefined) {
      byScope = new Map();
      cache.set(m, byScope);
    }
    const hit = byScope.get(scope);
    if (hit !== undefined) return hit;
    const v = make();
    byScope.set(scope, v);
    return v;
  };
}

function perModel<T>(make: (m: GraphModel) => T): (m: GraphModel) => T {
  const cache = new WeakMap<GraphModel, T>();
  return (m) => {
    const hit = cache.get(m);
    if (hit !== undefined) return hit;
    const v = make(m);
    cache.set(m, v);
    return v;
  };
}

const nodesCache = perScope<readonly NodeRec[]>();
const edgesCache = perScope<readonly EdgeRec[]>();
const notesCache = perScope<readonly NoteRec[]>();
const crumbsCache = perScope<readonly Crumb[]>();
const boundaryCache = perScope<readonly BoundaryLink[]>();

function pick<T>(ids: readonly Ulid[] | undefined, map: ReadonlyMap<Ulid, T>): readonly T[] {
  if (ids === undefined || ids.length === 0) return EMPTY;
  return ids.flatMap((id) => {
    const r = map.get(id);
    return r === undefined ? [] : [r];
  });
}

export function nodesIn(m: GraphModel, scope: Scope): readonly NodeRec[] {
  return nodesCache(m, scope, () => pick(m.scopes.get(scope)?.nodeIds, m.nodes));
}

export function edgesIn(m: GraphModel, scope: Scope): readonly EdgeRec[] {
  return edgesCache(m, scope, () => pick(m.scopes.get(scope)?.edgeIds, m.edges));
}

export function notesIn(m: GraphModel, scope: Scope): readonly NoteRec[] {
  return notesCache(m, scope, () => pick(m.scopes.get(scope)?.noteIds, m.notes));
}

// 根层 label 为空串，"根图"由显示组件用 i18n 填（K287）
function labelOf(m: GraphModel, scope: Scope): string {
  return scope === 'root' ? '' : (m.nodes.get(scope)?.label ?? '');
}

export function crumbs(m: GraphModel, scope: Scope): readonly Crumb[] {
  return crumbsCache(m, scope, () => {
    const out: Crumb[] = [];
    let cur: Scope | null = scope;
    while (cur !== null) {
      const rec = m.scopes.get(cur);
      if (rec === undefined) return EMPTY;
      out.push({ scope: cur, label: labelOf(m, cur) });
      cur = rec.parent;
    }
    return out.reverse();
  });
}

export function boundaryLinks(m: GraphModel, scope: Scope): readonly BoundaryLink[] {
  if (scope === 'root') return EMPTY;
  return boundaryCache(m, scope, () => {
    const container = m.nodes.get(scope);
    if (container === undefined) return EMPTY;
    const out: BoundaryLink[] = [];
    for (const e of edgesIn(m, container.scope)) {
      if (e.to.node === scope) {
        out.push({
          dir: 'in',
          outer: { nodeId: e.from.node, label: m.nodes.get(e.from.node)?.label ?? '', port: e.from.port },
          inner: e.to.port,
        });
      } else if (e.from.node === scope) {
        out.push({
          dir: 'out',
          outer: { nodeId: e.to.node, label: m.nodes.get(e.to.node)?.label ?? '', port: e.to.port },
          inner: e.from.port,
        });
      }
    }
    return out;
  });
}

export const structureTree = perModel((m: GraphModel): TreeItem => {
  const build = (scope: Scope, node: NodeRec | null): TreeItem => {
    const rec = m.scopes.get(scope);
    const children = nodesIn(m, scope)
      .filter((n) => n.isContainer)
      .map((n) => build(n.id, n));
    return {
      scope,
      nodeId: node === null ? null : node.id,
      label: node === null ? '' : (node.label ?? ''),
      type: node === null ? '' : node.type,
      depth: rec?.depth ?? 0,
      nodeCount: rec?.nodeIds.length ?? 0,
      children,
    };
  };
  return build('root', null);
});

export const stats = perModel((m: GraphModel): { layers: number; subgraphs: number; nodes: number } => {
  let maxDepth = 0;
  for (const s of m.scopes.values()) maxDepth = Math.max(maxDepth, s.depth);
  let nodes = 0;
  for (const n of m.nodes.values()) if (n.type !== NodeType.SubPort) nodes += 1;
  return { layers: maxDepth + 1, subgraphs: Math.max(0, m.scopes.size - 1), nodes };
});

export function scopeExists(m: GraphModel, scope: Scope): boolean {
  return m.scopes.has(scope);
}

// 层号 > 4（C.02.04 §6 警告阈值，U.13.06-R5）
export function isDeep(m: GraphModel, scope: Scope): boolean {
  return (m.scopes.get(scope)?.depth ?? 0) > 4;
}

// AI 角标（U.12-R1）
export function modelTouched(rec: { origin?: { actor?: Actor } }): boolean {
  return rec.origin?.actor?.kind === ActorKind.Model;
}

// 按 diags.items 对象缓存，同一批结果对同一节点返回同一引用
const diagsCache = new WeakMap<readonly Diag[], Map<Ulid, readonly Diag[]>>();
export function diagsOf(s: GraphState, nodeId: Ulid): readonly Diag[] {
  const items = s.diags.items;
  let byNode = diagsCache.get(items);
  if (byNode === undefined) {
    byNode = new Map();
    diagsCache.set(items, byNode);
  }
  const hit = byNode.get(nodeId);
  if (hit !== undefined) return hit;
  const v = items.filter((d) => d.node === nodeId);
  const out = v.length === 0 ? EMPTY : v;
  byNode.set(nodeId, out);
  return out;
}

const editingCache = new WeakMap<ReadonlyMap<string, Presence>, Map<Ulid, readonly Presence[]>>();
export function editingByOthers(s: GraphState, nodeId: Ulid): readonly Presence[] {
  let byNode = editingCache.get(s.presence);
  if (byNode === undefined) {
    byNode = new Map();
    editingCache.set(s.presence, byNode);
  }
  const hit = byNode.get(nodeId);
  if (hit !== undefined) return hit;
  const v = [...s.presence.values()].filter((p) => p.editing.includes(nodeId));
  const out = v.length === 0 ? EMPTY : v;
  byNode.set(nodeId, out);
  return out;
}
