// W.06 §4.2–§4.4：画布引擎的共用类型（实现归 W.06.01）。只放类型，不放实现。
import type { Category, NodeDef, NodeState, PortRef, TypeRef, Ulid } from '@/lib/protocol';
import type { CanvasStores, Scope } from '@/state/types';
import type { View } from '@/state/viewStore';
import type { CanvasSelection, UiStoreApi } from '@/state/uiStore';
import type { CatalogStoreApi } from '@/state/catalogStore';
import type { GraphModel, NodeRec } from '@/state/graphModel';
import type { LiveRun } from '@/state/runLive';
import type { DispatchResult, OpsApi, Precheck } from '@/ops/types';

// —— §4.2 对外 ——
export type Pt = { x: number; y: number };
export type Rect = { x: number; y: number; w: number; h: number };
export type Lod = 1 | 2 | 3;
export type CanvasKind = 'main' | 'replay' | 'library';

export type CanvasShortcutId =
  | 'tool.select'
  | 'tool.pan'
  | 'tool.pan.hold'
  | 'node.quickAdd'
  | 'sel.delete'
  | 'sel.all'
  | 'sel.duplicate'
  | 'clip.copy'
  | 'clip.paste'
  | 'group'
  | 'ungroup'
  | 'undo'
  | 'redo'
  | 'view.fit'
  | 'view.focusSel'
  | 'layout.tidy'
  | 'node.rename'
  | 'sel.move'
  | 'sel.moveFar'
  | 'focus.nextNode'
  | 'focus.prevNode'
  | 'link.keyboard'
  | 'menu.context'
  | 'nest.peek'
  | 'nest.enter'
  | 'nest.up'
  | 'canvas.escape';
export type CanvasKeys = {
  on(
    id: CanvasShortcutId,
    h: (e: KeyboardEvent, phase: 'down' | 'up') => boolean,
    o?: { when?: () => boolean },
  ): () => void;
  label(id: CanvasShortcutId): string;
  overlay(kind: 'peek', h: (e: KeyboardEvent) => boolean): () => void;
};
export type ThemeHooks = {
  reducedMotion(): boolean;
  subscribe(fn: (changed: readonly ('palette' | 'theme' | 'motion')[]) => void): () => void;
};
export type EngineDeps = {
  kind: CanvasKind;
  ui: UiStoreApi;
  catalog: CatalogStoreApi;
  keys: CanvasKeys | null;
  theme: ThemeHooks;
  t: (key: string, vars?: Record<string, string | number>) => string;
  newId: () => Ulid;
  icon: (name: string) => SVGSVGElement;
  now?: () => number;
  raf?: (cb: FrameRequestCallback) => number;
  caf?: (h: number) => void;
};
export type BoundDoc = { stores: CanvasStores; ops: OpsApi | null };

export type HitTarget =
  | { kind: 'canvas' }
  | { kind: 'node'; id: Ulid }
  | { kind: 'selection'; nodeIds: readonly Ulid[] }
  | { kind: 'edge'; id: Ulid }
  | { kind: 'note'; id: Ulid }
  | { kind: 'port'; ref: PortRef; dir: 'in' | 'out' };
export type EngineEvents = {
  ready: { scope: Scope };
  'nav.enter': { containerId: Ulid };
  'nav.leave': { to: Scope };
  'menu.open': { at: Pt; target: HitTarget };
  'quickAdd.open': { at: Pt; world: Pt; from?: { port: PortRef; type: TypeRef }; insert?: Ulid };
  inspect: { nodeId: Ulid; focus: 'first' | 'label' | { param: string } };
  'param.editLarge': { nodeId: Ulid; key: string };
  'prompt.preview': { nodeId: Ulid };
  'popover.select': {
    anchor: Rect;
    nodeId: Ulid;
    key: string;
    value: string;
    options:
      readonly { value: string; label: string; disabled?: boolean }[] | 'connection' | 'model' | 'rolecard';
    pick(v: string): void;
    close(): void;
  };
  'hovercard.open': { anchor: Rect; kind: 'ai'; nodeId: Ulid };
  'hovercard.close': Record<string, never>;
  'tree.locate': { scope: Scope };
  'node.action': { nodeId: Ulid; act: 'approve' | 'deny' | 'rerun' | 'details' };
};
export type EngineCommands = {
  fit(o?: { animate?: boolean }): Promise<View>;
  focusNodes(ids: readonly Ulid[], o?: { animate?: boolean }): Promise<View>;
  zoomBy(f: number): void;
  addNode(
    d: {
      type: string;
      params?: Record<string, unknown>;
      label?: string;
      tags?: readonly string[];
      meta?: Record<string, unknown>;
    },
    o: { at: Pt | 'center'; connectFrom?: PortRef; insertInto?: Ulid },
  ): Promise<DispatchResult>;
  addNote(o: { at: Pt }): Promise<DispatchResult>;
  tidy(ids?: readonly Ulid[]): Promise<DispatchResult>;
  locate(t: { scope: Scope; nodes: readonly Ulid[] }): void;
  highlight(ids: readonly Ulid[], kind: 'look' | 'model'): void;
  peek(nodeId: Ulid): void;
  closePeek(): void;
  mountSlot(kind: 'minimap' | 'nestCard', host: HTMLElement): () => void;
  exec(id: CanvasShortcutId, o?: { at?: Pt; target?: HitTarget }): Promise<boolean>;
};

