// W.06.03 §5.1、§6.1–§6.3、§6.6：节点层（原生 DOM，只用 DOM API 生成，文案一律经 deps.t）。
import type { Category, NodeDef, Ulid } from '@/lib/protocol';
import type { GraphModel, NodeRec } from '@/state/graphModel';
import { diagsOf, modelTouched, nodesIn } from '@/state/graphSelectors';
import type {
  EngineCtx,
  EngineDeps,
  NodeLayer,
  NodeMark,
  NodeRunLook,
  NodeShape,
  SceneChange,
} from '../types';
import { promptVars } from '../geom/shape';
import { createWidgets, promptNode } from './widgets';

// K96：NodeDef.category → 显示类别令牌（协议里的类别名，不是界面文案，K445）
export const CATEGORY_TINT: Readonly<Record<NodeDef['category'], Category>> = Object.freeze({
  资源: 'ref',
  智能体: 'ctx',
  状态: 'state',
  工具: 'tool',
  拓扑: 'list',
  聚合: 'list',
  控制: 'ctrl',
  人工: 'ctrl',
  边界: 'gen',
  扩展: 'gen',
});
// 标记色号与 C.02.05 Note.color 同一套；NodeUi 在协议里是开放对象，先校验再用
const MARKS: ReadonlySet<string> = new Set(['c1', 'c2', 'c3', 'c4', 'c5', 'c6']);

const HOVER_AI_MS = 400;
const FLASH_MS = 600;
const RUN_CLASSES = ['queued', 'running', 'waiting', 'done', 'failed', 'cancelled', 'skipped', 'cached'].map(
  (s) => `is-${s}`,
);
const FOOT_STATES = new Set(['queued', 'running', 'waiting', 'failed']);

type Cache = { sig: string; name?: string; type?: string; aria?: string; run?: string; foot?: boolean };
const cacheOf = (el: HTMLDivElement): Cache | undefined => Reflect.get(el, '__hxv') as Cache | undefined;

function mk<K extends keyof HTMLElementTagNameMap>(tag: K, cls?: string): HTMLElementTagNameMap[K] {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  return e;
}
function setText(el: Element | null, s: string): void {
  if (el && el.textContent !== s) el.textContent = s;
}

export function typeLine(
  rec: NodeRec,
  def: NodeDef | null,
  m: GraphModel,
  run: NodeRunLook | null,
  t: EngineDeps['t'],
): string {
  if (!def) return t('canvas.node.unknownType');
  const parts = [def.name];
  if (run?.round && run.state === 'running')
    parts.push(t('canvas.node.round', { cur: run.round.cur, max: run.round.max }));
  else if (rec.isContainer) {
    const n = m.scopes.get(rec.id)?.nodeIds.length ?? 0;
    parts.push(t('canvas.node.count', { n }));
  } else if (promptNode(rec, def)) {
    const tpl = rec.params?.['template'];
    const vars = typeof tpl === 'string' ? promptVars(tpl, 64).length : 0;
    parts.push(t('canvas.node.vars', { n: vars }));
  } else if ('lifecycle' in def.params && 'output_schema' in def.params) {
    parts.push(paramText(rec, def, 'lifecycle'), paramText(rec, def, 'output_schema'));
  } else if ('kind' in def.params) {
    parts.push(paramText(rec, def, 'kind'));
  }
  return parts.filter((s) => s !== '').join(' · ');
}

// 参数的显示值：先取节点上的值，缺省用 ParamDef.default；有 enumLabels 时用显示名
function paramText(rec: NodeRec, def: NodeDef, key: string): string {
  const p = def.params[key];
  const v: unknown = rec.params && key in rec.params ? rec.params[key] : p?.default;
  if (v === undefined || v === null) return '';
  const s =
    typeof v === 'string'
      ? v
      : typeof v === 'number' || typeof v === 'boolean'
        ? v.toString()
        : JSON.stringify(v);
  return p?.enumLabels?.[s] ?? s;
}

export function ariaLabel(
  rec: NodeRec,
  def: NodeDef | null,
  shape: NodeShape,
  run: NodeRunLook | null,
  t: EngineDeps['t'],
): string {
  const name = rec.label ?? def?.name ?? rec.type;
  const st = run && run.state !== 'idle' ? t(`canvas.node.state.${run.state}`) : '';
  return t('canvas.node.aria', { name, ins: shape.inPorts.length, outs: shape.outPorts.length, state: st });
}

