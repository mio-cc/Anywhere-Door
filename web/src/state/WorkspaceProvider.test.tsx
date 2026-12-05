// @vitest-environment jsdom
// 原因（W.12 §6.2）：W0305-PROVIDER 需要 document 渲染 React 组件树。
import { act, type JSX } from 'react';
import { createRoot } from 'react-dom/client';
import { describe, expect, it, vi } from 'vitest';
import { createStore } from 'zustand/vanilla';
import { useCanvasStores, useSessionStore } from './hooks';
import type { AppStores, CanvasStores } from './types';
import type { SessionWorkspace } from './workspace';
import { AppStoresProvider, WorkspaceProvider } from './WorkspaceProvider';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function fakeWs(id: string): SessionWorkspace {
  const canvas = { selectionKey: id } as unknown as CanvasStores;
  const st = createStore(() => ({ status: 'ready' }));
  return { sessionId: id, state: st, canvas: () => canvas } as unknown as SessionWorkspace;
}

describe('W.03.05 Provider 与 hook', () => {
  it('W0305-PROVIDER 当前工作区切换时换 Context；工作区不变时引用稳定；eq 相等不重渲染', () => {
    let cur: SessionWorkspace | null = fakeWs('A');
    const subs = new Set<(w: SessionWorkspace | null) => void>();
    const session = createStore(() => ({ list: { items: [1, 2] }, n: 0 }));
    const stores = {
      workspaces: {
        current: () => cur,
        subscribe: (fn: (w: SessionWorkspace | null) => void) => (subs.add(fn), () => subs.delete(fn)),
      },
      session,
    } as unknown as AppStores;
    const seen: CanvasStores[] = [];
    const renders = vi.fn();
    function Probe(): JSX.Element {
      seen.push(useCanvasStores());
      useSessionStore(
        (s) => (s as unknown as { list: { items: number[] } }).list.items.map((x) => x),
        (a, b) => a.length === b.length && a.every((x, i) => x === b[i]),
      );
      renders();
      return <span />;
    }
    const el = document.createElement('div');
    const root = createRoot(el);
    act(() => {
      root.render(
        <AppStoresProvider stores={stores}>
          <WorkspaceProvider>
            <Probe />
          </WorkspaceProvider>
        </AppStoresProvider>,
      );
    });
    const first = seen[seen.length - 1];
    expect((first as unknown as { selectionKey: string }).selectionKey).toBe('A');
    const before = renders.mock.calls.length;
    act(() => {
      session.setState({ n: 1 });
    });
    expect(renders.mock.calls.length).toBe(before);
    expect(seen[seen.length - 1]).toBe(first);
    act(() => {
      cur = fakeWs('B');
      for (const fn of subs) fn(cur);
    });
    expect((seen[seen.length - 1] as unknown as { selectionKey: string }).selectionKey).toBe('B');
    act(() => {
      root.unmount();
    });
  });
});
