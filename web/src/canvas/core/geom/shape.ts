// W.06.10 §6.1–§6.3：节点形状、高度、边界端口、show_if、提示词变量、显示类别。纯函数，不读 DOM。
import {
  CATEGORY_MAP,
  LAYOUT,
  WIDGET_MAP,
  type Category,
  type NodeDef,
  type ParamDef,
  type PortDef,
  type TypeDef,
  type TypeRef,
  type Ulid,
} from '@/lib/protocol';
import type { GraphModel, NodeRec } from '@/state/graphModel';
import type { LibrarySig } from '@/state/catalogStore';
import type { NodeShape, PortSlot, WidgetSlot } from '../types';
import { COMPACT_TYPES, L } from './const';

export type ShapeInput = {
  rec: NodeRec;
  def: NodeDef | null;
  model: GraphModel;
  types: ReadonlyMap<string, TypeRef>;
  foot: boolean;
  // 以下为自主决定的可选输入（G.02 §4）：由 index.ts 从目录 store 传入
  typeDefs?: ReadonlyMap<string, TypeDef>;
  defOf?: (type: string) => NodeDef | null;
  libSig?: LibrarySig | null;
};

const WIDTH_MIN = 160; // C.02.05 NodeUi.width 范围
const WIDTH_MAX = 640;
// eslint-disable-next-line hx/no-cjk-literal -- 协议里的类型名（C.04.01），不是界面文案（K445）
const ANY: TypeRef = '任意';
const MAX_WIDGETS = LAYOUT['max_widgets'];

const rec = (o: unknown): Record<string, unknown> => (o ?? {}) as Record<string, unknown>;
const baseName = (t: TypeRef): string => t.replace(/@\d+$/, '');

// —— 显示类别（C.04.01-R4）——
export function displayCategory(t: TypeRef, typeDefs: ReadonlyMap<string, TypeDef>): Category {
  const name = baseName(t);
  // eslint-disable-next-line hx/no-cjk-literal -- 协议里的列表类型写法（C.04.01），不是界面文案（K445）
  const isList = t.startsWith('列表[');
  for (const r of CATEGORY_MAP.rules as readonly Record<string, unknown>[]) {
    if (r['type'] !== undefined && r['type'] === name) return r['category'] as Category;
    if (r['list'] === true && isList) return r['category'] as Category;
    if (r['default'] === true) {
      const td = typeDefs.get(t) ?? typeDefs.get(name);
      return (td?.category ?? r['category']) as Category;
    }
  }
  return 'gen';
}

// —— 提示词变量（C.03.05-R4）——
export function promptVars(text: string, max: number): string[] {
  const out: string[] = [];
  for (const m of text.matchAll(/\{\{\s*([^{}\s]+)\s*\}\}/g)) {
    const v = m[1] as string;
    if (!out.includes(v)) out.push(v);
    if (out.length >= max) break;
  }
  return out;
}

// —— show_if（§6.3）——
let warned = false;
function term(t: string, p: Record<string, unknown>): boolean | null {
  const s = t.trim();
  let m = /^(!?)\s*([A-Za-z_][\w]*)$/.exec(s);
  if (m) return m[1] === '!' ? !p[m[2] as string] : Boolean(p[m[2] as string]);
  m = /^([A-Za-z_][\w]*)\s*(==|!=)\s*(.+)$/.exec(s);
  if (!m) return null;
  const raw = (m[3] as string).trim();
  let v: unknown;
  const q = /^'([^']*)'$/.exec(raw);
  if (q) v = q[1];
  else if (raw === 'true') v = true;
  else if (raw === 'false') v = false;
  else if (/^-?\d+(\.\d+)?$/.test(raw)) v = Number(raw);
  else return null;
  const eq = p[m[1] as string] === v;
  return m[2] === '==' ? eq : !eq;
}
export function evalShowIf(expr: string, params: Record<string, unknown>): boolean {
  let any = false;
  for (const or of expr.split('||')) {
    let all = true;
    for (const and of or.split('&&')) {
      const r = term(and, params);
      if (r === null) {
        if (!warned) {
          console.warn(`geom: unsupported show_if: ${expr}`);
          warned = true;
        }
        return true;
      }
      all = all && r;
    }
    any = any || all;
  }
  return any;
}

