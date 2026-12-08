// W.06.06 DOM 池：节点、便签、连线外壳元素按 ID 复用；换层、换文档时摘下保留；回收进空闲表；控制保留总量。
// 外壳上不挂事件监听（事件由根元素委托，W.06.07），不渲染内容（W.06.03、W.06.04）。
import type { Ulid } from '@/lib/protocol';
import type { Scope } from '@/state/types';
import type { EngineCtx, Pool } from '../types';

export const MAX_DOCS = 5; // 与 W.03.05 的 MAX_WORKSPACES 一致
export const MAX_SCOPES_PER_DOC = 5; // 当前层 + 最近 4 层
export const MAX_DETACHED = 2000; // 所有文档摘下保留的元素总数上限
export const MAX_FREE = 64; // 每类空闲元素上限
export type PoolKind = 'node' | 'note' | 'edge';

type El = HTMLDivElement | SVGGElement;
type Tagged = El;
// W.06.03 §5.1 在元素上缓存上一次写入的值；回收时按名字清掉
const VALUE_CACHE = '__hxv';
// W.06.06 §5：元素私有属性 __hx = {id, kind}（ElMeta），取得时设置、回收时清空
const META = '__hx';
type ScopeEls = {
  nodes: Map<Ulid, HTMLDivElement>;
  notes: Map<Ulid, HTMLDivElement>;
  edges: Map<Ulid, SVGGElement>;
  usedAt: number;
};
type DocCache = { graphId: Ulid; scopes: Map<Scope, ScopeEls>; cur: Scope; usedAt: number };

const SVG_NS = 'http://www.w3.org/2000/svg';
const KINDS: readonly PoolKind[] = ['node', 'note', 'edge'];
const SHELL: Record<PoolKind, string> = { node: 'hx-node', note: 'hx-note', edge: 'hx-edge' };
const ATTR: Record<PoolKind, string> = {
  node: 'data-node-id',
  note: 'data-note-id',
  edge: 'data-edge-id',
};

const isDev = (): boolean => import.meta.env.DEV;

