// W.06.03 §6.4：节点上的“常用”参数控件（原生 DOM，只用 DOM API 生成）。
// 控件列表来自 geom.shape(id).widgets；提交一律经 OpsApi（dispatch / gesture / setEditing）。
import { WIDGET_MAP, type NodeDef, type ParamDef, type ParamUI } from '@/lib/protocol';
import type { NodeRec } from '@/state/graphModel';
import type { Gesture, OpDraft } from '@/ops/types';
import { promptVars } from '../geom/shape';
import type { EngineCtx, NodeShape, WidgetSlot } from '../types';

export type WidgetKind =
  | 'input'
  | 'textarea'
  | 'stepper'
  | 'slider'
  | 'segmented'
  | 'select'
  | 'switch'
  | 'picker'
  | 'code'
  | 'model'
  | 'rolecard'
  | 'connection';

const KINDS: ReadonlySet<string> = new Set<WidgetKind>([
  'input',
  'textarea',
  'stepper',
  'slider',
  'segmented',
  'select',
  'switch',
  'picker',
  'code',
  'model',
  'rolecard',
  'connection',
]);
const STEP_PX = 4; // 横向拖动每 4px 一步
const SHIFT_STEPS = 5;
const MAX_VARS = 64;

const asKind = (w: string): WidgetKind => (KINDS.has(w) ? (w as WidgetKind) : 'code');

// K456：WIDGET_MAP.subform 命中的对象父参数不在节点上显示（C.03.02 §4）
export function isSubform(p: ParamDef, ui: ParamUI | undefined): boolean {
  const w = ui?.widget;
  if (w !== undefined && w !== 'auto') return false;
  if (p.type !== 'object') return false;
  return p.schema !== undefined || p.schemaFrom !== undefined;
}

// 与 geom/shape.ts 的推断同一套规则（C.03.02 §4、K212）
export function resolveWidget(p: ParamDef, ui: ParamUI | undefined): WidgetKind {
  const w = ui?.widget;
  if (w !== undefined && w !== 'auto') return asKind(w);
  for (const r of WIDGET_MAP.rules as readonly Record<string, unknown>[]) {
    if (!(r['types'] as readonly string[]).includes(p.type)) continue;
    const when = r['when'] as Record<string, number | boolean> | undefined;
    if (when) {
      if (when['span_steps'] !== undefined) {
        if (p.min === undefined || p.max === undefined) continue;
        if (p.max - p.min > (when['span_steps'] as number) * (p.step ?? 1)) continue;
      }
      if (when['max_options'] !== undefined) {
        const opts = p.enum ?? [];
        if (opts.length > (when['max_options'] as number)) continue;
        const labels = p.enumLabels ?? {};
        const lim = when['max_label_chars'] as number;
        if (opts.some((o) => Array.from(labels[String(o)] ?? String(o)).length > lim)) continue;
      }
      if (when['has_schema'] === true && p.schema === undefined && p.schemaFrom === undefined) continue;
    }
    return asKind(r['widget'] as string);
  }
  return 'code';
}

type Row = {
  slot: WidgetSlot;
  kind: WidgetKind;
  el: HTMLDivElement;
  ctl: HTMLSpanElement;
  bound: HTMLSpanElement;
  committed: unknown;
  set(v: unknown, disabled: boolean): void;
};
type HostState = { rec: NodeRec; shape: NodeShape; rows: Map<string, Row> };

// 参数值转显示文字：对象用 JSON，空值为空串
function str(v: unknown): string {
  if (v === undefined || v === null) return '';
  if (typeof v === 'string') return v;
  if (typeof v === 'number' || typeof v === 'boolean' || typeof v === 'bigint') return v.toString();
  if (typeof v === 'object') return JSON.stringify(v);
  return '';
}
// K456：只有 dynamicPorts 来自 template 且当前 kind 为提示词时才算提示词节点
const PROMPT_KIND = '提示词'; // eslint-disable-line hx/no-cjk-literal -- C.03 资源 kind 协议枚举值（K445/K456）
export function promptNode(rec: NodeRec, def: NodeDef | null): boolean {
  const dyn = def?.dynamicPorts as Record<string, unknown> | undefined;
  if (!dyn || (dyn['fromParam'] ?? dyn['from_param']) !== 'template') return false;
  const v = rec.params && 'kind' in rec.params ? rec.params['kind'] : def?.params['kind']?.default;
  return v === PROMPT_KIND;
}
function same(a: unknown, b: unknown): boolean {
  return a === b || JSON.stringify(a) === JSON.stringify(b);
}
function mk<K extends keyof HTMLElementTagNameMap>(tag: K, cls?: string): HTMLElementTagNameMap[K] {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  return e;
}