// —— 控件（C.03.02 §4、K212）——
function resolveWidget(p: ParamDef): string {
  const w = p.ui?.widget;
  if (w !== undefined && w !== 'auto') return w;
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
        const labels = rec(p['enum_labels' as keyof ParamDef]);
        const lim = when['max_label_chars'] as number;
        if (
          opts.some((o) => {
            const l = labels[String(o)];
            return Array.from(typeof l === 'string' ? l : String(o)).length > lim;
          })
        )
          continue;
      }
      if (
        when['has_schema'] === true &&
        p.schema === undefined &&
        p['schema_from' as keyof ParamDef] === undefined
      )
        continue;
    }
    if (r['subform'] === true) return 'subform';
    return r['widget'] as string;
  }
  return 'code';
}

// —— 每个 model 的入边索引（§5.3）——
const inEdgesCache = new WeakMap<GraphModel, Map<string, Ulid>>();
export function inEdges(m: GraphModel): Map<string, Ulid> {
  let r = inEdgesCache.get(m);
  if (!r) {
    r = new Map();
    for (const e of m.edges.values()) {
      const k = `${e.to.node}.${e.to.port}`;
      if (!r.has(k)) r.set(k, e.from.node);
    }
    inEdgesCache.set(m, r);
  }
  return r;
}

function slot(
  name: string,
  dir: 'in' | 'out',
  index: number,
  type: TypeRef,
  cat: Category,
  o: Partial<Pick<PortSlot, 'label' | 'required' | 'multi' | 'dynamic' | 'promoted' | 'variable'>> = {},
): PortSlot {
  return {
    name,
    dir,
    index,
    label: o.label ?? name,
    type,
    cat,
    required: o.required ?? false,
    multi: o.multi ?? false,
    dynamic: o.dynamic ?? false,
    promoted: o.promoted ?? false,
    variable: o.variable ?? false,
  };
}

// —— 容器边界端口（C.02.04-R3）——
export function boundaryPorts(
  m: GraphModel,
  containerId: Ulid,
  defs: (type: string) => NodeDef | null,
): { inputs: PortSlot[]; outputs: PortSlot[] } {
  const inputs: PortSlot[] = [];
  const exits: PortSlot[] = [];
  const tail: PortSlot[] = [];
  for (const id of m.scopes.get(containerId)?.nodeIds ?? []) {
    const n = m.nodes.get(id);
    if (!n) continue;
    const d = defs(n.type);
    // eslint-disable-next-line hx/no-cjk-literal -- 协议里的 NodeDef 分类名（C.03.01），不是界面文案（K445）
    if (d?.category !== '边界') continue;
    const p = rec(n.params);
    const role = p['role'] ?? d.params['role']?.default;
    const named = typeof p['port_name'] === 'string' && p['port_name'] !== '' ? p['port_name'] : null;
    if (role === 'entry') {
      inputs.push(
        slot(named ?? (inputs.length === 0 ? 'in' : `in_${String(inputs.length + 1)}`), 'in', 0, ANY, 'any'),
      );
    } else if (role === 'exit') {
      exits.push(
        slot(named ?? (exits.length === 0 ? 'out' : `out_${String(exits.length + 1)}`), 'out', 0, ANY, 'any'),
      );
    } else if ((role === 'summary' || role === 'escalation') && !tail.some((s) => s.name === role)) {
      tail.push(slot(role, 'out', 0, ANY, 'any'));
    }
  }
  const outputs = [...exits, ...tail];
  inputs.forEach((s, i) => (s.index = i));
  outputs.forEach((s, i) => (s.index = i));
  return { inputs, outputs };
}

