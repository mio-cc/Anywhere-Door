// W0601-T11 事件转发 + §4.1 React 接口（vitest + jsdom，假 store、假引擎）
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act } from 'react';
import { createRoot } from 'react-dom/client';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const render = (ui: React.ReactElement) => {
  const host = document.createElement('div');
  document.body.appendChild(host);
  const r = createRoot(host);
  act(() => {
    r.render(ui);
  });
  return { r, host };
};

const handlers = new Map<string, Set<(p: unknown) => void>>();
const fire = (k: string, p: unknown) => {
  act(() => {
    handlers.get(k)?.forEach((f) => {
      f(p);
    });
  });
};
const bound: unknown[] = [];
const CMD = { tag: 'cmd' };
const engines: unknown[] = [];
const overlayEngines: unknown[] = [];
vi.mock('./core/engine', () => ({
  CanvasEngine: class {
    constructor() {
      engines.push(this);
    }
    cmd = CMD;
    events = {
      on(k: string, fn: (p: unknown) => void) {
        if (!handlers.has(k)) handlers.set(k, new Set());
        handlers.get(k)!.add(fn);
        return () => handlers.get(k)?.delete(fn);
      },
    };
    bind(d: unknown) {
      bound.push(d);
    }
    dropDoc() {}
    destroy() {}
  },
}));
const enterLayer = vi.fn();
const leaveTo = vi.fn();
vi.mock('@/routes/nav', () => ({ useNav: () => ({ enterLayer, leaveTo }) }));
const resolveApproval = vi.fn(() => Promise.resolve(undefined));
const store = <T,>(s: T) => ({ getState: () => s, subscribe: () => () => undefined });
vi.mock('@/state/hooks', () => ({
  useAppStores: () => ({
    ui: store({}),
    catalog: store({ models: [] }),
    hub: { ...store({ connections: { items: [] }, rolecards: { items: [] } }), actions: { load: vi.fn() } },
    session: { ...store({}), actions: { resolveApproval } },
    workspaces: { current: () => null },
  }),
}));
vi.mock('@/ops/useOps', () => ({ opsFor: () => null }));
vi.mock('./CanvasOverlays', () => ({
  CanvasOverlays: (p: { engine: unknown }) => {
    overlayEngines.push(p.engine);
    return null;
  },
}));
vi.mock('@floating-ui/dom', () => ({
  computePosition: vi.fn().mockResolvedValue({ x: 0, y: 0, placement: 'bottom-start' }),
  autoUpdate: vi.fn((_r: unknown, _f: unknown, u: () => void) => {
    u();
    return vi.fn();
  }),
  offset: vi.fn((n: number) => ({ name: 'offset', n })),
  flip: vi.fn((o: unknown) => ({ name: 'flip', o })),
  shift: vi.fn((o: unknown) => ({ name: 'shift', o })),
  size: vi.fn((o: unknown) => ({ name: 'size', o })),
}));

import { fakeEnv } from '@tests/kit';
import { UiEnvProvider } from '@/components/ui/overlay/UiEnv';
import type { CanvasOverlays as CanvasOverlaysT } from './CanvasOverlays';
import { CanvasStoresContext } from '@/state/WorkspaceProvider';
import { Canvas, CanvasProvider, useCanvasCommands, useCanvasEvent } from './Canvas';

const mkStores = () => {
  const live = { stateOf: (id: string) => (id === 'n1' ? { approvalId: 'ap1' } : undefined) };
  return { graph: store({ graphId: 'g1' }), run: { ...store({}), live } } as never;
};

beforeEach(() => {
  handlers.clear();
  bound.length = 0;
  engines.length = 0;
  overlayEngines.length = 0;
  vi.clearAllMocks();
});

