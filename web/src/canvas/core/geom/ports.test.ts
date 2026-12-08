import { describe, expect, it } from 'vitest';
import type { NodeShape, PortSlot } from '../types';
import { portPosOf } from './ports';

function slot(name: string, dir: 'in' | 'out', index: number): PortSlot {
  return {
    name,
    dir,
    index,
    label: name,
    type: '任意',
    cat: 'any',
    required: false,
    multi: false,
    dynamic: false,
    promoted: false,
    variable: false,
  };
}

function shape(collapsed: boolean): NodeShape {
  return {
    w: 236,
    h: 200,
    inPorts: [slot('a', 'in', 0), slot('b', 'in', 1), slot('c', 'in', 2)],
    outPorts: [slot('result', 'out', 0)],
    widgets: [],
    thumb: false,
    foot: false,
    collapsed,
    known: true,
    sig: '',
  };
}

describe('W0610-T10 portPos', () => {
  const pos = { x: 100, y: 50 };
  it('标准节点第 3 个输入的 y = pos.y + 38 + 6 + 2×24 + 12', () => {
    expect(portPosOf(pos, shape(false), 'c', 'in')).toEqual({ x: 100, y: 50 + 38 + 6 + 2 * 24 + 12 });
  });
  it('输出端口在右边线上', () => {
    expect(portPosOf(pos, shape(false), 'result', 'out')).toEqual({ x: 336, y: 50 + 38 + 6 + 12 });
  });
  it('折叠时 y = pos.y + 19', () => {
    expect(portPosOf(pos, shape(true), 'c', 'in')).toEqual({ x: 100, y: 69 });
  });
  it('不存在的端口 → null', () => {
    expect(portPosOf(pos, shape(false), 'nope', 'in')).toBeNull();
    expect(portPosOf(pos, shape(false), 'a', 'out')).toBeNull();
  });
});