// —— 高度（§6.2）——
export function nodeHeight(s: Omit<NodeShape, 'h' | 'sig'>): number {
  if (s.collapsed) return L.head;
  let h = L.head + L.pad * 2 + Math.max(s.inPorts.length, s.outPorts.length, 1) * L.row;
  if (s.widgets.length > 0)
    h += L.groove + s.widgets.reduce((a, w) => a + (w.tall ? L.widgetArea : L.widget), 0);
  if (s.thumb) h += L.thumb;
  if (s.foot) h += L.foot;
  return h;
}

const b01 = (x: boolean): string => (x ? '1' : '0');
function sigOf(s: Omit<NodeShape, 'h' | 'sig'>): string {
  const ports = [...s.inPorts, ...s.outPorts]
    .map((p) => `${p.dir}·${p.name}·${p.cat}·${b01(p.variable)}·${b01(p.promoted)}`)
    .join('|');
  const ws = s.widgets
    .map((w) => `${w.key}·${w.widget}·${b01(w.tall)}·${b01(w.boundFrom !== null)}·${b01(w.locked)}`)
    .join('|');
  return `${b01(s.known)}/${String(s.w)}/${b01(s.collapsed)}/${b01(s.thumb)}/${ports}/${ws}`;
}

function sigName(x: unknown): string | null {
  const n = rec(x)['name'];
  return typeof n === 'string' ? n : null;
}

