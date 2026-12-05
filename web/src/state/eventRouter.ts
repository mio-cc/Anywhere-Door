// W.03 §6.2、W.03.05 §4.4：三条流的事件路由（只路由当前工作区的事件）。表里没列的忽略；不认识的 kind 记一次 console.debug（C.01-R18）。
import {
  Ev,
  RunStatus as RS,
  type Diag,
  type GraphEvent,
  type RunEvent,
  type RunStatus,
  type SessionEvent,
  type Ulid,
} from '@/lib/protocol';
import type { GraphIngest } from './graphStore';
import type { RunControl } from './runStore';
import type { SessionIngest } from './sessionStore';
import type { ModelIngestLike, Scope } from './types';

// Op 队列的最小形状；deps.ts 补齐 OpsHandle 后改为引用它
export type RouteOps = {
  ingestRemote(ev: GraphEvent): void;
  onStreamOpen(info: { graphVersion?: number; reconnected: boolean }): void;
  reload(): Promise<void>;
};
export type RouteTarget = {
  sessionId: Ulid;
  session: SessionIngest;
  graph: GraphIngest | null;
  ops: RouteOps | null;
  model: { ingest: ModelIngestLike; refresh(): void; refreshLevel(): void } | null;
  run: RunControl | null;
  refreshActivity(): void;
  revalidate(): void; // GET /graphs/{id}/validate → graph setDiags
};

const GRAPH_KNOWN: ReadonlySet<GraphEvent['kind']> = new Set<GraphEvent['kind']>([
  Ev.OpApplied,
  Ev.OpCoalesced,
  Ev.Validate,
  Ev.Presence,
  Ev.BranchUpdated,
  Ev.ProposalCreated,
  Ev.ProposalUpdated,
  Ev.ProposalDecided,
  Ev.MandateChanged,
  Ev.ModelActivity,
]);
const RUN_TO_STORE: ReadonlySet<RunEvent['kind']> = new Set<RunEvent['kind']>([
  Ev.RunCreated,
  Ev.RunStatus,
  Ev.RunCancelRequested,
  Ev.RunGraphSwapped,
  Ev.NodeState,
  Ev.NodeProgress,
  Ev.NodeThrottled,
  Ev.PoolUsage,
  Ev.EdgeFlow,
  Ev.LoopRound,
  Ev.NodeLog,
  Ev.LlmCall,
  Ev.BriefUpdated,
  Ev.OrchExpanded,
  Ev.EngineIllegalTransition,
  Ev.BudgetCharged,
  Ev.BudgetWarn,
  Ev.BudgetExceeded,
  Ev.EscalationRaised,
  Ev.EscalationMerged,
  Ev.EscalationRouted,
  Ev.EscalationResolved,
]);
const RUN_IGNORED: ReadonlySet<RunEvent['kind']> = new Set<RunEvent['kind']>([
  Ev.NodeInput,
  Ev.NodeOutput,
  Ev.ToolIntent,
  Ev.ToolCall,
  Ev.CtxAssembled,
  Ev.PromptRendered,
  Ev.LlmFallback,
  Ev.CheckpointSaved,
  Ev.NodeChunk,
  Ev.LedgerChanged,
  Ev.OrchStarted,
  Ev.OrchFinished,
]);
const TERMINAL: ReadonlySet<RunStatus> = new Set<RunStatus>([RS.Done, RS.Failed, RS.Cancelled]);
const unknownKind = (stream: string, kind: string) => {
  console.debug(`[route:${stream}] unknown event kind`, kind);
};

export function routeGraph(ws: RouteTarget, ev: GraphEvent): void {
  const kind = ev.kind;
  const data = ev.data as Record<string, unknown>;
  if (!GRAPH_KNOWN.has(kind)) {
    unknownKind('graph', kind);
    return;
  }
  switch (kind) {
    case Ev.OpApplied:
    case Ev.OpCoalesced:
      ws.ops?.ingestRemote(ev);
      ws.graph?.markHistoryStale();
      return;
    case Ev.Validate:
      ws.graph?.setDiags(
        Number(data['version'] ?? 0),
        (data['items'] ?? data['diags'] ?? []) as readonly Diag[],
      );
      return;
    case Ev.Presence:
      ws.graph?.setPresence(ev.actor, data as { editing: readonly Ulid[]; scope?: Scope });
      return;
    case Ev.BranchUpdated:
      ws.graph?.setBranch(data as { name: string; head: number; behind: number; ahead: number });
      return;
    default: // proposal.*、mandate.changed、model.activity
      ws.model?.ingest.graphEvent(ev);
  }
}

export function routeGraphOpen(ws: RouteTarget, info: { graphVersion?: number; reconnected: boolean }): void {
  ws.ops?.onStreamOpen(info);
  if (!info.reconnected) return;
  ws.model?.refresh();
  ws.model?.refreshLevel();
  ws.model?.ingest.reconnected();
  ws.revalidate();
}

export function routeGraphResync(ws: RouteTarget): void {
  void ws.ops?.reload().catch(() => undefined);
}

export function routeRun(ws: RouteTarget, ev: RunEvent): void {
  const kind = ev.kind;
  if (kind === Ev.ApprovalRequested || kind === Ev.ApprovalResolved) {
    ws.session.approvalEvent(ev);
    return;
  }
  if (kind === Ev.EstopTriggered || kind === Ev.EstopReleased) {
    ws.session.estopEvent(ev);
    return;
  }
  if (kind === Ev.OrchToolCall) return ws.model?.ingest.toolHint(ev);
  if (RUN_IGNORED.has(kind)) return;
  if (RUN_TO_STORE.has(kind)) {
    if (kind === Ev.EngineIllegalTransition) console.warn('[route:run] engine.illegal_transition', ev.data);
    ws.run?.ingest(ev);
    if (kind === Ev.RunStatus) {
      const status = (ev.data as { status?: RunStatus }).status;
      if (status !== undefined && TERMINAL.has(status)) ws.refreshActivity();
    }
    return;
  }
  unknownKind('run', kind);
}

export function routeSession(ws: RouteTarget, ev: SessionEvent): void {
  ws.session.sessionEvent(ws.sessionId, ev);
}

export function routeSessionResync(ws: RouteTarget, full: boolean): void {
  void ws.session.resyncConversation(ws.sessionId, full).catch(() => undefined);
}
