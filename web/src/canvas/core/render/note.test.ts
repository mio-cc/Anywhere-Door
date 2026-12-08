import { describe, expect, test, vi } from 'vitest';
import type * as Sel from '@/state/graphSelectors';
import type { EngineCtx, SceneChange } from '../types';

const world: { notes: Record<string, unknown>[] } = { notes: [] };
vi.mock('@/state/graphSelectors', async (orig) => ({
  ...(await orig<typeof Sel>()),
  notesIn: () => world.notes,
}));
const { createNoteLayer, renderNoteText } = await import('./note');

describe('W.06.03 便签', () => {
  test('W0603-T15 便签', async () => {
    const host = document.createElement('div');
    renderNoteText(
      host,
      '**粗** *斜*\n- 一项\n[好](https://a.b) [坏](javascript:alert(1))\n<script>x</script>',
    );
    expect(host.querySelector('b')!.textContent).toBe('粗');
    expect(host.querySelector('i')!.textContent).toBe('斜');
    expect(host.querySelector('ul > li')!.textContent).toBe('一项');
    const links = host.querySelectorAll('a');
    expect(links.length).toBe(1);
    expect(links[0]!.getAttribute('href')).toBe('https://a.b');
    expect(links[0]!.rel).toBe('noopener noreferrer');
    expect(host.textContent).toContain('[坏](javascript:alert(1))');
    expect(host.querySelector('script')).toBeNull();
    expect(host.textContent).toContain('<script>x</script>');

    const note = { id: 'M1', scope: 'root', pos: { x: 0, y: 0 }, text: 'a' };
    world.notes = [note];
    const notesEl = document.createElement('div');
    document.body.append(notesEl);
    const dispatch = vi.fn<(d: unknown) => Promise<{ status: string; version: number }>>(() =>
      Promise.resolve({ status: 'applied', version: 1 }),
    );
    const ctx = {
      deps: { t: (k: string) => k },
      scene: { notes: notesEl },
      pool: { note: () => document.createElement('div'), release: vi.fn() },
      model: () => ({ notes: new Map([['M1', note]]) }),
      scope: () => 'root',
      readonly: () => false,
      doc: () => ({ ops: { dispatch } }),
    } as unknown as EngineCtx;
    const layer = createNoteLayer(ctx);
    const full: SceneChange = {
      full: true,
      nodes: new Set(),
      edges: new Set(),
      notes: new Set(),
      structure: false,
    };
    layer.sync(full);
    const el = notesEl.querySelector<HTMLDivElement>('[data-note-id="M1"]')!;
    el.dispatchEvent(new MouseEvent('dblclick', { bubbles: true }));
    const ta = el.querySelector('textarea')!;
    ta.value = 'b';
    ta.dispatchEvent(new Event('blur'));
    await Promise.resolve();
    expect(dispatch).toHaveBeenCalledTimes(1);
    expect(dispatch.mock.calls[0]![0]).toMatchObject({
      kind: 'update_note',
      payload: { id: 'M1', to: { text: 'b' } },
    });
  });
});
