// W.03 §4.6（P.09 K143）：中心窗口与页面的数据。secrets、password 只穿过请求，不写进任何状态（W-R10）。
import { createStore } from 'zustand/vanilla';
import type { Mandate, Recipe, Rolecard, Template, TypeDef, Ulid } from '@/lib/protocol';
import type { CatalogStoreApi, LibraryItem, LoadStatus, Settings } from './catalogStore';
import type { RestClient } from './deps';
import type { ReadonlyStore, Scope } from './types';

// M2–M4 未入 api.schema.json：最小结构记录占位，待 B.04.15 扩展后收紧（实施卡第 2 条）
type Rec = Readonly<Record<string, unknown>>;
export type Package = Rec & { readonly id: string };
export type McpServer = Rec & { readonly name: string };
export type Extension = Rec & { readonly name: string };
export type ToolDef = Rec & { readonly id: string };
export type ConnectionType = Rec & { readonly type: string };
export type Connection = Rec & { readonly id: string; readonly type: string };
export type RoleCard = Rolecard;
export type Risk = string;
export type McpServerSpec = Rec;
export type ExtensionInstall = Rec;
export type ConnectionTest = Rec;
export type ConnectionUsages = Rec;
export type SettingsPatched = Rec & { readonly settings: Settings; readonly registryHash?: string };
export type OnboardingState = Rec;
export type Usage = Rec;
export type PricingTable = Rec;
export type DataUsage = Rec;
export type SecretsState = Rec;
export type Diagnostics = Rec;
export type AuditVerify = Rec;
export type Effective = Rec;
export type MandateDraft = Rec;
export type RoleCardDraft = Rec;
export type GraphRead = Rec;
export type TemplateDetail = Rec;

export type HubKind =
  | 'packages'
  | 'mcpServers'
  | 'extensions'
  | 'tools'
  | 'connectionTypes'
  | 'connections'
  | 'rolecards'
  | 'recipes'
  | 'types'
  | 'library'
  | 'templates';
export type Loadable<T> = { items: readonly T[]; status: LoadStatus; error?: string; at: number };
export type HubState = {
  packages: Loadable<Package>;
  packageDetail: ReadonlyMap<string, Package>;
  mcpServers: Loadable<McpServer>;
  extensions: Loadable<Extension>;
  tools: Loadable<ToolDef>;
  connectionTypes: Loadable<ConnectionType>;
  connections: Loadable<Connection>;
  rolecards: Loadable<RoleCard>;
  recipes: Loadable<Recipe>;
  types: Loadable<TypeDef>;
  library: Loadable<LibraryItem>;
  templates: Loadable<Template>;
  lastCreatedConnection: null | { id: string; type: string; seq: number };
};
export type HubActions = {
  load(kind: HubKind, o?: { force?: boolean }): Promise<void>;
  newGraph(sessionId: Ulid, title?: string): Promise<Ulid>;
  loadPackage(id: string): Promise<Package>;
  setPackageEnabled(id: string, on: boolean): Promise<void>;
  setToolEnabled(id: string, on: boolean): Promise<void>;
  setToolRisk(id: string, risk: Risk): Promise<void>;
  addMcpServer(spec: McpServerSpec): Promise<McpServer>;
  updateMcpServer(name: string, spec: McpServerSpec): Promise<McpServer>;
  confirmMcpServer(name: string): Promise<McpServer>;
  reconnectMcpServer(name: string): Promise<McpServer>;
  removeMcpServer(name: string): Promise<void>;
  installPackage(file: File, kind: 'extension' | 'skill'): Promise<ExtensionInstall>;
  confirmExtension(name: string): Promise<Extension>;
  removeExtension(name: string, o?: { force?: boolean }): Promise<void>;
  createConnection(d: {
    type: string;
    name: string;
    values: Record<string, unknown>;
    secrets: Record<string, string>;
  }): Promise<Connection>;
  updateConnection(
    id: string,
    d: { name?: string; values?: Record<string, unknown>; secrets?: Record<string, string | null> },
  ): Promise<Connection>;
  testConnection(id: string): Promise<ConnectionTest>;
  connectionUsages(id: string): Promise<ConnectionUsages>;
  removeConnection(id: string): Promise<void>;
  patchSettings(changes: Readonly<Record<string, unknown>>): Promise<SettingsPatched>;
  onboarding(): Promise<OnboardingState>;
  completeOnboarding(): Promise<void>;
  usage(o: { days: number }): Promise<Usage>;
  pricing(): Promise<PricingTable>;
  savePricing(t: PricingTable): Promise<PricingTable>;
  dataUsage(): Promise<DataUsage>;
  exportData(o: { includeBlobs: boolean }): Promise<Blob>;
  purgeData(confirm: string): Promise<void>;
  rotateToken(): Promise<{ url: string }>;
  secretsState(): Promise<SecretsState>;
  unlockSecrets(password: string): Promise<boolean>;
  diagnostics(): Promise<Diagnostics>;
  diagnosticsBundle(): Promise<Blob>;
  verifyAudit(): Promise<AuditVerify>;
  effective(graphId: Ulid, scope: Scope): Promise<Effective>;
  mandatesAt(a: { graphId: Ulid; scope: Scope }): Promise<readonly Mandate[]>;
  saveMandate(m: MandateDraft): Promise<Mandate>;
  saveRoleCard(rc: RoleCardDraft): Promise<RoleCard>;
  libraryGraph(name: string, version: string): Promise<GraphRead>;
  templateDetail(name: string): Promise<TemplateDetail>;
  instantiateTemplate(
    name: string,
    o: { sessionId: Ulid | null; inputs: Record<string, unknown> },
  ): Promise<{ graphId: Ulid }>;
};
export type HubStoreApi = ReadonlyStore<HubState> & { actions: HubActions };