// —— 形状（§6.1）——
export function computeShape(i: ShapeInput): NodeShape {
  const { rec: r, def, model, types, foot } = i;
  const typeDefs = i.typeDefs ?? new Map<string, TypeDef>();
  const ui = rec(r.ui);
  const collapsed = ui['collapsed'] === true;

  if (def === null) {
    const base = {
      w: L.nodeWSm,
      inPorts: [],
      outPorts: [],
      widgets: [],
      thumb: false,
      foot,
      collapsed,
      known: false,
    };
    return { ...base, h: foot ? L.head + L.foot : L.head, sig: sigOf(base) };
  }

  const uw = ui['width'];
  const w =
    typeof uw === 'number'
      ? Math.min(WIDTH_MAX, Math.max(WIDTH_MIN, Math.round(uw)))
      : COMPACT_TYPES.has(r.type)
        ? L.nodeWSm
        : L.nodeW;

  const params: Record<string, unknown> = {};
  for (const [k, p] of Object.entries(def.params)) if (p.default !== undefined) params[k] = p.default;
  Object.assign(params, rec(r.params));

  const typeOf = (port: string, declared: TypeRef): TypeRef => types.get(`${r.id}.${port}`) ?? declared;
  const catOf = (pd: PortDef | null, t: TypeRef): Category => pd?.category ?? displayCategory(t, typeDefs);
  const edgesIn = inEdges(model);

  let inPorts: PortSlot[] = [];
  let outPorts: PortSlot[] = [];
  const isRefOnly = r.ref !== undefined && !r.isContainer;

  if (r.isContainer && i.defOf) {
    const b = boundaryPorts(model, r.id, i.defOf);
    inPorts = b.inputs;
    outPorts = b.outputs;
  } else if (isRefOnly) {
    if (i.libSig) {
      inPorts = i.libSig.in.map((s, k) => slot(sigName(s) ?? `in_${String(k + 1)}`, 'in', k, ANY, 'any'));
      const outs = i.libSig.out.map((s) => ({ s, role: rec(s)['role'] }));
      const ord = [
        ...outs.filter((o) => o.role !== 'summary' && o.role !== 'escalation'),
        ...outs.filter((o) => o.role === 'summary' || o.role === 'escalation'),
      ];
      outPorts = ord.map((o, k) => slot(sigName(o.s) ?? `out_${String(k + 1)}`, 'out', k, ANY, 'any'));
    } else {
      const ins: string[] = [];
      const outs: string[] = [];
      for (const e of model.edges.values()) {
        if (e.to.node === r.id && !ins.includes(e.to.port)) ins.push(e.to.port);
        if (e.from.node === r.id && !outs.includes(e.from.port)) outs.push(e.from.port);
      }
      inPorts = ins.map((n, k) => slot(n, 'in', k, ANY, 'any'));
      outPorts = outs.map((n, k) => slot(n, 'out', k, ANY, 'any'));
    }
  } else {
    for (const [name, pd] of Object.entries(def.ports.inputs)) {
      const o = { label: pd.label ?? name, required: pd.required ?? false, multi: pd.multi ?? false };
      if (pd.dynamic === true) {
        let n = 0;
        for (const k of edgesIn.keys()) {
          const mm = new RegExp(`^${r.id}\\.${name}\\[(\\d+)\\]$`).exec(k);
          if (mm) n = Math.max(n, Number(mm[1]) + 1);
        }
        for (let k = 0; k <= n; k++) {
          const pn = `${name}[${String(k)}]`;
          const t = typeOf(pn, pd.type);
          inPorts.push(slot(pn, 'in', inPorts.length, t, catOf(pd, t), { ...o, dynamic: true }));
        }
      } else {
        const t = typeOf(name, pd.type);
        inPorts.push(slot(name, 'in', inPorts.length, t, catOf(pd, t), o));
      }
    }
    for (const name of r.promoted ?? []) {
      const p = def.params[name];
      if (!p) continue;
      const t = typeOf(name, p.type);
      inPorts.push(
        slot(name, 'in', inPorts.length, t, displayCategory(t, typeDefs), { label: p.label, promoted: true }),
      );
    }
    const dyn = def['dynamic_ports' as keyof NodeDef] as Record<string, unknown> | undefined;
    if (dyn) {
      const src = def.params[dyn['from_param'] as string];
      const text = params[dyn['from_param'] as string];
      if (src && (src.type === 'text' || src.type === 'string') && typeof text === 'string') {
        const t = (dyn['type'] as TypeRef | undefined) ?? ANY;
        for (const v of promptVars(text, (dyn['max'] as number | undefined) ?? 8)) {
          inPorts.push(slot(v, 'in', inPorts.length, t, displayCategory(t, typeDefs), { variable: true }));
        }
      }
    }
    for (const [name, pd] of Object.entries(def.ports.outputs)) {
      const t = typeOf(name, pd.type);
      outPorts.push(
        slot(name, 'out', outPorts.length, t, catOf(pd, t), {
          label: pd.label ?? name,
          required: pd.required ?? false,
          multi: pd.multi ?? false,
        }),
      );
    }
  }

  const promoted = new Set(r.promoted ?? []);
  const widgets: WidgetSlot[] = Object.entries(def.params)
    .map(([key, p], idx) => ({ key, p, idx }))
    // eslint-disable-next-line hx/no-cjk-literal -- 协议里的 ParamUI.group 取值（C.03.05），不是界面文案（K445）
    .filter(({ key, p }) => (p.ui?.group ?? '高级') === '常用' && !promoted.has(key))
    .sort((a, b) => (a.p.ui?.order ?? 0) - (b.p.ui?.order ?? 0) || a.idx - b.idx)
    .filter(({ p }) => {
      const s = p.ui?.['show_if' as keyof typeof p.ui] as string | undefined;
      return s === undefined || evalShowIf(s, params);
    })
    .slice(0, MAX_WIDGETS)
    .map(({ key, p }) => {
      const widget = resolveWidget(p);
      const bind = p.ui?.bind;
      return {
        key,
        widget,
        tall: widget === 'textarea' || widget === 'code',
        boundFrom: bind !== undefined ? (edgesIn.get(`${r.id}.${bind}`) ?? null) : null,
        locked: p.lock === 'def' || p.lock === 'kernel',
      };
    });

  const base = { w, inPorts, outPorts, widgets, thumb: r.isContainer, foot, collapsed, known: true };
  return { ...base, h: nodeHeight(base), sig: sigOf(base) };
}
