// W.06.10 §4、§5.1：布局常数。数值只来自 C.14 生成的 LAYOUT（P.09 K102），本文件只做重命名。
// LAYOUT 的键是 snake_case，lib/protocol 以外按字符串键访问（W.04.03 §6.4）。
import { LAYOUT } from '@/lib/protocol';

export const L: Readonly<{
  nodeW: number;
  nodeWSm: number;
  head: number;
  pad: number;
  row: number;
  widget: number;
  widgetArea: number;
  groove: number;
  thumb: number;
  foot: number;
  grid: number;
  port: number;
  portHit: number;
  snapR: number;
  edgeHit: number;
  noteW: number;
  noteH: number;
}> = Object.freeze({
  nodeW: LAYOUT['node_w'],
  nodeWSm: LAYOUT['node_w_sm'],
  head: LAYOUT.head,
  pad: LAYOUT.pad,
  row: LAYOUT.row,
  widget: LAYOUT.widget,
  widgetArea: LAYOUT['widget_area'],
  groove: LAYOUT.groove,
  thumb: LAYOUT.thumb,
  foot: LAYOUT.foot,
  grid: LAYOUT.grid,
  port: LAYOUT.port,
  portHit: LAYOUT['port_hit'],
  snapR: LAYOUT['snap_r'],
  edgeHit: LAYOUT['edge_hit'],
  noteW: LAYOUT['note_w'],
  noteH: LAYOUT['note_h'],
});

// LAYOUT.compact_types：紧凑宽度的节点类型（数据，不在代码里写类型名）
export const COMPACT_TYPES: ReadonlySet<string> = new Set<string>(LAYOUT['compact_types']);

// U.10.03 §2：贝塞尔控制点偏移（取值见实施卡 §4）
export const BEZIER: Readonly<{ ratio: 0.5; min: 48; max: 180; back: 120 }> = Object.freeze({
  ratio: 0.5,
  min: 48,
  max: 180,
  back: 120,
} as const);