const FRESH_MS = 60_000;
const enc = encodeURIComponent;
const PATHS: Record<HubKind, string> = {
  packages: '/packages',
  mcpServers: '/mcp-servers',
  extensions: '/extensions',
  tools: '/tools',
  connectionTypes: '/connection-types',
  connections: '/connections',
  rolecards: '/rolecards',
  recipes: '/recipes',
  types: '/types',
  library: '/library',
  templates: '/templates',
};
const empty = <T>(): Loadable<T> => ({ items: [], status: 'idle', at: 0 });

export function createHubStore(o: {
  client: RestClient;
  catalog: CatalogStoreApi;
  now?: () => number;
}): HubStoreApi {
  const c = o.client;
  const now = o.now ?? Date.now;
  const s = createStore<HubState>()(() => ({
    packages: empty(),
    packageDetail: new Map(),
    mcpServers: empty(),
    extensions: empty(),
    tools: empty(),
    connectionTypes: empty(),
    connections: empty(),
    rolecards: empty(),
    recipes: empty(),
    types: empty(),
    library: empty(),
    templates: empty(),
    lastCreatedConnection: null,
  }));
  let seq = 0;
  const stale = (...kinds: HubKind[]) => {
    const patch: Partial<HubState> = {};
    for (const k of kinds) (patch as Record<string, unknown>)[k] = { ...s.getState()[k], at: 0 };
    s.setState(patch);
  };
  const upsert = <K extends 'connections' | 'mcpServers' | 'extensions'>(
    k: K,
    key: 'id' | 'name',
    item: HubState[K]['items'][number],
  ) => {
    const cur = s.getState()[k] as Loadable<Rec>;
    const rec = item as Rec;
    const items = cur.items.some((x) => x[key] === rec[key])
      ? cur.items.map((x) => (x[key] === rec[key] ? rec : x))
      : [...cur.items, rec];
    s.setState({ [k]: { ...cur, items } } as Partial<HubState>);
  };
  const drop = (k: 'connections' | 'mcpServers' | 'extensions', key: 'id' | 'name', v: string) => {
    const cur = s.getState()[k] as Loadable<Rec>;
    s.setState({ [k]: { ...cur, items: cur.items.filter((x) => x[key] !== v) } } as Partial<HubState>);
  };
  const afterPackagesChanged = async (registryHash?: string) => {
    stale('packages', 'tools', 'connectionTypes');
    if (registryHash) await o.catalog.actions.ensureDefs(registryHash);
    await o.catalog.actions.loadPresets().catch(() => undefined);
  };

  const actions: HubActions = {
    async load(kind, opt = {}) {
      const cur = s.getState()[kind] as Loadable<unknown>;
      if (!opt.force && cur.status === 'ready' && now() - cur.at < FRESH_MS) return;
      s.setState({ [kind]: { ...cur, status: 'loading' } } as Partial<HubState>);
      try {
        const r = await c.get<unknown[] | { items: unknown[] }>(PATHS[kind]);
        const items = Array.isArray(r) ? r : r.items;
        s.setState({ [kind]: { items, status: 'ready', at: now() } } as Partial<HubState>);
      } catch (err) {
        s.setState({
          [kind]: { ...cur, status: 'error', error: err instanceof Error ? err.message : String(err) },
        } as Partial<HubState>);
        throw err;
      }
    },
    async newGraph(sessionId, title) {
      const r = await c.post<{ graph: { id: Ulid } }>('/graphs', title === undefined ? {} : { title });
      await c.post(`/sessions/${sessionId}/graphs`, { graphId: r.graph.id });
      return r.graph.id;
    },
    async loadPackage(id) {
      const p = await c.get<Package>(`/packages/${enc(id)}`);
      s.setState({ packageDetail: new Map(s.getState().packageDetail).set(id, p) });
      return p;
    },
    async setPackageEnabled(id, on) {
      const r = await c.post<{ registryHash?: string; kind?: string }>(
        `/packages/${enc(id)}/${on ? 'enable' : 'disable'}`,
      );
      await afterPackagesChanged(r.registryHash);
      if (r.kind === 'skill') await o.catalog.actions.loadSkills().catch(() => undefined);
    },
    async setToolEnabled(id, on) {
      await c.patch(`/tools/${enc(id)}`, { enabled: on });
      stale('tools');
    },
    async setToolRisk(id, risk) {
      await c.patch(`/tools/${enc(id)}`, { risk });
      stale('tools');
    },
    async addMcpServer(spec) {
      const m = await c.post<McpServer>('/mcp-servers', spec);
      upsert('mcpServers', 'name', m);
      return m;
    },
    async updateMcpServer(name, spec) {
      const m = await c.put<McpServer>(`/mcp-servers/${enc(name)}`, spec);
      upsert('mcpServers', 'name', m);
      return m;
    },
    async confirmMcpServer(name) {
      const m = await c.post<McpServer>(`/mcp-servers/${enc(name)}/confirm`);
      upsert('mcpServers', 'name', m);
      stale('tools');
      return m;
    },
    async reconnectMcpServer(name) {
      const m = await c.post<McpServer>(`/mcp-servers/${enc(name)}/reconnect`);
      upsert('mcpServers', 'name', m);
      return m;
    },
    async removeMcpServer(name) {
      await c.del(`/mcp-servers/${enc(name)}`);
      drop('mcpServers', 'name', name);
      stale('tools');
    },
    installPackage(file, kind) {
      const fd = new FormData();
      fd.append('file', file);
      fd.append('kind', kind);
      return c.post<ExtensionInstall>('/extensions/install', fd);
    },
    async confirmExtension(name) {
      const e = await c.post<Extension & { registryHash?: string }>(`/extensions/${enc(name)}/confirm`);
      upsert('extensions', 'name', e);
      await afterPackagesChanged(typeof e.registryHash === 'string' ? e.registryHash : undefined);
      return e;
    },
    async removeExtension(name, opt) {
      await c.del(`/extensions/${enc(name)}${opt?.force ? '?force=true' : ''}`);
      drop('extensions', 'name', name);
      await afterPackagesChanged();
    },
    async createConnection(d) {
      const conn = await c.post<Connection>('/connections', d);
      upsert('connections', 'id', conn);
      seq += 1;
      s.setState({ lastCreatedConnection: { id: conn.id, type: conn.type, seq } });
      return conn;
    },
    async updateConnection(id, d) {
      const conn = await c.patch<Connection>(`/connections/${enc(id)}`, d);
      upsert('connections', 'id', conn);
      return conn;
    },
    testConnection: (id) => c.post<ConnectionTest>(`/connections/${enc(id)}/test`),
    connectionUsages: (id) => c.get<ConnectionUsages>(`/connections/${enc(id)}/usages`),
    async removeConnection(id) {
      await c.del(`/connections/${enc(id)}`);
      drop('connections', 'id', id);
    },
    async patchSettings(changes) {
      const r = await c.patch<SettingsPatched>('/settings', changes);
      o.catalog.actions.setSettings(r.settings);
      return r;
    },
    onboarding: () => c.get<OnboardingState>('/settings/onboarding'),
    async completeOnboarding() {
      await c.post('/settings/onboarding/complete');
    },
    usage: (q) => c.get<Usage>('/usage', { days: q.days }),
    pricing: () => c.get<PricingTable>('/pricing'),
    savePricing: (t) => c.put<PricingTable>('/pricing', t),
    dataUsage: () => c.get<DataUsage>('/data/usage'),
    exportData: (q) => c.download('/data/export', { includeBlobs: q.includeBlobs }),
    async purgeData(confirm) {
      await c.post('/data/purge', { confirm });
    },
    rotateToken: () => c.post<{ url: string }>('/auth/rotate'),
    secretsState: () => c.get<SecretsState>('/secrets/state'),
    async unlockSecrets(password) {
      const r = await c.post<{ ok?: boolean }>('/secrets/unlock', { password });
      return r.ok !== false;
    },
    diagnostics: () => c.get<Diagnostics>('/diagnostics'),
    diagnosticsBundle: () => c.download('/diagnostics/bundle'),
    verifyAudit: () => c.post<AuditVerify>('/audit/verify'),
    effective: (graphId, scope) => c.get<Effective>('/authz/effective', { graphId, scope }),
    mandatesAt: (a) => c.get<Mandate[]>('/mandates', { graphId: a.graphId, scope: a.scope }),
    saveMandate: (m) => c.post<Mandate>('/mandates', m),
    async saveRoleCard(rc) {
      const r = await c.post<RoleCard>('/rolecards', rc);
      stale('rolecards');
      return r;
    },
    libraryGraph: (name, version) =>
      c.get<GraphRead>(`/library/${enc(name)}/${enc(version)}`, { as: 'graph' }),
    templateDetail: (name) => c.get<TemplateDetail>(`/templates/${enc(name)}`),
    instantiateTemplate: (name, q) =>
      c.post<{ graphId: Ulid }>(`/templates/${enc(name)}/instantiate`, {
        sessionId: q.sessionId ?? undefined,
        inputs: q.inputs,
      }),
  };

  return { getState: s.getState, subscribe: s.subscribe, actions };
}
