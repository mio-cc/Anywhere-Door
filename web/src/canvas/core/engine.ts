// W.06.01 §6.2–§6.7：画布引擎的构造、绑定文档、换层编排、store 接线、错误隔离与销毁。
// 各模块经 modules 注入（K421）；未注入的模块为空，调用前一律判空。
import type { Ulid } from '@/lib/protocol';
import type { Scope } from '@/state/types';
import { ZOOM_MAX, ZOOM_MIN, type View } from '@/state/viewStore';
import { canvasReadonly } from '@/state/uiStore';
import type { GraphChange } from '@/state/graphStore';
import { createEmitter } from './emitter';
import { createFrame } from './frame';
import { createScene } from './scene';
import {
  MODULE_ORDER,
  type BoundDoc,
  type Disposable,
  type EngineCommands,
  type EngineCtx,
  type EngineDeps,
  type EngineEvents,
  type FramePhase,
  type ModuleFactories,
  type Pt,
  type SceneChange,
} from './types';

const ERROR_LOG_MS = 60_000; // §8：同一阶段每 60 秒最多记一次
const BROKEN_AFTER = 3; // §8：连续 3 帧抛错 → is-broken
const NONE: ReadonlySet<Ulid> = new Set();

type Extra = {
  drop?: Disposable;
  minimap?: Disposable;
  ghost?: { sync(): void } & Disposable;
  runBridge?: { resync(): void } & Disposable;
  layout?: Disposable;
  keyboard?: Disposable;
};

function emptyChange(): SceneChange {
  return { full: false, nodes: new Set(), edges: new Set(), notes: new Set(), structure: false };
}

function isDev(): boolean {
  try {
    return import.meta.env.DEV;
  } catch {
    return false;
  }
}

export class CanvasEngine {
  readonly events: { on<K extends keyof EngineEvents>(k: K, fn: (p: EngineEvents[K]) => void): () => void };
  readonly cmd: EngineCommands;

  private readonly root: HTMLDivElement;
  private readonly deps: EngineDeps;
  private readonly scene: ReturnType<typeof createScene>;
  private readonly frame: ReturnType<typeof createFrame>;
  private readonly emitter = createEmitter<EngineEvents>();
  private readonly ctx: EngineCtx;
  private readonly extra: Extra = {};
  private readonly disposers: { key: string; inst: Disposable }[] = [];
  private readonly appUnsubs: (() => void)[] = [];
  private docUnsubs: (() => void)[] = [];
  private doc: BoundDoc | null = null;
  private bindCount = 0;
  private waitingReady = false;
  private pending: SceneChange = emptyChange();
  private size = { w: 0, h: 0 };
  private ro: ResizeObserver | null = null;
  private destroyed = false;
  private readonly lastLog = new Map<FramePhase, number>();
  private errThisFrame = false;
  private errStreak = 0;

