// W.06.01 §4.2、§6.5：帧调度器。所有 DOM 写入按 PHASES 顺序在 rAF 里执行；空闲时不申请帧（U.17-R3）。
import type { Frame, FramePhase } from './types';

export const PHASES: readonly FramePhase[] = [
  'input',
  'view',
  'struct',
  'patch',
  'run',
  'geom',
  'cull',
  'overlay',
];

type Task = () => void;

// 性能构建（W.11 §4.2）。构建时 Vite define 替换为常量，生产包里整段去掉；
// 测试环境没有 define，用 typeof 防止 ReferenceError。
const perfOn = (): boolean => typeof __HX_PERF__ !== 'undefined' && __HX_PERF__;

export function createFrame(o: {
  raf: (cb: FrameRequestCallback) => number;
  caf: (h: number) => void;
  onError: (phase: FramePhase, err: unknown) => void;
}): Frame & { flushNow(): void; dispose(): void } {
  const queues = new Map<FramePhase, Set<Task>>(PHASES.map((p) => [p, new Set<Task>()]));
  const next = new Map<FramePhase, Set<Task>>(PHASES.map((p) => [p, new Set<Task>()]));
  const done = new Map<FramePhase, Set<Task>>(PHASES.map((p) => [p, new Set<Task>()]));
  let handle: number | null = null;
  let running = -1; // 正在执行的阶段下标；-1 = 不在帧内
  let disposed = false;

  const q = (m: Map<FramePhase, Set<Task>>, p: FramePhase): Set<Task> => m.get(p) as Set<Task>;

  function schedule(): void {
    if (handle !== null || disposed) return;
    handle = o.raf(() => {
      handle = null;
      run();
    });
  }

  function hasPending(): boolean {
    for (const p of PHASES) if (q(queues, p).size > 0) return true;
    return false;
  }

  function run(): void {
    if (disposed) return;
    for (let i = 0; i < PHASES.length; i++) {
      const phase = PHASES[i] as FramePhase;
      running = i;
      const set = q(queues, phase);
      const ran = q(done, phase);
      const marked = set.size > 0 && perfOn();
      if (marked) performance.mark(`hx:frame:${phase}:s`);
      while (set.size > 0) {
        const task = set.values().next().value as Task;
        set.delete(task);
        if (ran.has(task)) {
          q(next, phase).add(task); // 同一任务同一帧最多一次
          continue;
        }
        ran.add(task);
        try {
          task();
        } catch (err) {
          o.onError(phase, err);
        }
      }
      if (marked) performance.mark(`hx:frame:${phase}:e`);
    }
    if (perfOn()) performance.mark('hx:frame:end');
    running = -1;
    for (const p of PHASES) {
      q(done, p).clear();
      const n = q(next, p);
      for (const t of n) q(queues, p).add(t);
      n.clear();
    }
    if (hasPending()) schedule();
  }

  return {
    request(phase, task) {
      if (disposed) return;
      const idx = PHASES.indexOf(phase);
      if (running >= 0 && idx < running) {
        q(next, phase).add(task); // 更早的阶段 → 下一帧
        return;
      }
      q(queues, phase).add(task);
      if (running < 0) schedule();
    },
    flushNow() {
      if (disposed || running >= 0) return;
      if (handle !== null) {
        o.caf(handle);
        handle = null;
      }
      run();
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      if (handle !== null) o.caf(handle);
      handle = null;
      for (const m of [queues, next, done]) for (const s of m.values()) s.clear();
    },
  };
}
