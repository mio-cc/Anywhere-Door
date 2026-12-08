import { describe, expect, test, vi } from 'vitest';
import { user } from '@/../tests/kit';
import type { EngineCtx, NodeShape, WidgetSlot } from '../types';
import { createWidgets } from './widgets';

type P = Record<string, unknown>;

function setup(o: {
  params: Record<string, P>;
  values?: P;
  readonly?: boolean;
  slots?: Partial<WidgetSlot>[];
  variable?: boolean;
  dyn?: Record<string, unknown>;
}) {
  const keys = Object.keys(o.params);
  const def = {
    name: '测试',
    category: '工具',
    kind: 'atomic',
    params: o.params,
    ports: { inputs: {}, outputs: {} },
    ...(o.dyn ? { dynamicPorts: o.dyn } : {}),
  };
  const up = { id: 'U1', type: 'prompt', label: '提示词' };
  const dispatch = vi.fn<(d: unknown) => Promise<{ status: string; version: number }>>(() =>
    Promise.resolve({ status: 'applied', version: 1 }),
  );
  const g = {
    update: vi.fn<(d: unknown) => void>(),
    end: vi.fn(() => Promise.resolve()),
    cancel: vi.fn(),
  };
  const gesture = vi.fn<(k: string, d: unknown) => typeof g>(() => g);
  const setEditing = vi.fn();
  const emit = vi.fn<(k: string, p: unknown) => void>();
  let ro = o.readonly ?? false;
  const ctx = {
    deps: {
      t: (k: string, a?: Record<string, unknown>) => (a ? `${k}:${JSON.stringify(a)}` : k),
      catalog: { getState: () => ({ defs: { full: new Map([['T', def]]) } }) },
    },
    emit,
    doc: () => ({ ops: { dispatch, gesture, setEditing } }),
    model: () => ({ nodes: new Map([['U1', up]]) }),
    scope: () => 'root',
    readonly: () => ro,
  } as unknown as EngineCtx;
  const rec = { id: 'N1', type: 'T', params: o.values ?? {}, lock: 'none' } as never;
  const mkShape = (over: Partial<WidgetSlot>[] = []): NodeShape =>
    ({
      inPorts: o.variable ? [{ variable: true }] : [],
      outPorts: [],
      widgets: keys.map((key, i) => ({
        key,
        widget: 'auto',
        tall: false,
        boundFrom: null,
        locked: false,
        ...over[i],
      })),
    }) as unknown as NodeShape;
  const host = document.createElement('div');
  document.body.append(host);
  const w = createWidgets(ctx);
  w.build(host, rec, mkShape(o.slots));
  return {
    host,
    w,
    rec,
    mkShape,
    dispatch,
    gesture,
    g,
    setEditing,
    emit,
    setRo: (v: boolean) => (ro = v),
    q: (s: string): Element => host.querySelector(s)!,
  };
}

const flush = () => new Promise((r) => setTimeout(r, 0));

