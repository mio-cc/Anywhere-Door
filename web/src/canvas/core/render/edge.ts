// W.06.04：连线层。所有连线在 scene.edgeSvg 一个 SVG 里，不用 filter，不为单条连线绑定事件。
import type { Category, Ulid } from '@/lib/protocol';
import type { EdgeRec, GraphModel } from '@/state/graphModel';
import { edgesIn } from '@/state/graphSelectors';
import type { EdgeLayer, EngineCtx, EngineDeps, Geom, Pt, SceneChange } from '../types';

const NS = 'http://www.w3.org/2000/svg';
const PARTS = ['glow', 'line', 'hit'] as const;
type Cache = { d?: string; cc?: string };
const ghostKeys = new WeakMap<EngineCtx, Map<string, SVGGElement>>();

export function edgeCategory(m: GraphModel, e: EdgeRec, g: Geom): Category {
  if (!m.nodes.has(e.from.node)) return 'any';
  return g.shape(e.from.node).outPorts.find((p) => p.name === e.from.port)?.cat ?? 'any';
}

export function edgeLabel(m: GraphModel, e: EdgeRec, t: EngineDeps['t']): string {
  const nm = (id: Ulid) => {
    const r = m.nodes.get(id);
    return r?.label ?? r?.type ?? '';
  };
  return t('canvas.edge.aria', {
    from: nm(e.from.node),
    fromPort: e.from.port,
    to: nm(e.to.node),
    toPort: e.to.port,
  });
}

function path(cls: string): SVGPathElement {
  const p = document.createElementNS(NS, 'path');
  p.setAttribute('class', cls);
  return p;
}
function setD(g: SVGGElement, d: string): void {
  for (const p of g.querySelectorAll('path')) if (p.getAttribute('d') !== d) p.setAttribute('d', d);
}

export function drawGhost(ctx: EngineCtx, key: string, from: Pt, to: Pt, cat: Category): void {
  let m = ghostKeys.get(ctx);
  if (!m) ghostKeys.set(ctx, (m = new Map<string, SVGGElement>()));
  let g = m.get(key);
  if (!g) {
    g = document.createElementNS(NS, 'g');
    g.setAttribute('class', 'hx-edge is-ghost');
    g.append(path('hx-edge__line'));
    ctx.scene.edgeGhost.append(g);
    m.set(key, g);
  }
  g.style.setProperty('--_ec', `var(--hx-type-${cat})`);
  setD(g, (ctx.geom?.bezier(from, to) ?? { d: '' }).d);
}

export function clearGhosts(ctx: EngineCtx): void {
  const m = ghostKeys.get(ctx);
  if (!m) return;
  for (const g of m.values()) g.remove();
  m.clear();
}

