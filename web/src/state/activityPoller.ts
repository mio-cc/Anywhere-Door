// W.03.05 §6.3（K73）：活动摘要、待审批、急停的定时刷新。页面可见且在线时每 5 秒并行 3 个请求。
import { RunStatus as RS, type RunMeta, type Ulid } from '@/lib/protocol';
import type { RestClient } from './deps';
import type {
  ActivitySnapshot,
  ApprovalGroup,
  EstopState,
  SessionActivity,
  SessionIngest,
} from './sessionStore';
import type { UiStoreApi } from './uiStore';

export const ACTIVITY_INTERVAL_MS = 5000;
export const ACTIVITY_DEBOUNCE_MS = 300;

export type Visibility = { visible(): boolean; onChange(fn: () => void): () => void };

function docVisibility(): Visibility {
  return {
    visible: () => typeof document === 'undefined' || document.visibilityState !== 'hidden',
    onChange(fn) {
      if (typeof document === 'undefined') return () => undefined;
      document.addEventListener('visibilitychange', fn);
      return () => {
        document.removeEventListener('visibilitychange', fn);
      };
    },
  };
}

export function createActivityPoller(o: {
  client: RestClient;
  ingest: SessionIngest;
  ui: UiStoreApi;
  visibility?: Visibility;
}): { refresh(): void; dispose(): void } {
  const vis = o.visibility ?? docVisibility();
  let timer: ReturnType<typeof setInterval> | null = null;
  let debounce: ReturnType<typeof setTimeout> | null = null;
  let disposed = false;
  const active = () => !disposed && vis.visible() && o.ui.getState().net === 'online';

  async function poll() {
    if (!active()) return;
    try {
      const [runs, approvals, estop] = await Promise.all([
        o.client.get<{ items: RunMeta[] }>('/runs', {
          status: [RS.Pending, RS.Running, RS.Paused],
          limit: 200,
        }),
        o.client.get<{ groups?: ApprovalGroup[] } | ApprovalGroup[]>('/approvals', { status: 'pending' }),
        o.client.get<Partial<EstopState>>('/estop'),
      ]);
      const groups = Array.isArray(approvals) ? approvals : (approvals.groups ?? []);
      const bySession = new Map<Ulid, SessionActivity>();
      const list: { runId: Ulid; sessionId: Ulid }[] = [];
      for (const r of runs.items) {
        const sid = (r as { sessionId?: Ulid }).sessionId;
        if (sid === undefined) continue;
        list.push({ runId: r.id, sessionId: sid });
        const cur = bySession.get(sid) ?? { runningRunIds: [], pendingApprovals: 0 };
        bySession.set(sid, { ...cur, runningRunIds: [...cur.runningRunIds, r.id] });
      }
      for (const g of groups) {
        for (const a of g.items) {
          const sid = (a as { sessionId?: Ulid }).sessionId;
          if (sid === undefined) continue;
          const cur = bySession.get(sid) ?? { runningRunIds: [], pendingApprovals: 0 };
          bySession.set(sid, { ...cur, pendingApprovals: cur.pendingApprovals + 1 });
        }
      }
      const snap: ActivitySnapshot = {
        bySession,
        runs: list,
        groups,
        estop: { global: Boolean(estop.global), runIds: estop.runIds ?? [] },
      };
      if (!disposed) o.ingest.applyActivity(snap);
    } catch {
      if (!disposed) o.ingest.applyActivity(null); // 保留上一次的值，下一轮重试
    }
  }

  function sync() {
    if (active()) {
      if (timer === null) timer = setInterval(() => void poll(), ACTIVITY_INTERVAL_MS);
    } else if (timer !== null) {
      clearInterval(timer);
      timer = null;
    }
  }
  function refresh() {
    if (debounce !== null) clearTimeout(debounce);
    debounce = setTimeout(() => {
      debounce = null;
      void poll();
    }, ACTIVITY_DEBOUNCE_MS);
  }
  function wake() {
    const was = timer !== null;
    sync();
    if (!was && timer !== null) refresh(); // 重新可见或回到 online：立即刷新
  }

  o.ingest.setActivityRefresher(refresh);
  const offVis = vis.onChange(wake);
  const offUi = o.ui.subscribe(wake);
  sync();
  if (active()) refresh();

  return {
    refresh,
    dispose() {
      disposed = true;
      offVis();
      offUi();
      if (timer !== null) clearInterval(timer);
      if (debounce !== null) clearTimeout(debounce);
    },
  };
}