describe('W.06.03 节点控件', () => {
  test('W0603-T8 文本控件', async () => {
    const h = setup({ params: { name: { type: 'string', label: '名称' } }, values: { name: 'a' } });
    const box = h.q('input') as HTMLInputElement;
    await user.type(box, 'b{Enter}');
    await flush();
    expect(h.dispatch).toHaveBeenCalledTimes(1);
    expect(h.dispatch.mock.calls[0]).toMatchObject([
      { kind: 'set_param', payload: { node: 'N1', key: 'name', from: 'a', to: 'ab' } },
    ]);
    h.dispatch.mockClear();
    box.focus();
    box.blur();
    expect(h.dispatch).toHaveBeenCalledTimes(0);
    await user.type(box, 'x{Escape}');
    await flush();
    expect(box.value).toBe('ab');
    expect(h.dispatch).toHaveBeenCalledTimes(0);
  });

  test('W0603-T9 数字拖动', () => {
    const h = setup({
      params: { n: { type: 'integer', label: '次数', ui: { widget: 'stepper' } } },
      values: { n: 0 },
    });
    const val = h.q('.hx-w__val') as HTMLSpanElement;
    val.dispatchEvent(new PointerEvent('pointerdown', { clientX: 0, bubbles: true }));
    window.dispatchEvent(new PointerEvent('pointermove', { clientX: 40 }));
    expect(h.gesture).toHaveBeenCalledTimes(1);
    expect(h.gesture.mock.calls[0]![0]).toBe('step');
    expect(h.g.update.mock.lastCall![0]).toMatchObject({ payload: { to: 10 } });
    window.dispatchEvent(new PointerEvent('pointerup', {}));
    expect(h.g.end).toHaveBeenCalledTimes(1);
    const inc = h.host.querySelectorAll<HTMLButtonElement>('.hx-w__step')[1]!;
    inc.dispatchEvent(new MouseEvent('click', { shiftKey: true, bubbles: true }));
    expect(h.dispatch.mock.lastCall![0]).toMatchObject({ payload: { from: 10, to: 15 } });
  });

  test('W0603-T10 下拉', () => {
    const many = ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h'];
    const h = setup({
      params: { m: { type: 'enum', label: '模式', enum: many, ui: { widget: 'select' } } },
      values: { m: 'a' },
    });
    (h.q('.hx-w__pick') as HTMLButtonElement).click();
    const call = h.emit.mock.calls.find((c) => c[0] === 'popover.select');
    expect(call).toBeDefined();
    const ev = call![1] as { anchor: Record<string, unknown>; pick(v: string): void };
    expect(typeof ev.anchor['x']).toBe('number');
    expect(typeof ev.anchor['w']).toBe('number');
    ev.pick('b');
    expect(h.dispatch.mock.lastCall![0]).toMatchObject({ kind: 'set_param', payload: { to: 'b' } });
  });

  test('W0603-T11 接线参数', () => {
    const h = setup({
      params: { p: { type: 'string', label: '输入' } },
      slots: [{ boundFrom: 'U1' as never }],
    });
    expect((h.q('.hx-w__ctl') as HTMLSpanElement).hidden).toBe(true);
    const b = h.q('.hx-w__bound') as HTMLSpanElement;
    expect(b.hidden).toBe(false);
    expect(b.textContent).toBe('canvas.widget.boundFrom:{"name":"提示词"}');
    h.w.patch(h.host, h.rec, h.mkShape());
    expect((h.q('.hx-w__ctl') as HTMLSpanElement).hidden).toBe(false);
    expect(b.hidden).toBe(true);
    expect((h.q('input') as HTMLInputElement).disabled).toBe(false);
  });

  test('W0603-T12 只读', async () => {
    const h = setup({
      readonly: true,
      params: {
        s: { type: 'string', label: 's' },
        b: { type: 'boolean', label: 'b' },
        n: { type: 'integer', label: 'n', ui: { widget: 'stepper' } },
      },
      values: { s: 'a', b: false, n: 1 },
    });
    for (const el of h.host.querySelectorAll<HTMLInputElement | HTMLButtonElement>('input,button'))
      expect(el.disabled).toBe(true);
    for (const el of h.host.querySelectorAll<HTMLButtonElement>('button')) el.click();
    const box = h.q('input') as HTMLInputElement;
    box.value = 'zz';
    box.dispatchEvent(new Event('input', { bubbles: true }));
    box.dispatchEvent(new Event('blur'));
    await flush();
    expect(h.dispatch).not.toHaveBeenCalled();
  });

  test('W0603-T13 提示词变量提示', () => {
    const h = setup({
      variable: true,
      dyn: { fromParam: 'template' },
      params: {
        template: { type: 'text', label: '模板' },
        kind: { type: 'enum', label: '种类', enum: ['提示词'], default: '提示词' },
        cfg: { type: 'object', label: '配置', schema: { type: 'object' } },
      },
      values: { template: '{{a}}' },
    });
    // K456：subform 对象父参数不在节点上显示
    expect(h.host.querySelector('[data-param="cfg"]')).toBeNull();
    const box = h.q('textarea') as HTMLTextAreaElement;
    const hint = h.q('.hx-w__hint') as HTMLSpanElement;
    expect(hint.textContent).toBe('canvas.widget.varsOnBlur');
    // user.type 会把 {…} 当按键，这里直接写值再发 input
    box.focus();
    box.value = '{{a}}{{c}}';
    box.dispatchEvent(new Event('input', { bubbles: true }));
    expect(hint.hidden).toBe(false);
    box.value = '{{a}}';
    box.dispatchEvent(new Event('input', { bubbles: true }));
    expect(hint.hidden).toBe(true);
  });
});