// —— §4.3 内部 ——
export type FramePhase = 'input' | 'view' | 'struct' | 'patch' | 'run' | 'geom' | 'cull' | 'overlay';
export type Frame = { request(phase: FramePhase, task: () => void): void };
export type SceneChange = {
  full: boolean;
  nodes: ReadonlySet<Ulid>;
  edges: ReadonlySet<Ulid>;
  notes: ReadonlySet<Ulid>;
  structure: boolean;
};
export type Scene = {
  root: HTMLDivElement;
  bg: HTMLDivElement;
  world: HTMLDivElement;
  edgeSvg: SVGSVGElement;
  edgeBase: SVGGElement;
  edgeFlow: SVGGElement;
  edgeGhost: SVGGElement;
  edgePreview: SVGPathElement;
  notes: HTMLDivElement;
  nodes: HTMLDivElement;
  ghosts: HTMLDivElement;
  worldUi: HTMLDivElement;
  screenUi: HTMLDivElement;
};
export type EngineCtx = {
  readonly deps: EngineDeps;
  readonly scene: Scene;
  readonly frame: Frame;
  readonly emit: <K extends keyof EngineEvents>(k: K, p: EngineEvents[K]) => void;
  doc(): BoundDoc | null;
  model(): GraphModel | null;
  scope(): Scope;
  view(): View;
  viewport(): { w: number; h: number };
  toWorld(s: Pt): Pt;
  toScreen(w: Pt): Pt;
  readonly(): boolean;
  live: Map<Ulid, Pt>;
  // K421：未注入的模块为空，调用方先判空，按空操作处理
  vp?: ViewportApi;
  geom?: Geom;
  pool?: Pool;
  lod?: LodApi;
  nodes?: NodeLayer;
  edges?: EdgeLayer;
  pointer?: PointerApi;
  sel?: SelectionApi;
  drag?: DragApi;
  link?: LinkApi;
  nest?: NestApi;
  thumbs?: ThumbPainter;
};

