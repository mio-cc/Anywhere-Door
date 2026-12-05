// W.03 §4.2、§4.5：应用级 store 的组装（启动时创建一次，W.02 §6 第 2 步）。
import type { Ulid } from '@/lib/protocol';
import { createActivityPoller } from './activityPoller';
import { createCatalogStore } from './catalogStore';
import type { StateDeps } from './deps';
import { createHubStore } from './hubStore';
import { createSessionStore } from './sessionStore';
import type { AppStores } from './types';
import { createUiStore } from './uiStore';
import { createWorkspaceManager, type WorkspaceManager } from './workspace';

export function createAppStores(deps: StateDeps, opts: { width: number; storage?: Storage }): AppStores {
  const ui = createUiStore(
    opts.storage ? { width: opts.width, storage: opts.storage } : { width: opts.width },
  );
  const catalog = createCatalogStore(
    deps.now ? { client: deps.client, now: deps.now } : { client: deps.client },
  );
  let workspaces: WorkspaceManager | null = null;
  const session = createSessionStore({
    client: deps.client,
    ...(deps.now ? { now: deps.now } : {}),
    ui,
    onRemove: (sid: Ulid) => workspaces?.release(sid),
  });
  const hub = createHubStore({ client: deps.client, catalog, ...(deps.now ? { now: deps.now } : {}) });
  workspaces = createWorkspaceManager(deps, {
    ui,
    session: session.store,
    sessionIngest: session.ingest,
    catalog,
  });
  createActivityPoller({ client: deps.client, ingest: session.ingest, ui });
  return { ui, session: session.store, catalog, hub, workspaces };
}