  constructor(root: HTMLDivElement, deps: EngineDeps, modules?: Partial<ModuleFactories>) {
    // §6.2 第 1 步
    if (isDev() && (!(root instanceof HTMLDivElement) || root.childNodes.length > 0)) {
      throw new Error('[canvas] root must be an empty div');
    }
    this.root = root;
    this.deps = deps;
    // 第 2 步
    this.scene = createScene(root, deps.kind, deps.t);
    // 第 3 步
    const raf = deps.raf ?? ((cb: FrameRequestCallback) => window.requestAnimationFrame(cb));
    const caf =
      deps.caf ??
      ((h: number) => {
        window.cancelAnimationFrame(h);
      });
    this.frame = createFrame({
      raf,
      caf,
      onError: (p, e) => {
        this.onFrameError(p, e);
      },
    });

    const ctx: EngineCtx = {
      deps,
      scene: this.scene,
      frame: this.frame,
      emit: (k, p) => {
        this.emitter.emit(k, p);
      },
      doc: () => this.doc,
      model: () => this.doc?.stores.graph.getState().model ?? null,
      scope: () => this.doc?.stores.view.getState().scope ?? 'root',
      view: () => this.doc?.stores.view.getState().view ?? { x: 0, y: 0, k: 1 },
      viewport: () => this.size,
      toWorld: (s) => {
        const v = ctx.view();
        return { x: (s.x - v.x) / v.k, y: (s.y - v.y) / v.k };
      },
      toScreen: (w) => {
        const v = ctx.view();
        return { x: w.x * v.k + v.x, y: w.y * v.k + v.y };
      },
      readonly: () => this.isReadonly(),
      live: new Map<Ulid, Pt>(),
    };
    this.ctx = ctx;

    // 第 4 步：按 W.06 §6.1 组装，dispose 依次压栈
    for (const key of MODULE_ORDER) {
      const make = modules?.[key] as ((c: EngineCtx) => Disposable) | undefined;
      if (!make) continue;
      const inst = make(ctx);
      (key in ctxKeys ? (ctx as Record<string, unknown>) : (this.extra as Record<string, unknown>))[key] =
        inst;
      this.disposers.push({ key, inst });
    }

    if (typeof ResizeObserver !== 'undefined') {
      this.ro = new ResizeObserver((es) => {
        const r = es[es.length - 1]?.contentRect;
        if (r) this.size = { w: r.width, h: r.height };
      });
      this.ro.observe(root);
    }

    // 第 5 步：应用级订阅
    this.watch(
      deps.ui,
      (s) => s.tool,
      (tool) => {
        this.frame.request('overlay', () => {
          this.root.setAttribute('data-tool', tool);
        });
      },
    );
    this.watch(
      deps.ui,
      (s) => canvasReadonly(s),
      () => {
        this.syncReadonlyClass();
      },
    );
    this.watch(
      deps.ui,
      (s) => s.layout.fitInsets,
      () => undefined,
    );
    this.watch(
      deps.catalog,
      (s) => s.defs?.registryHash ?? null,
      () => {
        this.requestFull();
      },
    );
    this.watch(
      deps.catalog,
      (s) => s.libSigs,
      () => {
        this.requestFull();
      },
    );
    this.appUnsubs.push(deps.theme.subscribe(() => undefined));

    // 第 6 步
    this.root.classList.add('is-empty');
    this.syncReadonlyClass();

    this.events = {
      on: (k, fn) => this.emitter.on(k, fn),
    };
    this.cmd = this.makeCommands();
  }

  // —— §6.3 bind ——
  /** 当前绑定的文档（只读）；CanvasOverlays 的 hovercard 取 origin、history、ops 用（K433） */
  boundDoc(): BoundDoc | null {
    return this.doc;
  }

  bind(doc: BoundDoc | null): void {
    if (this.destroyed) return;
    if (doc !== null && this.doc !== null && doc.stores === this.doc.stores) return;
    this.unsubDoc();
    if (doc === null) {
      this.doc = null;
      this.ctx.pool?.switchDoc(null);
      this.setState('is-empty');
      this.syncReadonlyClass();
      return;
    }
    this.doc = doc;
    const { stores } = doc;
    this.ctx.pool?.switchDoc(stores.graph.getState().graphId);
    this.syncReadonlyClass();
    // ③ 订阅
    this.docUnsubs.push(
      stores.graph.subscribe((s, prev) => {
        if (s.status !== prev.status) this.onStatus();
        if (s.change !== prev.change && s.status === 'ready' && !this.waitingReady) this.onChange(s.change);
      }),
    );
    this.docUnsubs.push(
      stores.view.subscribe((s, prev) => {
        if (s.scope !== prev.scope) this.switchScope(prev.scope, s.scope);
        else if (s.view !== prev.view && s.view !== this.lastApplied) this.ctx.vp?.apply(s.view);
      }),
    );
    const key = stores.selectionKey;
    if (key !== null)
      this.watch(
        this.deps.ui,
        (s) => s.selections.get(key),
        () => {
          this.requestFull();
        },
        this.docUnsubs,
      );
    const first = this.bindCount === 0;
    this.bindCount++;
    // ④
    if (stores.graph.getState().status !== 'ready') {
      this.waitingReady = true;
      this.onStatus();
      return;
    }
    this.finishBind(first);
  }