export function createNodeLayer(ctx: EngineCtx): NodeLayer & { dispose(): void } {
  const t = ctx.deps.t;
  const widgets = createWidgets(ctx);
  const els = new Map<Ulid, HTMLDivElement>();
  const runs = new Map<Ulid, NodeRunLook | null>();
  const timers = new Set<ReturnType<typeof setTimeout>>();
  const defOf = (type: string): NodeDef | null => ctx.deps.catalog.getState().defs?.full.get(type) ?? null;

  function build(el: HTMLDivElement, rec: NodeRec, shape: NodeShape, ghost = false): void {
    el.replaceChildren();
    const def = defOf(rec.type);
    el.className = 'hx-node';
    el.setAttribute('role', 'group');
    el.tabIndex = -1;
    el.classList.toggle('hx-node--sm', !shape.known);
    el.classList.toggle('is-unknown', !shape.known);
    el.classList.toggle('is-sub', rec.isContainer);
    el.classList.toggle('is-collapsed', shape.collapsed);
    el.style.width = `${String(shape.w)}px`;
    if (def) el.style.setProperty('--_cc', `var(--hx-type-${CATEGORY_TINT[def.category]})`);
    const head = mk('div', 'hx-node__head');
    const ico = mk('span', 'hx-node__ico');
    ico.append(ctx.deps.icon(def?.icon ?? 'ext'));
    const ttl = mk('span', 'hx-node__ttl');
    ttl.append(mk('b', 'hx-node__name'), mk('span', 'hx-node__type'));
    const ai = mk('button', 'hx-node__ai');
    ai.type = 'button';
    ai.textContent = 'AI';
    ai.hidden = true;
    let hov: ReturnType<typeof setTimeout> | null = null;
    ai.addEventListener('pointerenter', () => {
      const r = ai.getBoundingClientRect();
      hov = setTimeout(() => {
        ctx.emit('hovercard.open', {
          anchor: { x: r.left, y: r.top, w: r.width, h: r.height },
          kind: 'ai',
          nodeId: rec.id,
        });
      }, HOVER_AI_MS);
    });
    ai.addEventListener('pointerleave', () => {
      if (hov) clearTimeout(hov);
      ctx.emit('hovercard.close', {});
    });
    head.append(
      mk('i', 'hx-node__mark'),
      ico,
      ttl,
      mk('span', 'hx-node__meta'),
      mk('span', 'hx-node__lock'),
      ai,
      mk('span', 'hx-node__st'),
    );
    el.append(head);
    if (shape.known && !shape.collapsed) {
      const ports = mk('div', 'hx-node__ports');
      for (const list of [shape.inPorts, shape.outPorts]) {
        const col = mk('div', 'hx-node__col');
        for (const p of list) {
          const pe = mk('div', `hx-port is-${p.dir}`);
          pe.dataset['port'] = p.name;
          pe.dataset['dir'] = p.dir;
          pe.classList.toggle('is-required', p.required);
          pe.classList.toggle('is-promoted', p.promoted);
          pe.classList.toggle('is-var', p.variable);
          const dot = mk('span', 'hx-port__dot');
          dot.style.setProperty('--_pc', `var(--hx-type-${p.cat})`);
          const nm = mk('span', 'hx-port__name');
          nm.textContent = p.promoted ? `${p.label} ⇢` : p.label;
          pe.append(dot, nm);
          col.append(pe);
        }
        ports.append(col);
      }
      el.append(ports);
      if (shape.widgets.length > 0) {
        const w = mk('div', 'hx-node__widgets');
        el.append(w);
        widgets.build(w, rec, shape);
        if (ghost)
          for (const c of w.querySelectorAll<HTMLInputElement>('input,textarea,button')) c.disabled = true;
      }
      if (shape.thumb) {
        const th = mk('div', 'hx-node__thumb');
        const cv = mk('canvas');
        const hint = mk('span', 'hx-node__thumbhint');
        hint.textContent = t('canvas.node.thumbHint');
        th.append(cv, hint);
        el.append(th);
      }
    }
    const foot = mk('div', 'hx-node__foot');
    foot.append(mk('i'), mk('b', 'hx-node__ftxt'), mk('span', 'hx-node__acts'));
    foot.hidden = true;
    el.append(foot);
    Reflect.set(el, '__hxv', { sig: shape.sig } satisfies Cache);
    if (shape.thumb) paintThumb(el, rec);
  }

  function paintThumb(el: HTMLDivElement, rec: NodeRec): void {
    const cv = el.querySelector('.hx-node__thumb canvas');
    const m = ctx.model();
    if (!(cv instanceof HTMLCanvasElement) || !m || !ctx.thumbs) return;
    try {
      ctx.thumbs.paint(cv, { model: m, scope: rec.id }, { mode: 'thumb' });
    } catch (e) {
      console.error(e);
    }
  }

  function patch(el: HTMLDivElement, rec: NodeRec, shape: NodeShape): void {
    const c = cacheOf(el) ?? { sig: shape.sig };
    const def = defOf(rec.type);
    const m = ctx.model();
    const run = runs.get(rec.id) ?? null;
    const name = rec.label ?? def?.name ?? rec.type;
    if (c.name !== name) setText(el.querySelector('.hx-node__name'), (c.name = name));
    const tl = m ? typeLine(rec, def, m, run, t) : '';
    if (c.type !== tl) setText(el.querySelector('.hx-node__type'), (c.type = tl));
    const aria = ariaLabel(rec, def, shape, run, t);
    if (c.aria !== aria) el.setAttribute('aria-label', (c.aria = aria));
    const ai = el.querySelector<HTMLButtonElement>('.hx-node__ai');
    if (ai) ai.hidden = !modelTouched(rec);
    el.classList.toggle('is-frozen', rec.lock === 'frozen');
    const lock = el.querySelector<HTMLSpanElement>('.hx-node__lock');
    if (lock) {
      lock.hidden = rec.lock !== 'user' && rec.lock !== 'frozen';
      lock.title = rec.lock === 'user' ? t('canvas.node.lockUser') : '';
    }
    const color = rec.ui?.['color'];
    if (typeof color === 'string' && MARKS.has(color))
      el.style.setProperty('--_mark', `var(--hx-mark-${color})`);
    else el.style.removeProperty('--_mark');
    const gs = ctx.doc()?.stores.graph.getState();
    const bad = new Set(gs ? diagsOf(gs, rec.id).map((d) => d.port) : []);
    const linked = new Set<string>();
    if (m)
      for (const e of m.edges.values()) {
        if (e.to.node === rec.id) linked.add(`in:${e.to.port}`);
        if (e.from.node === rec.id) linked.add(`out:${e.from.port}`);
      }
    for (const pe of el.querySelectorAll<HTMLDivElement>('.hx-port')) {
      const k = `${pe.dataset['dir'] ?? ''}:${pe.dataset['port'] ?? ''}`;
      pe.classList.toggle('is-linked', linked.has(k));
      pe.classList.toggle('is-bad', bad.has(pe.dataset['port']));
    }
    const w = el.querySelector<HTMLDivElement>('.hx-node__widgets');
    if (w) widgets.patch(w, rec, shape);
    Reflect.set(el, '__hxv', c);
    moveEl(rec.id);
  }

  function moveEl(id: Ulid): void {
    const el = els.get(id);
    const p = ctx.live.get(id) ?? ctx.geom?.pos(id);
    if (!el || !p) return;
    el.style.transform = `translate3d(${String(p.x)}px, ${String(p.y)}px, 0)`;
  }

  function upsert(rec: NodeRec, structOnly: boolean): void {
    const geom = ctx.geom;
    const pool = ctx.pool;
    if (!geom || !pool) return;
    const shape = geom.shape(rec.id);
    let el = els.get(rec.id);
    if (!el) {
      el = pool.node(rec.id);
      el.setAttribute('data-node-id', rec.id);
      els.set(rec.id, el);
      if (el.parentElement !== ctx.scene.nodes) ctx.scene.nodes.append(el);
    }
    const c = cacheOf(el);
    if (!c || c.sig !== shape.sig) build(el, rec, shape);
    else if (structOnly) {
      moveEl(rec.id);
      return;
    }
    patch(el, rec, shape);
  }

  function drop(id: Ulid): void {
    if (!els.has(id)) return;
    els.delete(id);
    runs.delete(id);
    ctx.pool?.release('node', id);
  }

  function full(structOnly: boolean): void {
    const m = ctx.model();
    if (!m) return;
    const here = new Set<Ulid>();
    for (const rec of nodesIn(m, ctx.scope())) {
      here.add(rec.id);
      upsert(rec, structOnly);
    }
    for (const id of [...els.keys()]) if (!here.has(id)) drop(id);
  }

  function setRun(id: Ulid, r: NodeRunLook | null): void {
    runs.set(id, r);
    const el = els.get(id);
    if (!el) return;
    const c = cacheOf(el) ?? { sig: '' };
    const key = r ? JSON.stringify(r) : '';
    if (c.run === key) return;
    c.run = key;
    const st = r?.state ?? 'idle';
    for (const k of RUN_CLASSES) el.classList.toggle(k, k === `is-${st}`);
    el.classList.toggle('is-last', r?.last === true);
    const metaParts: string[] = [];
    if (r?.last) metaParts.push(t('canvas.node.last'));
    if (st === 'cached') metaParts.push(t('canvas.node.cached'));
    else if (r?.meta) metaParts.push(r.meta);
    setText(el.querySelector('.hx-node__meta'), metaParts.join(' · '));
    const on = FOOT_STATES.has(st);
    const foot = el.querySelector<HTMLDivElement>('.hx-node__foot');
    if (foot) {
      foot.hidden = !on;
      const bar = foot.querySelector('i');
      if (bar) bar.style.transform = `scaleX(${String(r?.pct ?? 0)})`;
      setText(foot.querySelector('.hx-node__ftxt'), r?.text ?? (on ? t(`canvas.node.state.${st}`) : ''));
      const acts = foot.querySelector<HTMLSpanElement>('.hx-node__acts');
      if (acts) {
        const want = st === 'waiting' ? ['approve', 'deny'] : st === 'failed' ? ['rerun', 'details'] : [];
        if (acts.childElementCount !== want.length || acts.dataset['for'] !== st) {
          acts.dataset['for'] = st;
          acts.replaceChildren(
            ...want.map((a) => {
              const b = mk('button', 'hx-node__act');
              b.type = 'button';
              b.dataset['act'] = a;
              b.textContent = t(`canvas.node.act.${a}`);
              b.addEventListener('click', () => {
                ctx.emit('node.action', { nodeId: id, act: a as 'approve' | 'deny' | 'rerun' | 'details' });
              });
              return b;
            }),
          );
        }
      }
    }
    if (c.foot !== on) {
      c.foot = on;
      el.classList.toggle('has-foot', on);
      ctx.geom?.setFoot(id, on);
    }
    Reflect.set(el, '__hxv', c);
  }

  return {
    sync(c: SceneChange) {
      if (c.full || c.structure) full(!c.full);
      const m = ctx.model();
      if (!m) return;
      const scope = ctx.scope();
      for (const id of c.nodes) {
        const rec = m.nodes.get(id);
        if (rec && rec.scope === scope) {
          upsert(rec, false);
          if (rec.isContainer) {
            const el = els.get(id);
            if (el) paintThumb(el, rec);
          }
        } else drop(id);
      }
    },
    moveEl,
    setRun,
    setMark(id: Ulid, mark: NodeMark, on: boolean) {
      els.get(id)?.classList.toggle(`is-${mark}`, on);
    },
    flash(id, kind, times = 1) {
      const el = els.get(id);
      if (!el) return;
      const cls = kind === 'model' ? 'is-flash-model' : `is-flash-${String(times)}`;
      el.classList.add(cls);
      const h = setTimeout(
        () => {
          el.classList.remove(cls);
          timers.delete(h);
        },
        FLASH_MS * (kind === 'model' ? 1 : times),
      );
      timers.add(h);
    },
    repaintThumb(id) {
      const el = els.get(id);
      const rec = ctx.model()?.nodes.get(id);
      if (el && rec) paintThumb(el, rec);
    },
    renderInto(el, rec) {
      const shape = ctx.geom?.shape(rec.id);
      if (!shape) return;
      build(el, rec, shape, true);
      el.removeAttribute('data-node-id');
      el.setAttribute('data-ghost-id', rec.id);
      setText(el.querySelector('.hx-node__name'), rec.label ?? defOf(rec.type)?.name ?? rec.type);
    },
    el: (id) => els.get(id),
    dispose() {
      for (const h of timers) clearTimeout(h);
      timers.clear();
      widgets.dispose();
      els.clear();
    },
  };
}
