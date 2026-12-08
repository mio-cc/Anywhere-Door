// W.06.01 §4.2、§8：引擎事件分发。监听函数抛错只记录，不影响其他监听者和引擎。
export function createEmitter<E extends Record<string, unknown>>(): {
  on<K extends keyof E>(k: K, fn: (p: E[K]) => void): () => void;
  emit<K extends keyof E>(k: K, p: E[K]): void;
  clear(): void;
} {
  const map = new Map<keyof E, Set<(p: never) => void>>();
  return {
    on(k, fn) {
      let set = map.get(k);
      if (!set) {
        set = new Set();
        map.set(k, set);
      }
      const f = fn as (p: never) => void;
      set.add(f);
      return () => {
        map.get(k)?.delete(f);
      };
    },
    emit(k, p) {
      const set = map.get(k);
      if (!set) return;
      for (const fn of [...set]) {
        try {
          (fn as (p: E[typeof k]) => void)(p);
        } catch (err) {
          console.error('[canvas]', String(k), err);
        }
      }
    },
    clear() {
      map.clear();
    },
  };
}