  dropDoc(graphId: Ulid): void {
    if (this.destroyed) return;
    this.ctx.pool?.dropDoc(graphId);
  }

  // —— §6.7 ——
  destroy(): void {
    if (this.destroyed) return;
    this.destroyed = true;
    this.frame.dispose();
    for (let i = this.disposers.length - 1; i >= 0; i--) {
      const d = this.disposers[i];
      try {
        d?.inst.dispose?.();
      } catch (err) {
        console.error('[canvas]', d?.key, err);
      }
    }
    this.disposers.length = 0;
    const ctxRec = this.ctx as Record<string, unknown>;
    const extraRec = this.extra as Record<string, unknown>;
    for (const k of MODULE_ORDER) {
      ctxRec[k] = undefined;
      extraRec[k] = undefined;
    }
    this.unsubDoc();
    for (const u of this.appUnsubs.splice(0)) u();
    this.emitter.clear();
    this.ro?.disconnect();
    this.ro = null;
    this.doc = null;
    this.ctx.live.clear();
    this.scene.dispose();
  }

  // —— 内部 ——
  private lastApplied: View | null = null;

  private finishBind(first: boolean): void {
    const doc = this.doc;
    if (!doc) return;
    this.setState(null);
    this.pending = emptyChange();
    this.frame.request('struct', this.fullSyncTask);
    // ⑥ 视图
    const vs = doc.stores.view.getState();
    if (vs.needsFit) {
      void this.cmd.fit({ animate: false }).then((v) => {
        if (this.doc === doc) doc.stores.view.actions.markFitted(v);
        this.syncLod();
      });
    } else {
      this.applyView(vs.view);
      this.syncLod();
    }
    // ⑦
    if (!first) this.ctx.nest?.docSwitched();
    // ⑧
    this.emitter.emit('ready', { scope: vs.scope });
  }

  private onStatus(): void {
    const doc = this.doc;
    if (!doc) return;
    const st = doc.stores.graph.getState().status;
    if (st === 'loading') {
      this.setState('is-loading');
      return;
    }
    if (st === 'error') {
      this.setState('is-error');
      return;
    }
    if (this.waitingReady) {
      this.waitingReady = false;
      this.finishBind(this.bindCount <= 1);
      return;
    }
    this.setState(null);
  }

  // §6.6
  private onChange(c: GraphChange): void {
    if (c.full) {
      this.pending = { ...this.pending, full: true };
    } else {
      const model = this.ctx.model();
      const cur = this.ctx.scope();
      const skip = c.groupId !== undefined && c.groupId === this.ctx.drag?.activeGroup();
      const inScope = <T extends { scope: Scope }>(
        m: ReadonlyMap<Ulid, T> | undefined,
        id: Ulid,
      ): boolean => {
        const r = m?.get(id);
        return r === undefined || r.scope === cur;
      };
      const nodes = new Set(this.pending.nodes);
      const edges = new Set(this.pending.edges);
      const notes = new Set(this.pending.notes);
      for (const id of c.nodes)
        if (inScope(model?.nodes, id) && !(skip && this.ctx.live.has(id))) nodes.add(id);
      for (const id of c.edges) if (inScope(model?.edges, id)) edges.add(id);
      for (const id of c.notes) if (inScope(model?.notes, id)) notes.add(id);
      let structure = this.pending.structure;
      for (const s of c.scopes) {
        if (s === cur) structure = true;
        else if (s !== 'root') {
          const n = model?.nodes.get(s);
          if (n?.isContainer === true && n.scope === cur) nodes.add(s);
        }
      }
      this.pending = { full: this.pending.full, nodes, edges, notes, structure };
      if (c.source === 'remote' && (c.actor as { kind?: string } | undefined)?.kind === 'model') {
        for (const id of nodes) this.ctx.nodes?.flash(id, 'model');
      }
    }
    this.frame.request('struct', this.flushChangeTask);
  }

