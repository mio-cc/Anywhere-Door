// W.06.10 §4、§5.3、§6.4–§6.7：几何模块（ctx.geom）。不读 DOM、不访问浏览器全局对象。
import type { NodeDef, PortRef, TypeDef, TypeRef, Ulid } from '@/lib/protocol';
import type { GraphModel, NodeRec } from '@/state/graphModel';
import type { LibrarySig } from '@/state/catalogStore';
import type { EngineCtx, Geom, NodeShape, Pt, Rect } from '../types';
import { bezier } from './bezier';
import { L } from './const';
import { GRID_CELL, GRID_INDEX_MIN, createGrid, intersects, nearest } from './hit';
import { portPosOf } from './ports';
import { computeShape, inEdges } from './shape';

export { BEZIER, COMPACT_TYPES, L } from './const';
export { GRID_CELL, GRID_INDEX_MIN, createGrid, intersects, nearest } from './hit';
export { portPosOf } from './ports';
export { bezier, bezierBox } from './bezier';
export { boundaryPorts, computeShape, displayCategory, evalShowIf, nodeHeight, promptVars } from './shape';

const EMPTY_TYPES: ReadonlyMap<string, TypeRef> = new Map();
const EMPTY_TYPEDEFS: ReadonlyMap<string, TypeDef> = new Map();
const ORIGIN: Pt = Object.freeze({ x: 0, y: 0 });
const PLACEHOLDER: NodeShape = Object.freeze({
  w: L.nodeWSm,
  h: L.head,
  inPorts: [],
  outPorts: [],
  widgets: [],
  thumb: false,
  foot: false,
  collapsed: false,
  known: false,
  sig: '',
});

// 对象引用编号：缓存键里用它表示"同一个引用"（K99）
const seqs = new WeakMap<object, number>();
let seqNext = 1;
function seq(o: object): string {
  let n = seqs.get(o);
  if (n === undefined) {
    n = seqNext++;
    seqs.set(o, n);
  }
  return String(n);
}

// 绑定来源签名（§5.3）：普通节点只看连到自己的入边；容器和子图引用的端口取决于子图或连线，按 model 引用
function bindKey(m: GraphModel, r: NodeRec): string {
  if (r.isContainer || r.ref !== undefined) return `m${seq(m)}`;
  const prefix = `${r.id}.`;
  const parts: string[] = [];
  for (const [k, v] of inEdges(m)) if (k.startsWith(prefix)) parts.push(`${k}<${v}`);
  return parts.join(',');
}

type Core = {
  shape: (id: Ulid) => NodeShape;
  pos: (id: Ulid) => Pt;
  box: (id: Ulid) => Rect;
  portPos: (ref: PortRef, dir: 'in' | 'out') => Pt;
  rawPortPos: (ref: PortRef, dir: 'in' | 'out') => Pt | null;
};

function makeCore(
  ctx: EngineCtx,
  getModel: () => GraphModel | null,
  o: {
    live: boolean;
    foot: (id: Ulid) => boolean;
    types: (m: GraphModel, r: NodeRec) => ReadonlyMap<string, TypeRef>;
  },
): Core {
  const shapes = new WeakMap<NodeRec, { key: string; shape: NodeShape }>();
  // §7：只改显示名等不影响几何的字段时，fromDoc 会给出新的 NodeRec；内容相同就沿用上一个形状引用（W0610-T9）
  const lastById = new Map<Ulid, { json: string; shape: NodeShape }>();

  const shape = (id: Ulid): NodeShape => {
    const m = getModel();
    const r = m?.nodes.get(id);
    if (!m || !r) return PLACEHOLDER;
    const cs = ctx.deps.catalog.getState();
    const full = cs.defs?.full;
    const defOf = (t: string): NodeDef | null => full?.get(t) ?? null;
    const types = o.types(m, r);
    let libSig: LibrarySig | null = null;
    if (r.ref !== undefined && !r.isContainer) {
      libSig = cs.libSigs.get(`${r.ref.name}@${r.ref.version}`) ?? null;
      if (!libSig)
        void ctx.deps.catalog.actions.ensureLibSig(r.ref.name, r.ref.version).catch(() => undefined);
    }
    const foot = o.foot(id);
    const key = [
      cs.defs?.registryHash ?? '',
      seq(types),
      bindKey(m, r),
      foot ? '1' : '0',
      libSig ? seq(libSig) : '-',
    ].join('/');
    const hit = shapes.get(r);
    if (hit?.key === key) return hit.shape;
    const s = computeShape({
      rec: r,
      def: defOf(r.type),
      model: m,
      types,
      foot,
      typeDefs: cs.defs?.types ?? EMPTY_TYPEDEFS,
      defOf,
      libSig,
    });
    const json = JSON.stringify(s);
    const prev = lastById.get(id);
    const out = prev?.json === json ? prev.shape : s;
    shapes.set(r, { key, shape: out });
    lastById.set(id, { json, shape: out });
    return out;
  };

  const pos = (id: Ulid): Pt => {
    if (o.live) {
      const l = ctx.live.get(id);
      if (l) return l;
    }
    const m = getModel();
    return m?.nodes.get(id)?.pos ?? m?.notes.get(id)?.pos ?? ORIGIN;
  };

  const box = (id: Ulid): Rect => {
    const p = pos(id);
    const m = getModel();
    if (m?.nodes.has(id)) {
      const s = shape(id);
      return { x: p.x, y: p.y, w: s.w, h: s.h };
    }
    const n = m?.notes.get(id);
    if (n) return { x: p.x, y: p.y, w: n.size?.w ?? L.noteW, h: n.size?.h ?? L.noteH };
    return { x: p.x, y: p.y, w: 0, h: 0 };
  };

  const rawPortPos = (ref: PortRef, dir: 'in' | 'out'): Pt | null => {
    if (!getModel()?.nodes.has(ref.node)) return null;
    return portPosOf(pos(ref.node), shape(ref.node), ref.port, dir);
  };

  // Geom.portPos 的签名不允许 null（W.06 §4.4）：端口不存在时退回节点边线中点；edgePath 用 rawPortPos 判 null
  const portPos = (ref: PortRef, dir: 'in' | 'out'): Pt => {
    const r = rawPortPos(ref, dir);
    if (r) return r;
    const p = pos(ref.node);
    return { x: dir === 'in' ? p.x : p.x + shape(ref.node).w, y: p.y + L.head / 2 };
  };

  return { shape, pos, box, portPos, rawPortPos };
}