// —— §4.4 模块之间 ——
export type ViewportApi = {
  apply(v: View): void;
  panBy(dxScreen: number, dyScreen: number): void;
  zoomAt(s: Pt, f: number): void;
  animateTo(v: View): Promise<View>;
  reveal(r: Rect): Promise<View>;
  zooming(): boolean;
  onSettle(fn: (k: number) => void): () => void;
};
export type PortSlot = {
  name: string;
  dir: 'in' | 'out';
  index: number;
  label: string;
  type: TypeRef;
  cat: Category;
  required: boolean;
  multi: boolean;
  dynamic: boolean;
  promoted: boolean;
  variable: boolean;
};
export type WidgetSlot = {
  key: string;
  widget: string;
  tall: boolean;
  boundFrom: Ulid | null;
  locked: boolean;
};
export type NodeShape = {
  w: number;
  h: number;
  inPorts: readonly PortSlot[];
  outPorts: readonly PortSlot[];
  widgets: readonly WidgetSlot[];
  thumb: boolean;
  foot: boolean;
  collapsed: boolean;
  known: boolean;
  sig: string;
};
export type PortCand = { ref: PortRef; at: Pt };
export type Geom = {
  shape(id: Ulid): NodeShape;
  setFoot(id: Ulid, on: boolean): void;
  pos(id: Ulid): Pt;
  box(id: Ulid): Rect;
  portPos(ref: PortRef, dir: 'in' | 'out'): Pt;
  edgePath(edgeId: Ulid): { d: string; mid: Pt } | null;
  bezier(a: Pt, b: Pt): { d: string; mid: Pt };
  bounds(ids?: Iterable<Ulid>): Rect | null;
  query(r: Rect): readonly Ulid[];
  nearestPort(c: readonly PortCand[], p: Pt, r: number): PortCand | null;
  snap(v: number, on: boolean): number;
  forModel(m: GraphModel): Pick<Geom, 'shape' | 'pos' | 'box' | 'portPos'>;
};
export type Pool = {
  node(id: Ulid): HTMLDivElement;
  note(id: Ulid): HTMLDivElement;
  edge(id: Ulid): SVGGElement;
  has(kind: 'node' | 'note' | 'edge', id: Ulid): boolean;
  release(kind: 'node' | 'note' | 'edge', id: Ulid): void;
  switchScope(from: Scope, to: Scope): void;
  switchDoc(graphId: Ulid | null): void;
  dropDoc(graphId: Ulid): void;
};
export type LodApi = {
  level(): Lod;
  onChange(fn: (l: Lod) => void): () => void;
  visible(id: Ulid): boolean;
  culling(): boolean;
  onReveal(fn: (nodeIds: readonly Ulid[]) => void): () => void;
  pin(ids: Iterable<Ulid>): () => void;
};
export type NodeRunLook = {
  state: NodeState;
  last: boolean;
  pct?: number;
  text?: string;
  meta?: string;
  round?: { cur: number; max: number };
  approvalId?: Ulid;
  retry?: boolean;
};
export type NodeMark = 'selected' | 'marquee' | 'dragging' | 'ghost' | 'ghost-remove' | 'dim' | 'ref-newer';
export type NodeLayer = {
  sync(c: SceneChange): void;
  moveEl(id: Ulid): void;
  setRun(id: Ulid, r: NodeRunLook | null): void;
  setMark(id: Ulid, m: NodeMark, on: boolean): void;
  flash(id: Ulid, kind: 'focus' | 'model', times?: 1 | 2): void;
  repaintThumb(id: Ulid): void;
  renderInto(el: HTMLDivElement, rec: NodeRec, o: { ghost: true }): void;
  el(id: Ulid): HTMLDivElement | undefined;
};
export type EdgeLayer = {
  sync(c: SceneChange): void;
  updateFor(nodeIds: Iterable<Ulid>): void;
  ofNode(id: Ulid): readonly Ulid[];
  paintSelection(ids: ReadonlySet<Ulid>): void;
  setHover(id: Ulid | null): void;
  setRun(id: Ulid, look: 'idle' | 'done' | 'inactive'): void;
  setFlow(id: Ulid, on: boolean): void;
  setMark(id: Ulid, m: 'ghost' | 'ghost-remove', on: boolean): void;
  preview(a: Pt | null, b?: Pt, look?: 'free' | 'snap' | 'bad', cat?: Category): void;
};
export type PointerMode = 'idle' | 'pan' | 'drag' | 'marquee' | 'link' | 'control';
export type PointerApi = {
  mode(): PointerMode;
  cancel(): boolean;
  setTempPan(on: boolean): void;
  last(): Pt | null;
};
export type SelectionApi = {
  current(): CanvasSelection;
  set(s: Omit<CanvasSelection, 'scope'>): void;
  has(kind: 'node' | 'edge' | 'note', id: Ulid): boolean;
};
export type DragApi = {
  activeGroup(): Ulid | null;
  moveBy(ids: readonly Ulid[], dx: number, dy: number, o?: { groupId?: Ulid }): Promise<DispatchResult>;
};
export type LinkApi = {
  targets(from: PortRef): readonly { ref: PortRef; check: Precheck }[];
  connect(from: PortRef, to: PortRef, o?: { replacing?: Ulid }): Promise<DispatchResult>;
  disconnectPort(ref: PortRef, dir: 'in' | 'out'): Promise<DispatchResult>;
  firstFit(type: TypeRef, def: NodeDef, dir: 'in' | 'out'): string | null;
};
export type NestApi = {
  peek(nodeId: Ulid): void;
  closePeek(): boolean;
  peekOpen(): boolean;
  beforeSwitch(from: Scope, to: Scope): void;
  afterSwitch(from: Scope, to: Scope): void;
  docSwitched(): void;
  locate(t: { scope: Scope; nodes: readonly Ulid[] }): void;
};
export type ThumbPainter = {
  paint(
    cv: HTMLCanvasElement,
    src: { model: GraphModel; scope: Scope; live?: LiveRun | null },
    o: { mode: 'thumb' | 'mini' | 'card' | 'peek'; mark?: Ulid; view?: View },
  ): { s: number; ox: number; oy: number };
};

// —— K421 模块工厂注入（W.06.01 §4.4）；键的顺序即 W.06 §6.1 的组装顺序 ——
export type Disposable = { dispose?(): void };
export type ModuleFactory<T> = (ctx: EngineCtx) => T & Disposable;
export type ModuleFactories = {
  geom: ModuleFactory<Geom>;
  pool: ModuleFactory<Pool>;
  vp: ModuleFactory<ViewportApi>;
  lod: ModuleFactory<LodApi>;
  nodes: ModuleFactory<NodeLayer>;
  edges: ModuleFactory<EdgeLayer>;
  sel: ModuleFactory<SelectionApi>;
  drag: ModuleFactory<DragApi>;
  drop: ModuleFactory<Disposable>;
  link: ModuleFactory<LinkApi>;
  thumbs: ModuleFactory<ThumbPainter>;
  minimap: ModuleFactory<Disposable>;
  nest: ModuleFactory<NestApi>;
  ghost: ModuleFactory<{ sync(): void }>;
  runBridge: ModuleFactory<{ resync(): void }>;
  layout: ModuleFactory<Disposable>;
  keyboard: ModuleFactory<Disposable>;
  pointer: ModuleFactory<PointerApi>;
};
export const MODULE_ORDER: readonly (keyof ModuleFactories)[] = [
  'geom',
  'pool',
  'vp',
  'lod',
  'nodes',
  'edges',
  'sel',
  'drag',
  'drop',
  'link',
  'thumbs',
  'minimap',
  'nest',
  'ghost',
  'runBridge',
  'layout',
  'keyboard',
  'pointer',
];