export function createPool(ctx: EngineCtx): Pool & {
  stats(): {
    attached: number;
    detached: number;
    free: Record<PoolKind, number>;
    docs: number;
    scopes: number;
  };
  dispose(): void;
} {
  const now = ctx.deps.now ?? Date.now;
  const docs = new Map<Ulid, DocCache>();
  let current: { doc: DocCache; scope: Scope } | null = null;
  const free: Record<PoolKind, El[]> = { node: [], note: [], edge: [] };

  const emptyScope = (): ScopeEls => ({
    nodes: new Map(),
    notes: new Map(),
    edges: new Map(),
    usedAt: now(),
  });
  const mapOf = (se: ScopeEls, kind: PoolKind): Map<Ulid, El> =>
    kind === 'node' ? se.nodes : kind === 'note' ? se.notes : se.edges;
  const layer = (kind: PoolKind): Element =>
    kind === 'node' ? ctx.scene.nodes : kind === 'note' ? ctx.scene.notes : ctx.scene.edgeBase;
  const sizeOf = (se: ScopeEls): number => se.nodes.size + se.notes.size + se.edges.size;
  const curEls = (): ScopeEls | null => (current ? (current.doc.scopes.get(current.scope) ?? null) : null);

  function blank(kind: PoolKind): El {
    if (kind === 'edge') {
      const g = document.createElementNS(SVG_NS, 'g');
      g.setAttribute('class', SHELL.edge);
      return g;
    }
    const d = document.createElement('div');
    d.className = SHELL[kind];
    return d;
  }

  // 回收：清空子元素、全部属性（含 style、data-*、aria-*），类名恢复为外壳类，清空私有缓存
  function scrub(el: Tagged, kind: PoolKind): void {
    el.replaceChildren();
    for (const name of el.getAttributeNames()) el.removeAttribute(name);
    el.setAttribute('class', SHELL[kind]);
    Reflect.deleteProperty(el, VALUE_CACHE);
    Reflect.deleteProperty(el, META);
  }

  function detach(se: ScopeEls): void {
    for (const k of KINDS) for (const el of mapOf(se, k).values()) el.remove();
    se.usedAt = now();
  }
  function attach(se: ScopeEls): void {
    for (const k of KINDS) {
      const m = mapOf(se, k);
      if (m.size === 0) continue;
      const frag = document.createDocumentFragment();
      for (const el of m.values()) frag.appendChild(el);
      layer(k).appendChild(frag);
    }
    se.usedAt = now();
  }

  function isAttached(doc: DocCache, scope: Scope): boolean {
    return current !== null && current.doc === doc && current.scope === scope;
  }
  function detachedCount(): number {
    let n = 0;
    for (const d of docs.values()) for (const [s, se] of d.scopes) if (!isAttached(d, s)) n += sizeOf(se);
    return n;
  }

  function trimScopes(doc: DocCache): void {
    while (doc.scopes.size > MAX_SCOPES_PER_DOC) {
      let oldest: Scope | null = null;
      let at = Infinity;
      for (const [s, se] of doc.scopes) {
        if (s === doc.cur) continue;
        if (se.usedAt < at) {
          at = se.usedAt;
          oldest = s;
        }
      }
      if (oldest === null) return;
      doc.scopes.delete(oldest); // 丢弃：不进空闲表
    }
  }
  function trimDetached(): void {
    while (detachedCount() > MAX_DETACHED) {
      let pick: { d: DocCache; s: Scope } | null = null;
      let at = Infinity;
      for (const d of docs.values())
        for (const [s, se] of d.scopes) {
          if (isAttached(d, s)) continue;
          if (se.usedAt < at) {
            at = se.usedAt;
            pick = { d, s };
          }
        }
      if (!pick) return;
      pick.d.scopes.delete(pick.s);
    }
  }
  function trimDocs(): void {
    while (docs.size > MAX_DOCS) {
      let oldest: DocCache | null = null;
      for (const d of docs.values()) {
        if (current && d === current.doc) continue;
        if (!oldest || d.usedAt < oldest.usedAt) oldest = d;
      }
      if (!oldest) return;
      docs.delete(oldest.graphId);
    }
  }

  function take(kind: PoolKind, id: Ulid): El {
    const se = curEls();
    if (!se) {
      if (isDev()) throw new Error(`pool.${kind}(${id}): no document bound`);
      console.error(`pool.${kind}(${id}): no document bound`);
      return blank(kind);
    }
    const m = mapOf(se, kind);
    const hit = m.get(id);
    if (hit) return hit;
    let el: Tagged | undefined;
    while (free[kind].length > 0) {
      const c = free[kind].pop();
      if (!c) break;
      if (c.parentNode) continue; // 被外部挂到别处：丢弃
      el = c;
      break;
    }
    el ??= blank(kind);
    el.setAttribute(ATTR[kind], id);
    Reflect.set(el, META, { id, kind });
    layer(kind).appendChild(el);
    m.set(id, el);
    return el;
  }

  function switchDoc(graphId: Ulid | null): void {
    const prev = curEls();
    if (current && prev) {
      detach(prev);
      current.doc.usedAt = now();
    }
    if (graphId === null) {
      current = null;
      trimDetached();
      return;
    }
    let d = docs.get(graphId);
    if (!d) {
      d = { graphId, scopes: new Map([['root', emptyScope()]]), cur: 'root', usedAt: now() };
      docs.set(graphId, d);
    }
    let se = d.scopes.get(d.cur);
    if (!se) {
      se = emptyScope();
      d.scopes.set(d.cur, se);
    }
    attach(se);
    current = { doc: d, scope: d.cur };
    d.usedAt = now();
    trimDocs();
    trimDetached();
  }

  return {
    node: (id) => take('node', id) as HTMLDivElement,
    note: (id) => take('note', id) as HTMLDivElement,
    edge: (id) => take('edge', id) as SVGGElement,
    has(kind, id) {
      const se = curEls();
      return se ? mapOf(se, kind).has(id) : false;
    },
    release(kind, id) {
      const se = curEls();
      const el = se ? mapOf(se, kind).get(id) : undefined;
      if (!se || !el) {
        if (isDev()) console.warn(`pool.release(${kind}, ${id}): not in current scope`);
        return;
      }
      mapOf(se, kind).delete(id);
      el.remove();
      scrub(el, kind);
      if (free[kind].length < MAX_FREE) free[kind].push(el);
    },
    switchScope(_from, to) {
      if (!current) return;
      const doc = current.doc;
      const prev = curEls();
      if (prev) detach(prev);
      let se = doc.scopes.get(to);
      if (!se) {
        se = emptyScope();
        doc.scopes.set(to, se);
      }
      attach(se);
      current.scope = to;
      doc.cur = to;
      doc.usedAt = now();
      trimScopes(doc);
      trimDetached();
    },
    switchDoc,
    dropDoc(graphId) {
      if (current?.doc.graphId === graphId) switchDoc(null);
      docs.delete(graphId);
    },
    stats() {
      const se = curEls();
      const attached = se ? sizeOf(se) : 0;
      let scopes = 0;
      for (const d of docs.values()) scopes += d.scopes.size;
      return {
        attached,
        detached: detachedCount(),
        free: { node: free.node.length, note: free.note.length, edge: free.edge.length },
        docs: docs.size,
        scopes,
      };
    },
    dispose() {
      docs.clear();
      current = null;
      for (const k of KINDS) free[k].length = 0;
    },
  };
}