export function createWidgets(ctx: EngineCtx): {
  build(host: HTMLDivElement, rec: NodeRec, shape: NodeShape): void;
  patch(host: HTMLDivElement, rec: NodeRec, shape: NodeShape): void;
  dispose(): void;
} {
  const t = ctx.deps.t;
  const hosts = new WeakMap<HTMLDivElement, HostState>();
  const gestures = new Set<Gesture>();

  const ops = () => ctx.doc()?.ops ?? null;
  const defOf = (type: string): NodeDef | null => ctx.deps.catalog.getState().defs?.full.get(type) ?? null;
  const valueOf = (rec: NodeRec, key: string, p: ParamDef | undefined): unknown =>
    rec.params && key in rec.params ? rec.params[key] : p?.default;
  const draft = (rec: NodeRec, key: string, from: unknown, to: unknown): OpDraft => ({
    kind: 'set_param',
    payload: { node: rec.id, key, from, to },
  });
  const editable = (st: HostState, row: Row): boolean =>
    !ctx.readonly() &&
    !row.slot.locked &&
    st.rec.lock !== 'frozen' &&
    row.slot.boundFrom === null &&
    ops() !== null;

  function commit(st: HostState, row: Row, to: unknown): void {
    if (!editable(st, row) || same(row.committed, to)) return;
    const from = row.committed;
    row.committed = to;
    const o = ops();
    if (!o) return;
    void o.dispatch(draft(st.rec, row.slot.key, from, to)).then((r) => {
      if (r.status === 'blocked' || r.status === 'rejected') {
        row.committed = from;
        row.set(from, !editable(st, row));
      }
    });
  }
  function editing(st: HostState, on: boolean): void {
    ops()?.setEditing(ctx.scope(), on ? [st.rec.id] : []);
  }
  function isPrompt(st: HostState, def: NodeDef | null): boolean {
    return promptNode(st.rec, def);
  }

  // —— 各控件 ——
  function textBox(st: HostState, row: Row, multi: boolean, def: NodeDef | null): void {
    const box = multi ? mk('textarea', 'hx-w__text') : mk('input', 'hx-w__input');
    if (multi) (box as HTMLTextAreaElement).rows = 3;
    if (row.kind === 'code') box.classList.add('is-code');
    box.setAttribute('data-ctl', '');
    const p = defOf(st.rec.type)?.params[row.slot.key];
    if (p?.ui?.placeholder) box.placeholder = p.ui.placeholder;
    let cancel = false;
    const prompt = multi && isPrompt(st, def);
    let hint: HTMLSpanElement | null = null;
    if (prompt) {
      hint = mk('span', 'hx-w__hint');
      hint.textContent = t('canvas.widget.varsOnBlur');
      hint.hidden = true;
      const pv = mk('button', 'hx-w__preview');
      pv.type = 'button';
      pv.setAttribute('data-ctl', '');
      pv.title = t('canvas.widget.previewPrompt');
      pv.textContent = t('canvas.widget.previewPrompt');
      pv.addEventListener('click', () => {
        ctx.emit('prompt.preview', { nodeId: st.rec.id });
      });
      row.ctl.append(pv);
    }
    const updHint = () => {
      if (!hint) return;
      const a = promptVars(box.value, MAX_VARS).join('\n');
      const b = promptVars(str(row.committed), MAX_VARS).join('\n');
      hint.hidden = a === b;
    };
    box.addEventListener('focus', () => {
      editing(st, true);
    });
    box.addEventListener('input', updHint);
    // K454 / W.02.04 §7 文本框原生编辑行为例外：只处理本框的 Enter / Escape，不做全局监听
    // eslint-disable-next-line no-restricted-syntax -- K454：原生 input/textarea 的局部 Enter/Escape
    box.addEventListener('keydown', (e) => {
      if (!(e instanceof KeyboardEvent)) return;
      if (e.key === 'Escape') {
        if (!multi) {
          cancel = true;
          box.value = str(row.committed);
        }
        box.blur();
      } else if (e.key === 'Enter' && !multi) box.blur();
    });
    box.addEventListener('blur', () => {
      editing(st, false);
      if (!cancel) commit(st, row, box.value);
      cancel = false;
      if (hint) hint.hidden = true;
    });
    if (multi)
      box.addEventListener('dblclick', () => {
        ctx.emit('param.editLarge', { nodeId: st.rec.id, key: row.slot.key });
      });
    row.ctl.append(box);
    if (hint) row.ctl.append(hint);
    row.set = (v, dis) => {
      if (document.activeElement !== box) box.value = str(v);
      box.disabled = dis;
    };
  }

  function stepper(st: HostState, row: Row, p: ParamDef | undefined): void {
    const step = p?.step ?? 1;
    const clamp = (v: number) => Math.min(p?.max ?? Infinity, Math.max(p?.min ?? -Infinity, v));
    const num = () => Number(row.committed ?? 0) || 0;
    const dec = mk('button', 'hx-w__step');
    const val = mk('span', 'hx-w__val');
    const inc = mk('button', 'hx-w__step');
    dec.type = inc.type = 'button';
    dec.textContent = '−';
    inc.textContent = '+';
    for (const b of [dec, val, inc]) b.setAttribute('data-ctl', '');
    const bump = (dir: 1 | -1, e: MouseEvent) => {
      commit(st, row, clamp(num() + dir * step * (e.shiftKey ? SHIFT_STEPS : 1)));
    };
    dec.addEventListener('click', (e) => {
      bump(-1, e);
    });
    inc.addEventListener('click', (e) => {
      bump(1, e);
    });
    val.addEventListener('pointerdown', (e) => {
      if (!editable(st, row)) return;
      const o = ops();
      if (!o) return;
      const x0 = e.clientX;
      const base = num();
      let g: Gesture | null = null;
      let last = base;
      const move = (ev: PointerEvent) => {
        const steps = Math.trunc((ev.clientX - x0) / STEP_PX);
        const v = clamp(base + steps * step);
        if (v === last) return;
        if (!g) {
          g = o.gesture('step', draft(st.rec, row.slot.key, v, base));
          gestures.add(g);
        }
        last = v;
        val.textContent = String(v);
        g.update(draft(st.rec, row.slot.key, base, v));
      };
      const up = () => {
        window.removeEventListener('pointermove', move);
        window.removeEventListener('pointerup', up);
        if (!g) return;
        gestures.delete(g);
        row.committed = last;
        void g.end();
      };
      window.addEventListener('pointermove', move);
      window.addEventListener('pointerup', up);
    });
    row.ctl.append(dec, val, inc);
    row.set = (v, dis) => {
      val.textContent = str(v);
      dec.disabled = inc.disabled = dis;
      val.classList.toggle('is-disabled', dis);
    };
  }

  function slider(st: HostState, row: Row, p: ParamDef | undefined): void {
    const min = p?.min ?? 0;
    const max = p?.max ?? 1;
    const step = p?.step ?? 1;
    const track = mk('span', 'hx-w__track');
    const fill = mk('i', 'hx-w__fill');
    track.append(fill);
    track.setAttribute('data-ctl', '');
    track.setAttribute('role', 'slider');
    const at = (clientX: number, r: DOMRect) => {
      const f = r.width > 0 ? Math.min(1, Math.max(0, (clientX - r.left) / r.width)) : 0;
      return Math.min(max, Math.max(min, min + Math.round((f * (max - min)) / step) * step));
    };
    track.addEventListener('pointerdown', (e) => {
      if (!editable(st, row)) return;
      const o = ops();
      if (!o) return;
      const r = track.getBoundingClientRect(); // 只在按下时读一次
      const base = row.committed;
      const g = o.gesture('slide', draft(st.rec, row.slot.key, null, base));
      gestures.add(g);
      let v = at(e.clientX, r);
      g.update(draft(st.rec, row.slot.key, base, v));
      row.set(v, false);
      const move = (ev: PointerEvent) => {
        v = at(ev.clientX, r);
        g.update(draft(st.rec, row.slot.key, base, v));
        row.set(v, false);
      };
      const up = () => {
        window.removeEventListener('pointermove', move);
        window.removeEventListener('pointerup', up);
        gestures.delete(g);
        row.committed = v;
        void g.end();
      };
      window.addEventListener('pointermove', move);
      window.addEventListener('pointerup', up);
    });
    row.ctl.append(track);
    row.set = (v, dis) => {
      const n = Number(v ?? min);
      fill.style.transform = `scaleX(${String(max > min ? (n - min) / (max - min) : 0)})`;
      track.setAttribute('aria-valuenow', String(n));
      track.classList.toggle('is-disabled', dis);
    };
  }

  function segmented(st: HostState, row: Row, p: ParamDef | undefined): void {
    const btns: [string, HTMLButtonElement][] = [];
    for (const o of p?.enum ?? []) {
      const b = mk('button', 'hx-w__seg');
      b.type = 'button';
      b.setAttribute('data-ctl', '');
      b.textContent = p?.enumLabels?.[String(o)] ?? String(o);
      b.addEventListener('click', () => {
        commit(st, row, o);
      });
      btns.push([String(o), b]);
      row.ctl.append(b);
    }
    row.set = (v, dis) => {
      for (const [k, b] of btns) {
        b.classList.toggle('is-on', k === str(v));
        b.disabled = dis;
      }
    };
  }

  function sw(st: HostState, row: Row): void {
    const b = mk('button', 'hx-w__switch');
    b.type = 'button';
    b.setAttribute('role', 'switch');
    b.setAttribute('data-ctl', '');
    b.addEventListener('click', () => {
      commit(st, row, !row.committed);
    });
    row.ctl.append(b);
    row.set = (v, dis) => {
      b.setAttribute('aria-checked', v ? 'true' : 'false');
      b.disabled = dis;
    };
  }

  function chooser(st: HostState, row: Row, p: ParamDef | undefined): void {
    const b = mk('button', 'hx-w__pick');
    b.type = 'button';
    b.setAttribute('data-ctl', '');
    const labelOf = (v: unknown) => p?.enumLabels?.[str(v)] ?? str(v);
    b.addEventListener('click', () => {
      if (!editable(st, row)) return;
      const r = b.getBoundingClientRect(); // 只在点击时读一次（禁止事项：帧任务里不读布局）
      const options =
        row.kind === 'select'
          ? (p?.enum ?? []).map((o) => ({ value: String(o), label: labelOf(o) }))
          : row.kind === 'picker'
            ? (p?.enum ?? []).map((o) => ({ value: String(o), label: labelOf(o) }))
            : row.kind;
      ctx.emit('popover.select', {
        anchor: { x: r.left, y: r.top, w: r.width, h: r.height },
        nodeId: st.rec.id,
        key: row.slot.key,
        value: str(row.committed),
        options: options as 'connection' | 'model' | 'rolecard' | { value: string; label: string }[],
        pick: (v) => {
          const hit = (p?.enum ?? []).find((o) => String(o) === v);
          commit(st, row, hit ?? v);
        },
        close: () => undefined,
      });
    });
    row.ctl.append(b);
    row.set = (v, dis) => {
      b.textContent = labelOf(v);
      b.disabled = dis;
    };
  }

  function applyBound(st: HostState, row: Row): void {
    const from = row.slot.boundFrom;
    row.el.classList.toggle('is-bound', from !== null);
    row.ctl.hidden = from !== null;
    row.bound.hidden = from === null;
    if (from !== null) {
      const up = ctx.model()?.nodes.get(from);
      const name = up?.label ?? (up ? (defOf(up.type)?.name ?? up.type) : '');
      row.bound.textContent = t('canvas.widget.boundFrom', { name });
    }
  }

  function refresh(st: HostState): void {
    const def = defOf(st.rec.type);
    for (const row of st.rows.values()) {
      const p = def?.params[row.slot.key];
      const v = valueOf(st.rec, row.slot.key, p);
      row.committed = v;
      applyBound(st, row);
      const dis = !editable(st, row);
      row.el.classList.toggle('is-locked', row.slot.locked);
      row.el.title = row.slot.locked ? t('canvas.widget.locked') : '';
      row.set(v, dis);
    }
  }

  return {
    build(host, rec, shape) {
      host.replaceChildren();
      const st: HostState = { rec, shape, rows: new Map() };
      hosts.set(host, st);
      const def = defOf(rec.type);
      for (const slot of shape.widgets) {
        const p = def?.params[slot.key];
        if (p && isSubform(p, p.ui)) continue; // K456：geom 若留空尺寸占位，记 W.06.10 后续修
        const kind = p ? resolveWidget(p, p.ui) : asKind(slot.widget);
        const el = mk('div', 'hx-w');
        el.setAttribute('data-param', slot.key);
        if (slot.tall) el.classList.add('is-tall');
        const lbl = mk('span', 'hx-w__lbl');
        lbl.textContent = p?.label ?? slot.key;
        const ctl = mk('span', 'hx-w__ctl');
        const bound = mk('span', 'hx-w__bound');
        bound.hidden = true;
        el.append(lbl, ctl, bound);
        host.append(el);
        const row: Row = { slot, kind, el, ctl, bound, committed: undefined, set: () => undefined };
        switch (kind) {
          case 'input':
            textBox(st, row, false, def);
            break;
          case 'textarea':
          case 'code':
            textBox(st, row, true, def);
            break;
          case 'stepper':
            stepper(st, row, p);
            break;
          case 'slider':
            slider(st, row, p);
            break;
          case 'segmented':
            segmented(st, row, p);
            break;
          case 'switch':
            sw(st, row);
            break;
          default:
            chooser(st, row, p);
        }
        st.rows.set(slot.key, row);
      }
      refresh(st);
    },
    patch(host, rec, shape) {
      const st = hosts.get(host);
      if (!st) return;
      st.rec = rec;
      st.shape = shape;
      for (const slot of shape.widgets) {
        const row = st.rows.get(slot.key);
        if (row) row.slot = slot;
      }
      refresh(st);
    },
    dispose() {
      for (const g of gestures) g.cancel();
      gestures.clear();
    },
  };
}
