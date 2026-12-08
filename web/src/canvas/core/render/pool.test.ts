// W.06.06 DOM 池测试（jsdom，假时钟）。
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Ulid } from '@/lib/protocol';
import { createScene } from '../scene';
import type { EngineCtx } from '../types';
import { createPool, MAX_DETACHED, MAX_FREE } from './pool';

const id = (s: string) => s as unknown as Ulid;
const A = id('A'),
  B = id('B'),
  C = id('C'),
  X = id('X');

function setup() {
  const root = document.createElement('div');
  const scene = createScene(root, 'main', (k) => k);
  let t = 0;
  const ctx = { deps: { now: () => ++t }, scene } as unknown as EngineCtx;
  return { scene, pool: createPool(ctx) };
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('W.06.06 DOM 池', () => {
  it('W0606-T1 复用', () => {
    const { scene, pool } = setup();
    pool.switchDoc(id('G1'));
    const a = pool.node(A);
    expect(pool.node(A)).toBe(a);
    expect(pool.has('node', A)).toBe(true);
    expect(a.parentNode).toBe(scene.nodes);
    expect(a.getAttribute('data-node-id')).toBe('A');
    expect((a as unknown as { __hx?: unknown }).__hx).toEqual({ id: A, kind: 'node' });
    expect((pool.note(B) as unknown as { __hx?: unknown }).__hx).toEqual({ id: B, kind: 'note' });
    expect((pool.edge(C) as unknown as { __hx?: unknown }).__hx).toEqual({ id: C, kind: 'edge' });
  });

  it('W0606-T2 回收与再用', () => {
    const { scene, pool } = setup();
    pool.switchDoc(id('G1'));
    const a = pool.node(A) as HTMLDivElement & { __hxv?: unknown; __hx?: unknown };
    a.style.transform = 'translate3d(1px, 2px, 0)';
    a.setAttribute('aria-label', 'x');
    a.appendChild(document.createElement('span'));
    a.__hxv = { built: true };
    pool.release('node', A);
    expect(a.parentNode).toBeNull();
    expect(a.getAttribute('data-node-id')).toBeNull();
    expect(a.getAttribute('style')).toBeNull();
    expect(a.getAttribute('aria-label')).toBeNull();
    expect(a.childNodes.length).toBe(0);
    expect(a.__hxv).toBeUndefined();
    expect(a.__hx).toBeUndefined();
    expect(a.className).toBe('hx-node');
    expect(pool.has('node', A)).toBe(false);
    const b = pool.node(B);
    expect(b).toBe(a);
    expect(b.getAttribute('data-node-id')).toBe('B');
    expect(b.parentNode).toBe(scene.nodes);
  });

  it('W0606-T3 空闲上限', () => {
    const { pool } = setup();
    pool.switchDoc(id('G1'));
    const ids = Array.from({ length: 100 }, (_, i) => id(`n${String(i)}`));
    for (const n of ids) pool.node(n);
    for (const n of ids) pool.release('node', n);
    expect(pool.stats().free.node).toBe(MAX_FREE);
  });

  it('W0606-T4 换层保留', () => {
    const { scene, pool } = setup();
    pool.switchDoc(id('G1'));
    const els = [pool.node(A), pool.node(B), pool.node(C)];
    pool.switchScope('root', X);
    for (const el of els) expect(el.parentNode).toBeNull();
    expect(pool.stats().detached).toBe(3);
    pool.switchScope(X, 'root');
    const back = [...scene.nodes.children];
    expect(back.length).toBe(3);
    back.forEach((el, i) => {
      expect(el).toBe(els[i]);
    });
    expect(pool.node(A)).toBe(els[0]);
  });

  it('W0606-T5 层数上限', () => {
    const { pool } = setup();
    pool.switchDoc(id('G1'));
    pool.node(A);
    let prev: 'root' | Ulid = 'root';
    for (let i = 1; i <= 5; i++) {
      const s = id(`S${String(i)}`);
      pool.switchScope(prev, s);
      prev = s;
    }
    expect(pool.stats().scopes).toBe(5);
    pool.switchScope(prev, 'root');
    expect(pool.has('node', A)).toBe(false); // root 最早离开，已被丢弃
  });

  it('W0606-T6 总量上限', () => {
    const { pool } = setup();
    pool.switchDoc(id('G1'));
    const layers: [Ulid, number][] = [
      [id('L1'), 900],
      [id('L2'), 900],
      [id('L3'), 700],
    ];
    let prev: 'root' | Ulid = 'root';
    for (const [s, n] of layers) {
      pool.switchScope(prev, s);
      for (let i = 0; i < n; i++) pool.node(id(`${String(s)}-${String(i)}`));
      prev = s;
    }
    pool.switchScope(prev, id('L4'));
    const st = pool.stats();
    expect(st.detached).toBeLessThanOrEqual(MAX_DETACHED);
    expect(st.detached).toBe(1600); // 丢掉最旧的 L1（900）
    pool.switchScope(id('L4'), id('L1'));
    expect(pool.has('node', id('L1-0'))).toBe(false);
  });

  it('W0606-T7 换文档', () => {
    const { scene, pool } = setup();
    pool.switchDoc(id('GA'));
    const a = pool.node(A);
    pool.switchDoc(id('GB'));
    pool.node(B);
    expect(a.parentNode).toBeNull();
    expect(pool.has('node', A)).toBe(false);
    pool.switchDoc(id('GA'));
    expect(pool.node(A)).toBe(a);
    expect(a.parentNode).toBe(scene.nodes);
    expect(pool.has('node', B)).toBe(false);
  });

  it('W0606-T8 文档上限与 dropDoc', () => {
    const { pool } = setup();
    const kinds = ['node', 'note', 'edge'] as const;
    const ids = { node: A, note: B, edge: C } as const;
    const take = (k: (typeof kinds)[number]) =>
      k === 'node' ? pool.node(A) : k === 'note' ? pool.note(B) : pool.edge(C);
    const els = new Map<string, Record<(typeof kinds)[number], WeakRef<Element>>>();
    for (let i = 1; i <= 6; i++) {
      pool.switchDoc(id(`G${String(i)}`));
      els.set(`G${String(i)}`, {
        node: new WeakRef(take('node')),
        note: new WeakRef(take('note')),
        edge: new WeakRef(take('edge')),
      });
    }
    expect(pool.stats().docs).toBe(5);
    pool.dropDoc(id('G2'));
    expect(pool.stats().docs).toBe(4);
    // 重新打开 G2：在取元素之前，每个 kind/id 在 Map 里都找不到
    pool.switchDoc(id('G2'));
    for (const k of kinds) expect(pool.has(k, ids[k])).toBe(false);
    for (const k of kinds) expect(take(k)).not.toBe(els.get('G2')?.[k].deref());
    // G1 超过上限被丢弃：同样找不到
    pool.switchDoc(id('G1'));
    for (const k of kinds) expect(pool.has(k, ids[k])).toBe(false);
    for (const k of kinds) expect(take(k)).not.toBe(els.get('G1')?.[k].deref());
  });

  it('W0606-T9 无监听', () => {
    const { pool } = setup();
    const spy = vi.spyOn(EventTarget.prototype, 'addEventListener');
    pool.switchDoc(id('G1'));
    pool.node(A);
    pool.note(B);
    pool.edge(C);
    pool.switchScope('root', X);
    pool.switchScope(X, 'root');
    pool.release('node', A);
    pool.node(X);
    expect(spy).not.toHaveBeenCalled();
  });
});
