// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import { createScene } from './scene';

const t = (k: string) => `t:${k}`;

function classes(el: Element): string[] {
  return [...el.children].map((c) => c.getAttribute('class') ?? '');
}

describe('scene', () => {
  it('W0601-T1 骨架', () => {
    const root = document.createElement('div');
    const s = createScene(root, 'main', t);

    expect(root.classList.contains('hx-canvas')).toBe(true);
    expect(root.getAttribute('tabindex')).toBe('0');
    expect(root.getAttribute('role')).toBe('application');
    expect(root.getAttribute('aria-label')).toBe('t:canvas.aria.root');
    expect(root.getAttribute('aria-roledescription')).toBe('t:canvas.aria.roledesc');
    expect(root.getAttribute('data-canvas-kind')).toBe('main');

    // W.06 §5：层次从下到上
    expect(classes(root)).toEqual(['hx-canvas__bg', 'hx-world', 'hx-canvas__ui']);
    expect(classes(s.world)).toEqual(['hx-edges', 'hx-notes', 'hx-nodes', 'hx-ghosts', 'hx-world__ui']);
    expect(classes(s.edgeSvg)).toEqual([
      'hx-edges__base',
      'hx-edges__flow',
      'hx-edges__ghost',
      'hx-edges__preview',
    ]);
    expect(s.edgeSvg.namespaceURI).toBe('http://www.w3.org/2000/svg');
    expect(s.edgePreview.tagName).toBe('path');

    // Scene 字段指向骨架里的元素
    expect(s.root).toBe(root);
    expect(s.bg.parentElement).toBe(root);
    expect(s.screenUi.parentElement).toBe(root);
    expect(s.nodes.parentElement).toBe(s.world);
    expect(s.worldUi.parentElement).toBe(s.world);
    expect(s.edgeBase.parentNode).toBe(s.edgeSvg);

    s.dispose();
    expect(root.childNodes.length).toBe(0);
    expect(root.className).toBe('');
    expect(root.hasAttribute('role')).toBe(false);
  });
});
