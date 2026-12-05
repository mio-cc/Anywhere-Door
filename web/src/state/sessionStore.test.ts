import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { ESLint, type Linter } from 'eslint';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createConfig } from '../../eslint.config.js';
import type { Message, RunEvent, Session, SessionEvent, Ulid } from '@/lib/protocol';
import type { RestClient } from './deps';
import { createSessionStore, effortFor, type Approval } from './sessionStore';
import type { UiStoreApi } from './uiStore';

const U = (s: string): Ulid => s as unknown as Ulid;
const S1 = U('01JDSES0000000000000000001');
const S2 = U('01JDSES0000000000000000002');
const S3 = U('01JDSES0000000000000000003');
const G = U('01JDNG00000000000000000001');
const M1 = U('01JDMSG0000000000000000001');
const M2 = U('01JDMSG0000000000000000002');
const A1 = U('01JDAPR0000000000000000001');

const sess = (id: Ulid, o: Partial<Session> = {}): Session => ({
  id,
  title: 't',
  pinned: false,
  createdAt: '2026-12-01T00:00:00Z',
  updatedAt: '2026-12-01T00:00:00Z',
  ...o,
});
const msg = (id: Ulid, o: Partial<Message> = {}): Message => ({
  id,
  sessionId: S1,
  role: 'user',
  status: 'done',
  content: 'hi',
  createdAt: '2026-12-01T00:00:01Z',
  ...o,
});
const sev = (kind: string, data: Record<string, unknown>, seq = 1): SessionEvent =>
  ({ seq, kind, data, ts: '', actor: { kind: 'runtime', id: 'x' } }) as unknown as SessionEvent;

type Fn = (...a: unknown[]) => Promise<unknown>;
function make(o: { get?: Fn; post?: Fn; patch?: Fn; del?: Fn } = {}) {
  const get = vi.fn(o.get ?? (() => Promise.resolve({ items: [] })));
  const post = vi.fn(o.post ?? (() => Promise.resolve({})));
  const patch = vi.fn(o.patch ?? ((_p: unknown, b: unknown) => Promise.resolve(b)));
  const del = vi.fn(o.del ?? (() => Promise.resolve()));
  const client = {
    get,
    post,
    patch,
    del,
    put: vi.fn(),
    getText: vi.fn(),
    download: vi.fn(),
  } as unknown as RestClient;
  const frames: (() => void)[] = [];
  const dropSelection = vi.fn();
  const ui = { actions: { dropSelection } } as unknown as UiStoreApi;
  const onRemove = vi.fn();
  const r = createSessionStore({ client, raf: (f) => frames.push(f), ui, onRemove });
  return { ...r, get, post, patch, del, frames, dropSelection, onRemove };
}
const flush = async () => {
  for (let i = 0; i < 10; i += 1) await Promise.resolve();
};

afterEach(() => {
  vi.useRealTimers();
});

