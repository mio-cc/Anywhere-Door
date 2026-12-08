// W.06.01 §4.1 / §6.8：popover.select 下拉与 hovercard.open AI 角标卡。只在事件到达后提交，不在热路径上（K433）。
import { useEffect, useState, type JSX } from 'react';
import { Popover } from '@/components/ui';
import { useAppStores } from '@/state/hooks';
import { t } from '@/lib/i18n/t';
import type { CanvasEngine } from './core/engine';
import type { EngineEvents, Rect } from './core/types';

type Sel = EngineEvents['popover.select'];
type Hover = EngineEvents['hovercard.open'];
type Opt = { value: string; label: string; disabled?: boolean };
const toDomRect = (r: Rect): DOMRect => new DOMRect(r.x, r.y, r.w, r.h);

function HoverCard(p: { engine: CanvasEngine; h: Hover; onClose: () => void }): JSX.Element | null {
  const { engine, h, onClose } = p;
  const doc = engine.boundDoc();
  if (!doc) return null;
  const graph = doc.stores.graph.getState();
  const origin = graph.model?.nodes.get(h.nodeId)?.origin;
  if (!origin) return null;
  const opId = origin.opId;
  // 时间：只查当前 graph store 已有的 history，找不到就不显示，不额外发请求
  const ts = opId ? graph.history.items.find((r) => r.op.id === opId)?.op.ts : undefined;
  const actor = origin.actor ? `${origin.actor.kind}:${origin.actor.id}` : undefined;
  const ops = doc.ops;
  const undo = async () => {
    if (!ops || !opId) return;
    const r = await ops.revertOp(opId);
    if (r.status === 'done') {
      const first = r.touched[0];
      if (first) engine.cmd.locate(first);
    }
    onClose();
  };
  return (
    <Popover anchor={toDomRect(h.anchor)} open onClose={onClose} role="dialog" ariaLabel={h.nodeId}>
      <dl>
        {origin.reason ? (
          <>
            <dt>{t('canvas.hovercard.reason')}</dt>
            <dd>{origin.reason}</dd>
          </>
        ) : null}
        {ts ? (
          <>
            <dt>{t('canvas.hovercard.time')}</dt>
            <dd>{ts}</dd>
          </>
        ) : null}
        {actor ? (
          <>
            <dt>{t('canvas.hovercard.actor')}</dt>
            <dd>{actor}</dd>
          </>
        ) : null}
      </dl>
      {ops && opId ? (
        <button type="button" onClick={() => void undo()}>
          {t('common.undo')}
        </button>
      ) : null}
    </Popover>
  );
}

export function CanvasOverlays(p: { engine: CanvasEngine }): JSX.Element | null {
  const { engine } = p;
  const app = useAppStores();
  const [sel, setSel] = useState<Sel | null>(null);
  const [hover, setHover] = useState<Hover | null>(null);

  useEffect(() => {
    const offs = [
      engine.events.on('popover.select', (e) => {
        if (e.options === 'connection') void app.hub.actions.load('connections');
        if (e.options === 'rolecard') void app.hub.actions.load('rolecards');
        setSel(e);
      }),
      engine.events.on('hovercard.open', (e) => {
        setHover(e);
      }),
      engine.events.on('hovercard.close', () => {
        setHover(null);
      }),
    ];
    return () => {
      offs.forEach((f) => {
        f();
      });
    };
  }, [engine, app]);

  const options = (s: Sel): readonly Opt[] => {
    if (typeof s.options !== 'string') return s.options;
    if (s.options === 'model')
      return app.catalog.getState().models.map((m) => ({ value: m.ref, label: m.model }));
    const hub = app.hub.getState();
    if (s.options === 'rolecard') return hub.rolecards.items.map((r) => ({ value: r.name, label: r.name }));
    // 连接只列已有连接；“新建连接…”由 W.09.04 负责
    return hub.connections.items.map((c) => {
      const name = typeof c['name'] === 'string' ? c['name'] : c.id;
      return { value: c.id, label: name };
    });
  };

  const closeSel = () => {
    sel?.close();
    setSel(null);
  };
  return (
    <>
      {sel ? (
        <Popover anchor={toDomRect(sel.anchor)} open onClose={closeSel} role="listbox" ariaLabel={sel.key}>
          {options(sel).map((o) => (
            <button
              key={o.value}
              type="button"
              role="option"
              aria-selected={o.value === sel.value}
              disabled={o.disabled}
              onClick={() => {
                sel.pick(o.value);
                setSel(null);
              }}
            >
              {o.label}
            </button>
          ))}
        </Popover>
      ) : null}
      {hover ? (
        <HoverCard
          engine={engine}
          h={hover}
          onClose={() => {
            setHover(null);
          }}
        />
      ) : null}
    </>
  );
}
