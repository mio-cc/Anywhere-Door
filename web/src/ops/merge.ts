// W.05 §4.3、§6.6：写集合（C.05.04 §2.1）与 409 时每条本地 Op 的分类。
import type { Op, Ulid } from '@/lib/protocol';
import type { GraphModel } from '@/state/graphModel';

export function writeSet(op: Op): ReadonlySet<string> {
  const s = new Set<string>();
  switch (op.kind) {
    case 'add_node':
      s.add(`node:${op.payload.node.id}`);
      break;
    case 'remove_nodes':
      for (const id of op.payload.ids) s.add(`node:${id}`);
      break;
    case 'connect':
      s.add(`edge:${op.payload.edge.id}`);
      s.add(`port:${op.payload.edge.to.node}:${op.payload.edge.to.port}`);
      break;
    case 'disconnect':
      for (const id of op.payload.ids) s.add(`edge:${id}`);
      break;
    case 'set_param': {
      const { node, key, path } = op.payload;
      s.add(
        path !== undefined && path.length > 0
          ? `param:${node}:${key}:${path.join('.')}`
          : `param:${node}:${key}`,
      );
      break;
    }
    case 'promote_param':
    case 'demote_param':
      s.add(`param:${op.payload.node}:${op.payload.key}`);
      s.add(`port:${op.payload.node}:${op.payload.key}`);
      break;
    case 'set_label':
      s.add(`label:${op.payload.node}`);
      break;
    case 'set_tags':
      s.add(`tags:${op.payload.node}`);
      break;
    case 'set_lock':
      s.add(`lock:${op.payload.node}`);
      break;
    case 'move_nodes':
      for (const mv of op.payload.moves) s.add(`view:${mv.id}`);
      break;
    case 'set_node_ui':
      s.add(`view:${op.payload.node}`);
      break;
    case 'add_note':
      s.add(`note:${op.payload.note.id}`);
      break;
    case 'update_note':
      s.add(`note:${op.payload.id}`);
      break;
    case 'remove_notes':
      for (const id of op.payload.ids) s.add(`note:${id}`);
      break;
    case 'group':
      for (const id of op.payload.nodeIds) s.add(`node:${id}`);
      s.add(`node:${op.payload.newId}`);
      break;
    case 'ungroup':
      s.add(`node:${op.payload.id}`);
      break;
    case 'set_graph_title':
      s.add('graph:title');
      break;
    case 'set_graph_meta':
      s.add('graph:meta');
      break;
    default:
      s.add(`other:${op.kind}`);
  }
  return s;
}

// 本条 Op 引用、且必须还在图里的对象（add_* 的新 ID 不算）
function refs(op: Op): { nodes: Ulid[]; edges: Ulid[]; notes: Ulid[] } {
  const r = { nodes: [] as Ulid[], edges: [] as Ulid[], notes: [] as Ulid[] };
  switch (op.kind) {
    case 'connect':
      r.nodes.push(op.payload.edge.from.node, op.payload.edge.to.node);
      break;
    case 'set_param':
    case 'promote_param':
    case 'demote_param':
    case 'set_label':
    case 'set_tags':
    case 'set_lock':
    case 'set_node_ui':
      r.nodes.push(op.payload.node);
      break;
    case 'move_nodes':
      r.nodes.push(...op.payload.moves.map((mv) => mv.id));
      break;
    case 'update_note':
      r.notes.push(op.payload.id);
      break;
    default:
      break;
  }
  return r;
}

const resultOf = (op: Op): string => JSON.stringify((op.payload as { to?: unknown }).to ?? null);
const VIEW_ONLY = new Set<Op['kind']>(['move_nodes', 'set_node_ui']);

export function classify(mine: Op, missed: readonly Op[], m: GraphModel): 'keep' | 'same' | 'gone' | 'clash' {
  const r = refs(mine);
  if (r.nodes.some((id) => !m.nodes.has(id)) || r.notes.some((id) => !m.notes.has(id))) return 'gone';
  const mw = writeSet(mine);
  let same = false;
  for (const o of missed) {
    const ow = writeSet(o);
    const hit = [...mw].some((k) => ow.has(k));
    if (!hit) {
      // 一个删除、另一个引用：对方删了我引用的节点
      if (o.kind === 'remove_nodes' && r.nodes.some((id) => o.payload.ids.includes(id))) return 'gone';
      continue;
    }
    if (VIEW_ONLY.has(mine.kind) && VIEW_ONLY.has(o.kind)) continue; // 后写者胜（C.02.05-R3）
    if (mine.kind === 'remove_nodes' && o.kind === 'remove_nodes') {
      same = true; // 删两次：幂等
      continue;
    }
    if (mine.kind === o.kind && resultOf(mine) === resultOf(o)) {
      same = true;
      continue;
    }
    return 'clash';
  }
  return same ? 'same' : 'keep';
}