export function createEdgeLayer(ctx: EngineCtx): EdgeLayer & { dispose(): void } {
  const els = new Map<Ulid, SVGGElement>();
  const ends = new Map<Ulid, [Ulid, Ulid]>();
  const byNode = new Map<Ulid, Set<Ulid>>();
  const flows = new Map<Ulid, SVGPathElement>();
  const dirty = new Set<Ulid>();
  const warned = new Set<Ulid>();
  let selected: ReadonlySet<Ulid> = new Set();
  let hover: Ulid | null = null;
  const cache = (g: SVGGElement): Cache => {
    let c = Reflect.get(g, '__hxv') as Cache | undefined;
    if (!c) Reflect.set(g, '__hxv', (c = {}));
    return c;
  };

  const link = (id: Ulid, a: Ulid, b: Ulid) => {
    ends.set(id, [a, b]);
    for (const n of [a, b]) {
      let s = byNode.get(n);
      if (!s) byNode.set(n, (s = new Set()));
      s.add(id);
    }
  };
  const unlink = (id: Ulid) => {
    const e = ends.get(id);
    if (!e) return;
    for (const n of e) byNode.get(n)?.delete(id);
    ends.delete(id);
  };

  function runGeom(): void {
    const m = ctx.model();
    const geom = ctx.geom;
    if (!m || !geom) return;
    for (const id of dirty) {
      const g = els.get(id);
      if (!g) continue;
      const c = cache(g);
      const r = geom.edgePath(id);
      let d: string;
      if (r) {
        d = r.d;
        g.classList.remove('is-bad');
      } else {
        const e = m.edges.get(id);
        if (!e) continue;
        const a = geom.box(e.from.node);
        const b = geom.box(e.to.node);
        d = `M${String(a.x + a.w)},${String(a.y + a.h / 2)}L${String(b.x)},${String(b.y + b.h / 2)}`;
        g.classList.add('is-bad');
      }
      if (c.d === d) continue;
      c.d = d;
      setD(g, d);
      const f = flows.get(id);
      if (f) f.setAttribute('d', d);
    }
    dirty.clear();
  }
  const schedule = () => {
    ctx.frame.request('geom', runGeom);
  };

  function upsert(e: EdgeRec, m: GraphModel): void {
    const scope = ctx.scope();
    const a = m.nodes.get(e.from.node);
    const b = m.nodes.get(e.to.node);
    if (a?.scope !== scope || b?.scope !== scope) {
      if (!warned.has(e.id)) {
        warned.add(e.id);
        console.warn('[canvas] edge endpoint not in scope', e.id);
      }
      drop(e.id);
      return;
    }
    let g = els.get(e.id);
    if (!g) {
      const pool = ctx.pool;
      if (!pool) return;
      g = pool.edge(e.id);
      g.setAttribute('data-edge-id', e.id);
      g.setAttribute('role', 'img');
      g.replaceChildren(...PARTS.map((p) => path(`hx-edge__${p}`)));
      if (g.parentNode !== ctx.scene.edgeBase) ctx.scene.edgeBase.append(g);
      els.set(e.id, g);
    }
    unlink(e.id);
    link(e.id, e.from.node, e.to.node);
    const c = cache(g);
    const cc = ctx.geom ? `var(--hx-type-${edgeCategory(m, e, ctx.geom)})` : '';
    if (c.cc !== cc) {
      c.cc = cc;
      g.style.setProperty('--_ec', cc);
    }
    const label = edgeLabel(m, e, ctx.deps.t);
    if (g.getAttribute('aria-label') !== label) g.setAttribute('aria-label', label);
    dirty.add(e.id);
  }

  function drop(id: Ulid): void {
    unlink(id);
    flows.get(id)?.remove();
    flows.delete(id);
    if (!els.has(id)) return;
    els.delete(id);
    ctx.pool?.release('edge', id);
  }

  return {
    sync(c: SceneChange) {
      const m = ctx.model();
      if (!m) return;
      if (c.full || c.structure) {
        const here = new Set<Ulid>();
        for (const e of edgesIn(m, ctx.scope())) {
          here.add(e.id);
          upsert(e, m);
        }
        for (const id of [...els.keys()]) if (!here.has(id)) drop(id);
      }
      for (const id of c.edges) {
        const e = m.edges.get(id);
        if (e) upsert(e, m);
        else drop(id);
      }
      for (const n of c.nodes) for (const id of byNode.get(n) ?? []) dirty.add(id);
      if (dirty.size > 0) schedule();
    },
    updateFor(nodeIds) {
      for (const n of nodeIds) for (const id of byNode.get(n) ?? []) dirty.add(id);
      if (dirty.size > 0) schedule();
    },
    ofNode: (id) => [...(byNode.get(id) ?? [])],
    paintSelection(ids) {
      for (const id of selected) if (!ids.has(id)) els.get(id)?.classList.remove('is-selected');
      for (const id of ids) {
        if (selected.has(id)) continue;
        const g = els.get(id);
        if (!g) continue;
        g.classList.add('is-selected');
        ctx.scene.edgeBase.append(g);
      }
      selected = new Set(ids);
    },
    setHover(id) {
      if (hover === id) return;
      if (hover) els.get(hover)?.classList.remove('is-hover');
      hover = id;
      if (id) els.get(id)?.classList.add('is-hover');
    },
    setRun(id, look) {
      const g = els.get(id);
      if (!g) return;
      g.classList.toggle('is-done', look === 'done');
      g.classList.toggle('is-inactive', look === 'inactive');
    },
    setFlow(id, on) {
      const g = els.get(id);
      if (!g) return;
      const lod3 = ctx.lod?.level() === 3;
      const reduce = ctx.deps.theme.reducedMotion();
      g.classList.toggle('is-flow', on && reduce && !lod3);
      const has = flows.get(id);
      if (on && !lod3 && !reduce) {
        if (has) return;
        const f = path('hx-edge__flow');
        f.setAttribute('data-edge-id', id);
        f.style.setProperty('--_ec', g.style.getPropertyValue('--_ec'));
        const d = cache(g).d;
        if (d) f.setAttribute('d', d);
        ctx.scene.edgeFlow.append(f);
        flows.set(id, f);
      } else if (has) {
        has.remove();
        flows.delete(id);
      }
    },
    setMark(id, mk, on) {
      els.get(id)?.classList.toggle(`is-${mk}`, on);
    },
    preview(a, b, look = 'free', cat = 'any') {
      const p = ctx.scene.edgePreview;
      if (!a || !b || !ctx.geom) {
        p.removeAttribute('d');
        p.setAttribute('class', 'hx-edges__preview');
        return;
      }
      p.setAttribute('d', ctx.geom.bezier(a, b).d);
      p.setAttribute('class', `hx-edges__preview is-visible is-${look}`);
      p.style.setProperty('--_ec', `var(--hx-type-${cat})`);
    },
    dispose() {
      for (const f of flows.values()) f.remove();
      flows.clear();
      els.clear();
      ends.clear();
      byNode.clear();
      dirty.clear();
      clearGhosts(ctx);
    },
  };
}
