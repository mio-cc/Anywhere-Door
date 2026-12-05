import { readFileSync } from 'node:fs';
import { fileURLToPath, URL } from 'node:url';
import { describe, expect, it } from 'vitest';
import { fromWire, type Loc, type NodeState, type RunEvent, type Ulid } from '@/lib/protocol';
import { createLiveRun, execKeyOf } from './runLive';

const U = (s: string): Ulid => s as unknown as Ulid;
const RUN = U('01JDRVN0000000000000000001');
const LOOP = U('01JDN0000000000000000000A2');
const EXEC = U('01JDN0000000000000000000C1');
const SUB = U('01JDN0000000000000000000S1');
const A = U('01JDN0000000000000000000NA');
const B = U('01JDN0000000000000000000NB');

let seq = 0;
function st(loc: Loc, from: NodeState, to: NodeState, extra: Record<string, unknown> = {}): RunEvent {
  seq += 1;
  return {
    seq,
    ts: '2026-11-23T12:00:00.000Z',
    kind: 'node.state',
    actor: { kind: 'runtime', id: 'sched' },
    runId: RUN,
    loc,
    data: { from, to, attempt: 1, cause: 'ready', ...extra },
  } as unknown as RunEvent;
}
function loadFixture(): RunEvent[] {
  const p = fileURLToPath(new URL('./__fixtures__/run_loop3.events.json', import.meta.url));
  const raw = JSON.parse(readFileSync(p, 'utf8')) as unknown[];
  return raw.map((e) => fromWire<RunEvent>('RunEvent', e));
}

describe('runLive', () => {
  it('W0304-T1 最新执行', () => {
    const { live, writer } = createLiveRun();
    const inRound = (r: number): Loc => ({
      nodeId: EXEC,
      path: `根图/闭环迭代#r${String(r)}/执行者`,
      scopes: [{ nodeId: LOOP, iter: { round: r } }],
    });
    writer.apply(st(inRound(1), 'idle', 'running'));
    writer.apply(st(inRound(1), 'running', 'done'));
    writer.apply({
      seq: ++seq,
      ts: 't',
      kind: 'loop.round',
      actor: { kind: 'runtime', id: 'sched' },
      runId: RUN,
      loc: { nodeId: LOOP, path: '根图/闭环迭代' },
      data: { round: 1, max: 5, carryRef: 'ws://x' },
    } as unknown as RunEvent);
    writer.apply(st(inRound(2), 'idle', 'running'));
    writer.apply({
      seq: ++seq,
      ts: 't',
      kind: 'loop.round',
      actor: { kind: 'runtime', id: 'sched' },
      runId: RUN,
      loc: { nodeId: LOOP, path: '根图/闭环迭代' },
      data: { round: 2, max: 5, carryRef: 'ws://x' },
    } as unknown as RunEvent);
    expect(live.stateOf(EXEC)?.key).toBe(execKeyOf(inRound(2)));
    expect(live.stateOf(EXEC)?.state).toBe('running');
    expect(live.execsOf(EXEC)).toHaveLength(2);
    expect(live.footOf(LOOP)?.round).toEqual({ cur: 2, max: 5 });
    expect(execKeyOf(inRound(2))).toBe(`${EXEC}|${LOOP}:r2|a1`);
  });

  it('W0304-T2 汇总', () => {
    const { live, writer } = createLiveRun();
    const at = (n: Ulid): Loc => ({ nodeId: n, path: `根图/子图/${n}`, scopes: [{ nodeId: SUB }] });
    writer.apply(
      st(at(A), 'running', 'failed', {
        error: { class: 'execution', code: 'x', message: 'm', retryable: true },
      }),
    );
    writer.apply(st(at(B), 'queued', 'running'));
    expect(live.scopeStatus(SUB)).toBe('failed');
    expect(live.scopeStatus('root')).toBe('failed');
    writer.apply(st(at(A), 'failed', 'queued', { cause: 'manual_retry' }));
    expect(live.scopeStatus(SUB)).toBe('running');
    writer.apply(st(at(A), 'queued', 'running'));
    expect(live.scopeStatus(SUB)).toBe('running');
    expect(live.scopeStatus('root')).toBe('running');
    expect(live.stateOf(A)?.error).toBeUndefined();
  });

  it('W0304-T3 重放一致', () => {
    const evs = loadFixture();
    const a = createLiveRun();
    const b = createLiveRun();
    for (const e of evs) a.writer.apply(e);
    for (const e of evs) b.writer.apply(e);
    expect([...a.live.all()]).toEqual([...b.live.all()]);
    expect(a.live.execsOf(EXEC)).toHaveLength(3);
    expect(a.live.footOf(LOOP)?.round).toEqual({ cur: 3, max: 5 });
    expect(a.live.scopeStatus(LOOP)).toBe('failed');
    expect(a.live.scopeStatus('root')).toBe('failed');
  });
});
