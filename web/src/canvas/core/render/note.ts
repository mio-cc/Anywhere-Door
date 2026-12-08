// W.06.03 §5.3、§6.7：便签层（只用 DOM API 生成，文案一律经 deps.t）。
import type { Ulid } from '@/lib/protocol';
import type { NoteRec } from '@/state/graphModel';
import { notesIn } from '@/state/graphSelectors';
import { L } from '../geom/const';
import type { EngineCtx, SceneChange } from '../types';

const MAX_TEXT = 4000; // C.02.05
const MARKS: ReadonlySet<string> = new Set(['c1', 'c2', 'c3', 'c4', 'c5', 'c6']);
const INLINE = /\*\*([^*]+)\*\*|\*([^*]+)\*|\[([^\]]+)\]\(([^)\s]+)\)/g;

function inline(host: HTMLElement, s: string): void {
  let last = 0;
  for (const m of s.matchAll(INLINE)) {
    const at = m.index;
    if (at > last) host.append(document.createTextNode(s.slice(last, at)));
    if (m[1] !== undefined) {
      const b = document.createElement('b');
      b.textContent = m[1];
      host.append(b);
    } else if (m[2] !== undefined) {
      const i = document.createElement('i');
      i.textContent = m[2];
      host.append(i);
    } else if (m[3] !== undefined && m[4] !== undefined && /^https?:\/\//i.test(m[4])) {
      const a = document.createElement('a');
      a.href = m[4];
      a.target = '_blank';
      a.rel = 'noopener noreferrer';
      a.textContent = m[3];
      host.append(a);
    } else host.append(document.createTextNode(m[0]));
    last = at + m[0].length;
  }
  if (last < s.length) host.append(document.createTextNode(s.slice(last)));
}

// 只支持粗体、斜体、以 "- " 开头的列表行、http(s) 链接；其余按纯文本
export function renderNoteText(host: HTMLElement, md: string): void {
  host.replaceChildren();
  let ul: HTMLUListElement | null = null;
  for (const line of md.split('\n')) {
    if (line.startsWith('- ')) {
      if (!ul) {
        ul = document.createElement('ul');
        host.append(ul);
      }
      const li = document.createElement('li');
      inline(li, line.slice(2));
      ul.append(li);
    } else {
      ul = null;
      const p = document.createElement('p');
      inline(p, line);
      host.append(p);
    }
  }
}

export function createNoteLayer(ctx: EngineCtx): {
  sync(c: SceneChange): void;
  edit(id: Ulid): void;
  dispose(): void;
} {
  const els = new Map<Ulid, HTMLDivElement>();
  const shown = new Map<Ulid, string>();
  const editing = new Set<Ulid>();

  function paint(el: HTMLDivElement, n: NoteRec): void {
    el.setAttribute('data-note-id', n.id);
    el.tabIndex = -1;
    el.classList.add('hx-note');
    el.style.transform = `translate3d(${String(n.pos.x)}px, ${String(n.pos.y)}px, 0)`;
    el.style.width = `${String(n.size?.w ?? L.noteW)}px`;
    el.style.height = `${String(n.size?.h ?? L.noteH)}px`;
    if (n.color && MARKS.has(n.color)) el.style.setProperty('--_mark', `var(--hx-mark-${n.color}-weak)`);
    else el.style.removeProperty('--_mark');
    if (!editing.has(n.id) && shown.get(n.id) !== n.text) {
      shown.set(n.id, n.text);
      renderNoteText(el, n.text);
    }
  }

  function upsert(n: NoteRec): void {
    let el = els.get(n.id);
    if (!el) {
      const pool = ctx.pool;
      if (!pool) return;
      el = pool.note(n.id);
      els.set(n.id, el);
      if (el.parentElement !== ctx.scene.notes) ctx.scene.notes.append(el);
      const id = n.id;
      el.addEventListener('dblclick', () => {
        edit(id);
      });
    }
    paint(el, n);
  }

  function drop(id: Ulid): void {
    if (!els.has(id)) return;
    els.delete(id);
    shown.delete(id);
    editing.delete(id);
    ctx.pool?.release('note', id);
  }

  function edit(id: Ulid): void {
    const el = els.get(id);
    const n = ctx.model()?.notes.get(id);
    if (!el || !n || ctx.readonly() || editing.has(id)) return;
    editing.add(id);
    const ta = document.createElement('textarea');
    ta.className = 'hx-note__edit';
    ta.maxLength = MAX_TEXT;
    ta.value = n.text;
    const tip = document.createElement('span');
    tip.className = 'hx-note__tip';
    tip.hidden = true;
    tip.textContent = ctx.deps.t('canvas.note.tooLong', { max: MAX_TEXT });
    let cancel = false;
    ta.addEventListener('input', () => {
      tip.hidden = ta.value.length < MAX_TEXT;
    });
    // K454 / W.02.04 §7 文本框原生编辑行为例外：只处理本框的 Escape
    // eslint-disable-next-line no-restricted-syntax -- K454：原生 textarea 的局部 Escape
    ta.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') {
        cancel = true;
        ta.blur();
      }
    });
    ta.addEventListener('blur', () => {
      editing.delete(id);
      const text = ta.value;
      shown.delete(id);
      const cur = ctx.model()?.notes.get(id);
      if (cur) paint(el, cur);
      if (cancel || text === n.text) return;
      void ctx.doc()?.ops?.dispatch({ kind: 'update_note', payload: { id, to: { text } } });
    });
    el.replaceChildren(ta, tip);
    ta.focus();
  }

  return {
    sync(c) {
      const m = ctx.model();
      if (!m) return;
      const scope = ctx.scope();
      if (c.full || c.structure) {
        const here = new Set<Ulid>();
        for (const n of notesIn(m, scope)) {
          here.add(n.id);
          upsert(n);
        }
        for (const id of [...els.keys()]) if (!here.has(id)) drop(id);
      }
      for (const id of c.notes) {
        const n = m.notes.get(id);
        if (n && n.scope === scope) upsert(n);
        else drop(id);
      }
    },
    edit,
    dispose() {
      els.clear();
      shown.clear();
      editing.clear();
    },
  };
}
