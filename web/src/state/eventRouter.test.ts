import { describe, expect, it, vi } from 'vitest';
import type { GraphEvent, RunEvent, SessionEvent, Ulid } from '@/lib/protocol';
import {
  routeGraph,
  routeGraphOpen,
  routeGraphResync,
  routeRun,
  routeSession,
  routeSessionResync,
  type RouteTarget,
} from './eventRouter';

const SID = 'S1' as unknown as Ulid;
const ge = (kind: string, data: Record<string, unknown> = {}): GraphEvent =>
  ({ kind, data, seq: 1, actor: { kind: 'user', id: 'u' } }) as unknown as GraphEvent;
const re = (kind: string, data: Record<string, unknown> = {}): RunEvent =>
  ({ kind, data, seq: 1, runId: 'R1', actor: { kind: 'runtime', id: 'x' } }) as unknown as RunEvent;

function make() {
  const ws = {
    sessionId: SID,
    session: {
      sessionEvent: vi.fn(),
      approvalEvent: vi.fn(),
      estopEvent: vi.fn(),
      resyncConversation: vi.fn(() => Promise.resolve()),
    },
    graph: { setDiags: vi.fn(), setPresence: vi.fn(), setBranch: vi.fn(), markHistoryStale: vi.fn() },
    ops: { ingestRemote: vi.fn(), onStreamOpen: vi.fn(), reload: vi.fn(() => Promise.resolve()) },
    model: {
      ingest: {
        graphEvent: vi.fn(),
        toolHint: vi.fn(),
        serverVersion: vi.fn(),
        estop: vi.fn(),
        reconnected: vi.fn(),
      },
      refresh: vi.fn(),
      refreshLevel: vi.fn(),
    },
    run: { ingest: vi.fn() },
    refreshActivity: vi.fn(),
    revalidate: vi.fn(),
  };
  return { ws, t: ws as unknown as RouteTarget };
}

describe('W.03.05 事件路由', () => {
  it('W0305-T14 路由表：W.03 §6.2 每一行到达正确的 store 方法；不认识的 kind 只记 console.debug', () => {
    const { ws, t } = make();
    // 图协同流
    for (const k of ['op.applied', 'op.coalesced']) routeGraph(t, ge(k));
    expect(ws.ops.ingestRemote).toHaveBeenCalledTimes(2);
    expect(ws.graph.markHistoryStale).toHaveBeenCalledTimes(2);
    routeGraphOpen(t, { graphVersion: 7, reconnected: false });
    expect(ws.ops.onStreamOpen).toHaveBeenCalledWith({ graphVersion: 7, reconnected: false });
    expect(ws.model.refresh).not.toHaveBeenCalled();
    routeGraphOpen(t, { graphVersion: 8, reconnected: true });
    expect(ws.model.refresh).toHaveBeenCalledTimes(1);
    expect(ws.model.refreshLevel).toHaveBeenCalledTimes(1);
    expect(ws.model.ingest.reconnected).toHaveBeenCalledTimes(1);
    expect(ws.revalidate).toHaveBeenCalledTimes(1);
    routeGraphResync(t);
    expect(ws.ops.reload).toHaveBeenCalledTimes(1);
    routeGraph(t, ge('validate', { version: 3, items: [] }));
    expect(ws.graph.setDiags).toHaveBeenCalledWith(3, []);
    routeGraph(t, ge('presence', { editing: [] }));
    expect(ws.graph.setPresence).toHaveBeenCalledTimes(1);
    routeGraph(t, ge('branch.updated', { name: 'main', head: 1, behind: 0, ahead: 0 }));
    expect(ws.graph.setBranch).toHaveBeenCalledTimes(1);
    for (const k of [
      'proposal.created',
      'proposal.updated',
      'proposal.decided',
      'mandate.changed',
      'model.activity',
    ])
      routeGraph(t, ge(k));
    expect(ws.model.ingest.graphEvent).toHaveBeenCalledTimes(5);

    // 运行流
    const toRun = [
      'run.created',
      'run.cancel_requested',
      'run.graph_swapped',
      'node.state',
      'node.progress',
      'node.throttled',
      'pool.usage',
      'edge.flow',
      'loop.round',
      'node.log',
      'llm.call',
      'budget.warn',
      'escalation.raised',
      'brief.updated',
      'orch.expanded',
    ];
    for (const k of toRun) routeRun(t, re(k));
    expect(ws.run.ingest).toHaveBeenCalledTimes(toRun.length);
    routeRun(t, re('run.status', { status: 'running' }));
    expect(ws.refreshActivity).not.toHaveBeenCalled();
    routeRun(t, re('run.status', { status: 'done' }));
    expect(ws.refreshActivity).toHaveBeenCalledTimes(1);
    ws.run.ingest.mockClear();
    for (const k of [
      'node.input',
      'node.output',
      'tool.call',
      'ctx.assembled',
      'prompt.rendered',
      'llm.fallback',
      'checkpoint.saved',
    ])
      routeRun(t, re(k));
    expect(ws.run.ingest).not.toHaveBeenCalled();
    routeRun(t, re('approval.requested'));
    routeRun(t, re('approval.resolved'));
    expect(ws.session.approvalEvent).toHaveBeenCalledTimes(2);
    routeRun(t, re('estop.triggered'));
    routeRun(t, re('estop.released'));
    expect(ws.session.estopEvent).toHaveBeenCalledTimes(2);
    routeRun(t, re('orch.tool_call'));
    expect(ws.model.ingest.toolHint).toHaveBeenCalledTimes(1);
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    routeRun(t, re('engine.illegal_transition'));
    expect(warn).toHaveBeenCalledTimes(1);
    expect(ws.run.ingest).toHaveBeenCalledTimes(1);
    warn.mockRestore();

    // 会话流
    const sev = { kind: 'message.created', data: {}, seq: 2 } as unknown as SessionEvent;
    routeSession(t, sev);
    expect(ws.session.sessionEvent).toHaveBeenCalledWith(SID, sev);
    routeSessionResync(t, true);
    expect(ws.session.resyncConversation).toHaveBeenCalledWith(SID, true);

    // 不认识的 kind
    const dbg = vi.spyOn(console, 'debug').mockImplementation(() => undefined);
    ws.run.ingest.mockClear();
    routeGraph(t, ge('graph.unknown'));
    routeRun(t, re('run.unknown'));
    expect(dbg).toHaveBeenCalledTimes(2);
    expect(ws.run.ingest).not.toHaveBeenCalled();
    dbg.mockRestore();
  });
});