describe('W0601-T11 事件转发', () => {
  it('nav.enter → enterLayer 一次；approve → resolveApproval 收到 live 的 approvalId', () => {
    render(<Canvas kind="main" stores={mkStores()} />);
    fire('nav.enter', { containerId: 'c1' });
    expect(enterLayer).toHaveBeenCalledTimes(1);
    expect(enterLayer).toHaveBeenCalledWith('c1');
    fire('node.action', { nodeId: 'n1', act: 'approve' });
    expect(resolveApproval).toHaveBeenCalledWith('ap1', { outcome: 'approve' });
    fire('node.action', { nodeId: 'n1', act: 'rerun' });
    expect(resolveApproval).toHaveBeenCalledTimes(1);
  });
});

describe('W.06.01 §4.1 React 接口', () => {
  it('kind / stores 缺省：取 Context 的 stores 绑定；className 附加到根', () => {
    const stores = mkStores();
    const { host } = render(
      <CanvasStoresContext.Provider value={stores}>
        <Canvas className="extra" />
      </CanvasStoresContext.Provider>,
    );
    const el = host.querySelector('.hx-canvas');
    expect(el?.classList.contains('extra')).toBe(true);
    expect(bound.at(-1)).toEqual({ stores, ops: null });
  });

  it('stores 显式为 null → bind(null)；无 Provider 不抛错', () => {
    render(<Canvas stores={null} />);
    expect(bound.at(-1)).toBeNull();
  });

  it('CanvasProvider：useCanvasCommands 拿到主画布命令；useCanvasEvent 收到事件', () => {
    const seen: unknown[] = [];
    const got = vi.fn();
    function Probe() {
      seen.push(useCanvasCommands());
      useCanvasEvent('nav.leave', got);
      return null;
    }
    render(
      <CanvasProvider>
        <Canvas stores={mkStores()} />
        <Probe />
      </CanvasProvider>,
    );
    expect(seen[0]).toBeNull();
    expect(seen.at(-1)).toBe(CMD);
    fire('nav.leave', { to: 'root' });
    expect(got).toHaveBeenCalledWith({ to: 'root' });
    expect(leaveTo).toHaveBeenCalledWith('root');
  });

  it('非主画布不登记到 CanvasProvider', () => {
    const seen: unknown[] = [];
    function Probe() {
      seen.push(useCanvasCommands());
      return null;
    }
    render(
      <CanvasProvider>
        <Canvas kind="replay" stores={mkStores()} />
        <Probe />
      </CanvasProvider>,
    );
    expect(seen.at(-1)).toBeNull();
  });

  describe('W0601-T14 React 接口清理', () => {
    it('主画布卸载后 useCanvasCommands 回到 null', () => {
      const seen: unknown[] = [];
      function Probe() {
        seen.push(useCanvasCommands());
        return null;
      }
      const stores = mkStores();
      const ui = (show: boolean) => (
        <CanvasProvider>
          {show ? <Canvas stores={stores} /> : null}
          <Probe />
        </CanvasProvider>
      );
      const { r } = render(ui(true));
      expect(seen.at(-1)).toBe(CMD);
      act(() => {
        r.render(ui(false));
      });
      expect(seen.at(-1)).toBeNull();
    });

    it('useCanvasEvent 卸载时退订', () => {
      const got = vi.fn();
      function Probe() {
        useCanvasEvent('popover.select', got);
        return null;
      }
      const stores = mkStores();
      const ui = (show: boolean) => (
        <CanvasProvider>
          <Canvas stores={stores} />
          {show ? <Probe /> : null}
        </CanvasProvider>
      );
      const { r } = render(ui(true));
      // CanvasOverlays 已被替换为假组件，popover.select 只有 Probe 订阅
      expect(handlers.get('popover.select')?.size).toBe(1);
      act(() => {
        r.render(ui(false));
      });
      expect(handlers.get('popover.select')?.size ?? 0).toBe(0);
      fire('popover.select', { key: 'k' });
      expect(got).not.toHaveBeenCalled();
    });

    it('无 WorkspaceProvider、显式 stores → bind 收到该对象', () => {
      const stores = mkStores();
      render(<Canvas stores={stores} />);
      expect(bound.at(-1)).toEqual({ stores, ops: null });
      expect((bound.at(-1) as { stores: unknown }).stores).toBe(stores);
    });

    it('CanvasOverlays 收到同一个 engine', () => {
      render(<Canvas stores={mkStores()} />);
      expect(engines).toHaveLength(1);
      expect(overlayEngines.length).toBeGreaterThan(0);
      expect(overlayEngines.every((e) => e === engines[0])).toBe(true);
    });
  });
});