export function createGeom(ctx: EngineCtx): Geom & { dispose(): void } {
  const feet = new Set<Ulid>();
  const typesOf = (r: NodeRec): ReadonlyMap<string, TypeRef> =>
    ctx.doc()?.ops?.portTypes(r.scope) ?? EMPTY_TYPES;
  const core = makeCore(ctx, () => ctx.model(), {
    live: true,
    foot: (id) => feet.has(id),
    types: (_m, r) => typesOf(r),
  });
  const views = new WeakMap<GraphModel, Pick<Geom, 'shape' | 'pos' | 'box' | 'portPos'>>();

  let grid: ReturnType<typeof createGrid> | null = null;
  let gridModel: GraphModel | null = null;
  let gridScope: string | null = null;

  const layerIds = (): Ulid[] => {
    const m = ctx.model();
    const sc = m?.scopes.get(ctx.scope());
    return sc ? [...sc.nodeIds, ...sc.noteIds] : [];
  };

  const geom: Geom & { dispose(): void } = {
    shape: core.shape,
    pos: core.pos,
    box: core.box,
    portPos: core.portPos,
    setFoot(id, on) {
      if (on) feet.add(id);
      else feet.delete(id);
      if (grid && ctx.model()?.nodes.has(id)) grid.update(id, core.box(id));
    },
    edgePath(edgeId) {
      const e = ctx.model()?.edges.get(edgeId);
      if (!e) return null;
      const a = core.rawPortPos(e.from, 'out');
      const b = core.rawPortPos(e.to, 'in');
      return a && b ? bezier(a, b) : null;
    },
    bezier,
    bounds(ids) {
      let x0 = Infinity;
      let y0 = Infinity;
      let x1 = -Infinity;
      let y1 = -Infinity;
      for (const id of ids ?? layerIds()) {
        const b = core.box(id);
        x0 = Math.min(x0, b.x);
        y0 = Math.min(y0, b.y);
        x1 = Math.max(x1, b.x + b.w);
        y1 = Math.max(y1, b.y + b.h);
      }
      return x0 === Infinity ? null : { x: x0, y: y0, w: x1 - x0, h: y1 - y0 };
    },
    query(r) {
      const ids = layerIds();
      if (ids.length <= GRID_INDEX_MIN) {
        grid = null;
        return ids.filter((id) => intersects(core.box(id), r));
      }
      const m = ctx.model();
      const sc = ctx.scope();
      if (!grid || gridModel !== m || gridScope !== sc) {
        grid = createGrid(GRID_CELL);
        grid.rebuild(ids.map((id) => ({ id, r: core.box(id) })));
        gridModel = m;
        gridScope = sc;
      }
      return grid.query(r);
    },
    nearestPort: nearest,
    snap(v, on) {
      return on ? Math.round(v / L.grid) * L.grid : Math.round(v);
    },
    forModel(m) {
      let v = views.get(m);
      if (!v) {
        // §6.6：真实节点用推断类型，幽灵节点用声明类型；不读 live、无状态脚
        const real = ctx.model();
        const c = makeCore(ctx, () => m, {
          live: false,
          foot: () => false,
          types: (_m, r) => (real?.nodes.has(r.id) ? typesOf(r) : EMPTY_TYPES),
        });
        v = { shape: c.shape, pos: c.pos, box: c.box, portPos: c.portPos };
        views.set(m, v);
      }
      return v;
    },
    dispose() {
      feet.clear();
      grid = null;
      gridModel = null;
    },
  };
  return geom;
}