  private readonly flushChangeTask = (): void => {
    const p = this.pending;
    this.pending = emptyChange();
    if (!this.doc) return;
    const c: SceneChange = p.full
      ? { full: true, nodes: NONE, edges: NONE, notes: NONE, structure: true }
      : p;
    this.ctx.nodes?.sync(c);
    this.ctx.edges?.sync(c);
  };

  private readonly fullSyncTask = (): void => {
    this.pending = emptyChange();
    if (this.doc) {
      const c: SceneChange = { full: true, nodes: NONE, edges: NONE, notes: NONE, structure: true };
      this.ctx.nodes?.sync(c);
      this.ctx.edges?.sync(c);
      this.extra.runBridge?.resync();
      this.extra.ghost?.sync();
    }
    this.frame.request('overlay', this.tailCheckTask);
  };

  // §6.4：第 2 步在 struct 阶段，第 3 步在 view 阶段之前算好
  private switchScope(from: Scope, to: Scope): void {
    this.ctx.nest?.beforeSwitch(from, to);
    this.frame.request('struct', () => {
      const doc = this.doc;
      if (!doc) return;
      this.ctx.pool?.switchScope(from, to);
      this.fullSyncTask();
      const vs = doc.stores.view.getState();
      if (vs.needsFit) {
        void this.cmd.fit({ animate: false }).then((v) => {
          if (this.doc === doc) doc.stores.view.actions.markFitted(v);
          this.syncLod();
        });
      } else {
        this.applyView(vs.view);
        this.syncLod();
      }
      this.ctx.nest?.afterSwitch(from, to);
    });
  }

  // K452：bind / 换层 / fit 完成后立即按当前 k 设 LOD 级别并重算裁剪（W.06.05 §6.1）
  private syncLod(): void {
    const lod = this.ctx.lod as { sync?: () => void } | undefined;
    lod?.sync?.();
  }

  private applyView(v: View): void {
    this.lastApplied = v;
    this.ctx.vp?.apply(v);
  }

  private requestFull(): void {
    if (!this.doc) return;
    this.frame.request('struct', this.fullSyncTask);
  }

  // W.06-R9、§8
  private onFrameError(phase: FramePhase, err: unknown): void {
    const now = (this.deps.now ?? Date.now)();
    const last = this.lastLog.get(phase);
    if (last === undefined || now - last >= ERROR_LOG_MS) {
      this.lastLog.set(phase, now);
      console.error('[canvas]', phase, err);
    }
    this.errThisFrame = true;
    this.frame.request('overlay', this.tailCheckTask);
  }

  private readonly tailCheckTask = (): void => {
    if (this.errThisFrame) {
      this.errThisFrame = false;
      this.errStreak++;
      if (this.errStreak >= BROKEN_AFTER) {
        this.root.classList.add('is-broken');
        return;
      }
      this.frame.request('struct', this.fullSyncTask); // 更早阶段 → 下一帧
    } else {
      this.errStreak = 0;
    }
  };

  private isReadonly(): boolean {
    const d = this.deps;
    if (d.kind === 'replay' || d.kind === 'library') return true;
    if (canvasReadonly(d.ui.getState())) return true;
    const doc = this.doc;
    if (!doc) return true;
    return doc.stores.readonly || doc.ops === null;
  }

  private syncReadonlyClass(): void {
    this.root.classList.toggle('is-readonly', this.isReadonly());
  }

  private setState(cls: 'is-empty' | 'is-loading' | 'is-error' | null): void {
    for (const c of ['is-empty', 'is-loading', 'is-error']) this.root.classList.toggle(c, c === cls);
  }

  private unsubDoc(): void {
    for (const u of this.docUnsubs.splice(0)) u();
    this.waitingReady = false;
  }