// W.06.01 §6.8 hovercard（K433，Q67 ③）：绕过 mock 测真实 CanvasOverlays
describe('W.06.01 §6.8 hovercard', () => {
  const envs: { cleanup: () => void }[] = [];
  afterEach(() => {
    envs.splice(0).forEach((e) => {
      e.cleanup();
    });
  });
  const open = async (o: { ts?: string; touched: string[] }) => {
    const real = await vi.importActual<{ CanvasOverlays: typeof CanvasOverlaysT }>('./CanvasOverlays');
    const fe = fakeEnv({ reducedMotion: true });
    envs.push(fe);
    const hs = new Map<string, Set<(p: unknown) => void>>();
    const locate = vi.fn();
    const revertOp = vi.fn(() => Promise.resolve({ status: 'done', touched: o.touched }));
    const items = o.ts ? [{ op: { id: 'op1', ts: o.ts } }] : [];
    const origin = { opId: 'op1', reason: 'r1', actor: { kind: 'ai', id: 'a1' } };
    const doc = {
      stores: { graph: store({ model: { nodes: new Map([['n1', { origin }]]) }, history: { items } }) },
      ops: { revertOp },
    };
    const engine = {
      cmd: { locate },
      boundDoc: () => doc,
      events: {
        on(k: string, fn: (p: unknown) => void) {
          if (!hs.has(k)) hs.set(k, new Set());
          hs.get(k)!.add(fn);
          return () => hs.get(k)?.delete(fn);
        },
      },
    };
    const { r } = render(
      <UiEnvProvider value={fe.env}>
        <real.CanvasOverlays engine={engine as never} />
      </UiEnvProvider>,
    );
    act(() => {
      hs.get('hovercard.open')?.forEach((f) => {
        f({ anchor: { x: 0, y: 0, w: 10, h: 10 }, kind: 'ai', nodeId: 'n1' });
      });
    });
    const card = () => document.querySelector('[role="dialog"][aria-label="n1"]');
    return { r, card, locate, revertOp };
  };

  it('有时间：显示理由、时间、操作者', async () => {
    const { r, card } = await open({ ts: '2026-12-07T15:00:00Z', touched: [] });
    const txt = card()?.textContent ?? '';
    expect(txt).toContain('r1');
    expect(txt).toContain('2026-12-07T15:00:00Z');
    expect(txt).toContain('ai:a1');
    expect(card()?.querySelectorAll('dt')).toHaveLength(3);
    act(() => {
      r.unmount();
    });
  });

  it('无时间：history 查不到就不显示时间项', async () => {
    const { r, card } = await open({ touched: [] });
    expect(card()?.querySelectorAll('dt')).toHaveLength(2);
    expect(card()?.textContent).toContain('r1');
    act(() => {
      r.unmount();
    });
  });

  it('撤销：revertOp 成功后 locate(touched[0]) 并关闭', async () => {
    const { r, card, locate, revertOp } = await open({ ts: 't', touched: ['x1', 'x2'] });
    await act(async () => {
      card()?.querySelector('button')?.click();
      await Promise.resolve();
    });
    expect(revertOp).toHaveBeenCalledWith('op1');
    expect(locate).toHaveBeenCalledTimes(1);
    expect(locate).toHaveBeenCalledWith('x1');
    expect(card()).toBeNull();
    act(() => {
      r.unmount();
    });
  });

  it('撤销：touched 为空时不定位', async () => {
    const { r, card, locate, revertOp } = await open({ ts: 't', touched: [] });
    await act(async () => {
      card()?.querySelector('button')?.click();
      await Promise.resolve();
    });
    expect(revertOp).toHaveBeenCalledWith('op1');
    expect(locate).not.toHaveBeenCalled();
    act(() => {
      r.unmount();
    });
  });
});
