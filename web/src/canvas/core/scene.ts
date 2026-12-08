// W.06.01 §6.2 第 2 步、W.06 §5：建 DOM 骨架（层次从下到上，U.10.01-R8）。
import type { CanvasKind, EngineDeps, Scene } from './types';

const SVG_NS = 'http://www.w3.org/2000/svg';

function div(cls: string): HTMLDivElement {
  const el = document.createElement('div');
  el.className = cls;
  return el;
}
function g(cls: string): SVGGElement {
  const el = document.createElementNS(SVG_NS, 'g');
  el.setAttribute('class', cls);
  return el;
}

export function createScene(
  root: HTMLDivElement,
  kind: CanvasKind,
  t: EngineDeps['t'],
): Scene & { dispose(): void } {
  root.classList.add('hx-canvas');
  root.setAttribute('tabindex', '0');
  root.setAttribute('role', 'application');
  root.setAttribute('aria-label', t('canvas.aria.root'));
  root.setAttribute('aria-roledescription', t('canvas.aria.roledesc'));
  root.setAttribute('data-canvas-kind', kind);

  const bg = div('hx-canvas__bg');
  const world = div('hx-world');
  const edgeSvg = document.createElementNS(SVG_NS, 'svg');
  edgeSvg.setAttribute('class', 'hx-edges');
  const edgeBase = g('hx-edges__base');
  const edgeFlow = g('hx-edges__flow');
  const edgeGhost = g('hx-edges__ghost');
  const edgePreview = document.createElementNS(SVG_NS, 'path');
  edgePreview.setAttribute('class', 'hx-edges__preview');
  edgeSvg.append(edgeBase, edgeFlow, edgeGhost, edgePreview);
  const notes = div('hx-notes');
  const nodes = div('hx-nodes');
  const ghosts = div('hx-ghosts');
  const worldUi = div('hx-world__ui');
  world.append(edgeSvg, notes, nodes, ghosts, worldUi);
  const screenUi = div('hx-canvas__ui');
  root.append(bg, world, screenUi);

  return {
    root,
    bg,
    world,
    edgeSvg,
    edgeBase,
    edgeFlow,
    edgeGhost,
    edgePreview,
    notes,
    nodes,
    ghosts,
    worldUi,
    screenUi,
    dispose() {
      root.replaceChildren();
      root.className = '';
      for (const a of ['tabindex', 'role', 'aria-label', 'aria-roledescription', 'data-canvas-kind'])
        root.removeAttribute(a);
    },
  };
}