describe('W.03.05 session store', () => {
  it('W0305-T1 列表：loadList 分页追加；create 插在置顶之后；remove 后释放工作区并 dropSelection', async () => {
    let page = 0;
    const t = make({
      get: () =>
        Promise.resolve(
          page++ === 0 ? { items: [sess(S1, { pinned: true })], nextCursor: 'c1' } : { items: [sess(S2)] },
        ),
      post: () => Promise.resolve(sess(S3)),
    });
    await t.store.actions.loadList();
    await t.store.actions.loadList({ more: true });
    expect(t.get.mock.calls[1]?.[1]).toMatchObject({ cursor: 'c1' });
    expect(t.store.getState().list.items.map((x) => x.id)).toEqual([S1, S2]);
    await t.store.actions.create('新');
    expect(t.store.getState().list.items.map((x) => x.id)).toEqual([S1, S3, S2]);
    await t.store.actions.remove(S3);
    expect(t.del).toHaveBeenCalledWith(`/sessions/${S3}`);
    expect(t.store.getState().list.items.map((x) => x.id)).toEqual([S1, S2]);
    expect(t.onRemove).toHaveBeenCalledWith(S3);
    expect(t.dropSelection).toHaveBeenCalledWith(S3);
  });

  it('W0305-T2 乐观回退：rename 返回 500 → 标题恢复、Promise 拒绝', async () => {
    const t = make({
      get: () => Promise.resolve({ items: [sess(S1, { title: '旧' })] }),
      patch: () => Promise.reject(Object.assign(new Error('x'), { status: 500, code: 'internal' })),
    });
    await t.store.actions.loadList();
    const p = t.store.actions.rename(S1, '新');
    expect(t.store.getState().list.items[0]?.title).toBe('新');
    await expect(p).rejects.toMatchObject({ status: 500 });
    expect(t.store.getState().list.items[0]?.title).toBe('旧');
  });

  it('W0305-T3 强度：setEffort 发出的 PATCH 带整张 orchestrator_effort；effortFor 没有记录返回默认', async () => {
    const t = make({
      get: () => Promise.resolve({ items: [sess(S1, { orchestratorEffort: { 'p/y': 'low' } })] }),
      patch: (_p, b) => Promise.resolve({ ...sess(S1), ...(b as object) }),
    });
    await t.store.actions.loadList();
    await t.store.actions.setEffort(S1, 'p/x', 'high');
    expect(t.patch).toHaveBeenCalledWith(`/sessions/${S1}`, {
      orchestratorEffort: { 'p/y': 'low', 'p/x': 'high' },
    });
    const cur = t.store.getState().list.items[0];
    expect(cur && effortFor(cur, 'p/x', 'medium')).toBe('high');
    expect(effortFor(sess(S2), 'p/z', 'medium')).toBe('medium');
  });

  it('W0305-T4 last_location 节流：1 秒内 5 次层变化只发 1 次，内容是最后一次', () => {
    vi.useFakeTimers();
    const t = make();
    for (let i = 0; i < 5; i += 1)
      t.store.actions.saveLastLocation(S1, { graphId: G, scope: i === 4 ? U('N4') : 'root' });
    expect(t.patch).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1000);
    expect(t.patch).toHaveBeenCalledTimes(1);
    expect(t.patch).toHaveBeenCalledWith(`/sessions/${S1}`, { lastLocation: { graphId: G, scope: 'N4' } });
  });

  it('W0305-T5 对话合并：send 的 202 与随后 message.created 同 ID 只有一条；同一帧 20 个 delta → 1 次 set', async () => {
    const t = make({
      get: () => Promise.resolve({ items: [] }),
      post: () => Promise.resolve({ message: msg(M1), assistantMessageId: M2 }),
    });
    await t.ingest.openConversation(S1);
    await t.store.actions.send(S1, 'hi');
    t.ingest.sessionEvent(S1, sev('message.created', { message: msg(M1) }, 1));
    t.ingest.sessionEvent(
      S1,
      sev(
        'message.created',
        {
          message: msg(M2, {
            role: 'assistant',
            status: 'streaming',
            content: '',
            createdAt: '2026-12-01T00:00:02Z',
          }),
        },
        2,
      ),
    );
    const msgs = () => t.store.getState().conversations.get(S1)?.messages ?? [];
    expect(msgs().filter((m) => m.id === M1)).toHaveLength(1);
    expect(msgs().filter((m) => m.id === M2)).toHaveLength(1);
    const sets = vi.fn();
    const off = t.store.subscribe(sets);
    for (let i = 0; i < 20; i += 1)
      t.ingest.sessionEvent(S1, sev('message.delta', { messageId: M2, delta: 'a' }, 0));
    expect(sets).not.toHaveBeenCalled();
    expect(t.frames).toHaveLength(1);
    t.frames[0]?.();
    expect(sets).toHaveBeenCalledTimes(1);
    expect(msgs().find((m) => m.id === M2)?.content).toBe('a'.repeat(20));
    off();
  });

  it('W0305-T6 流式中断：status=streaming 的消息在重连后被重新拉取', async () => {
    const t = make({
      get: (p) =>
        Promise.resolve(
          String(p).endsWith(`/messages/${M2}`)
            ? msg(M2, { role: 'assistant', status: 'done', content: '完整' })
            : { items: [msg(M2, { role: 'assistant', status: 'streaming', content: '半' }), msg(M1)] },
        ),
    });
    await t.ingest.openConversation(S1);
    await t.ingest.resyncConversation(S1, false);
    expect(t.get).toHaveBeenCalledWith(`/sessions/${S1}/messages/${M2}`);
    expect(t.get).not.toHaveBeenCalledWith(`/sessions/${S1}/messages/${M1}`);
    const m = t.store
      .getState()
      .conversations.get(S1)
      ?.messages.find((x) => x.id === M2);
    expect(m).toMatchObject({ status: 'done', content: '完整' });
  });

  it('W0305-T8 审批即时：approval.requested → byId 立即有；resolveApproval 返回 409 → 仍被移除、Promise 拒绝', async () => {
    const t = make({
      get: () => Promise.resolve({ id: A1 } as Approval),
      post: () =>
        Promise.reject(Object.assign(new Error('closed'), { status: 409, code: 'approval_closed' })),
    });
    t.ingest.approvalEvent({
      kind: 'approval.requested',
      data: { approvalId: A1 },
      seq: 3,
    } as unknown as RunEvent);
    await flush();
    expect(t.get).toHaveBeenCalledWith(`/approvals/${A1}`);
    expect(t.store.getState().approvals.byId.has(A1)).toBe(true);
    await expect(t.store.actions.resolveApproval(A1, { outcome: 'approve' })).rejects.toMatchObject({
      status: 409,
    });
    expect(t.store.getState().approvals.byId.has(A1)).toBe(false);
  });
});

describe('W.03.05 lint 限制', () => {
  it('W0305-T15 释放急停的限制', async () => {
    const webDir = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..');
    const eslint = new ESLint({
      cwd: webDir,
      overrideConfigFile: true,
      overrideConfig: createConfig({ enableTypeChecked: false }) as Linter.Config[],
    });
    const filePath = resolve(webDir, 'src/panels/chat/bad.ts');
    const [estop] = await eslint.lintText(
      'declare const session: { releaseEstop(): Promise<void> };\nexport const f = (): Promise<void> => session.releaseEstop();\n',
      { filePath },
    );
    expect((estop?.messages ?? []).map((m) => m.ruleId)).toContain('no-restricted-syntax');
    const [destructured] = await eslint.lintText(
      'declare const api: { releaseEstop(): Promise<void> };\nconst { releaseEstop } = api;\nexport const g = (): Promise<void> => releaseEstop();\n',
      { filePath },
    );
    expect((destructured?.messages ?? []).map((m) => m.ruleId)).toContain('no-restricted-syntax');
    const [direct] = await eslint.lintText(
      'declare function releaseEstop(): Promise<void>;\nexport const h = (): Promise<void> => releaseEstop();\n',
      { filePath },
    );
    expect((direct?.messages ?? []).map((m) => m.ruleId)).toContain('no-restricted-syntax');
    const [bare] = await eslint.lintText(
      "import { useSessionStore } from '@/state/hooks';\nexport function useX(): unknown {\n  return useSessionStore();\n}\n",
      { filePath },
    );
    expect((bare?.messages ?? []).map((m) => m.ruleId)).toContain('hx/no-bare-store');
  }, 30000);
});