  private watch<S, T>(
    store: { getState(): S; subscribe(fn: (s: S, p: S) => void): () => void },
    sel: (s: S) => T,
    fn: (v: T) => void,
    into: (() => void)[] = this.appUnsubs,
  ): void {
    let prev = sel(store.getState());
    into.push(
      store.subscribe((s) => {
        const v = sel(s);
        if (Object.is(v, prev)) return;
        prev = v;
        fn(v);
      }),
    );
  }

  private makeCommands(): EngineCommands {
    const guard = (): boolean => {
      if (!this.destroyed) return true;
      if (isDev()) throw new Error('[canvas] engine destroyed');
      return false;
    };
    const notImpl = (): Promise<never> =>
      Promise.reject(new Error(this.isReadonly() ? 'canvas.readonly' : 'canvas.unavailable'));
    const fitTo = (ids: Iterable<Ulid> | undefined, animate: boolean): Promise<View> => {
      const cur = this.ctx.view();
      const b = this.ctx.geom?.bounds(ids);
      const { w, h } = this.size;
      if (!b || w <= 0 || h <= 0) return Promise.resolve(cur);
      const ins = this.deps.ui.getState().layout.fitInsets;
      const aw = Math.max(1, w - ins.left - ins.right);
      const ah = Math.max(1, h - ins.top - ins.bottom);
      const k = Math.min(
        ZOOM_MAX,
        Math.max(ZOOM_MIN, Math.min(aw / Math.max(1, b.w), ah / Math.max(1, b.h), 1)),
      );
      const v: View = {
        k,
        x: ins.left + (aw - b.w * k) / 2 - b.x * k,
        y: ins.top + (ah - b.h * k) / 2 - b.y * k,
      };
      // K456：动画与立即 fit 的完成路径都同步 LOD
      if (animate && this.ctx.vp && !this.deps.theme.reducedMotion())
        return this.ctx.vp.animateTo(v).then((r) => {
          this.syncLod();
          return r;
        });
      this.applyView(v);
      this.syncLod();
      return Promise.resolve(v);
    };
    return {
      fit: (o) => (guard() ? fitTo(undefined, o?.animate !== false) : Promise.resolve(this.ctx.view())),
      focusNodes: (ids, o) => (guard() ? fitTo(ids, o?.animate !== false) : Promise.resolve(this.ctx.view())),
      zoomBy: (f) => {
        if (!guard()) return;
        const { w, h } = this.size;
        this.ctx.vp?.zoomAt({ x: w / 2, y: h / 2 }, f);
      },
      addNode: () => (guard() ? notImpl() : notImpl()),
      addNote: () => (guard() ? notImpl() : notImpl()),
      tidy: () => (guard() ? notImpl() : notImpl()),
      locate: (t) => {
        if (guard()) this.ctx.nest?.locate(t);
      },
      highlight: (ids, kind) => {
        if (!guard()) return;
        for (const id of ids) this.ctx.nodes?.flash(id, kind === 'model' ? 'model' : 'focus');
      },
      peek: (id) => {
        if (guard()) this.ctx.nest?.peek(id);
      },
      closePeek: () => {
        if (guard()) this.ctx.nest?.closePeek();
      },
      // K433：只把 host 转交已注入的 minimap / nest；目标模块未注入或没有挂载能力时返回空解除函数，
      // 不在 host 下创建临时子元素。当前 W.06 §4.4 的 minimap（Disposable）、NestApi 都没有挂载方法。
      mountSlot: () => {
        guard();
        return () => undefined;
      },
      exec: () => Promise.resolve(guard() && false),
    };
  }
}

// EngineCtx 上的模块字段；其余模块只保存在引擎内部（W.06.01 §4.4、K421）
const ctxKeys: Readonly<Record<string, true>> = {
  vp: true,
  geom: true,
  pool: true,
  lod: true,
  nodes: true,
  edges: true,
  pointer: true,
  sel: true,
  drag: true,
  link: true,
  nest: true,
  thumbs: true,
};
