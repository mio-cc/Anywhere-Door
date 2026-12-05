// W.03 §4.5（P.09 K81、K142、K145）：应用级目录 store。节点类型注册表、可用模型、设置是全局只读数据。
import { createStore } from 'zustand/vanilla';
import {
  camelKey,
  type Model,
  type NodeDef,
  type NodeDefItem,
  type TypeDef,
  type TypeItem,
} from '@/lib/protocol';
import type { RestClient } from './deps';
import type { ReadonlyStore } from './types';

// M2–M4 未入 api.schema.json 的响应：最小结构记录占位，待 B.04.15 扩展后收紧（W.03.05 实施卡第 2 条）
export type Settings = Readonly<Record<string, unknown>>;
export type PresetItem = Readonly<Record<string, unknown>>;
export type LibraryItem = Readonly<Record<string, unknown>>;
export type PortSig = Readonly<Record<string, unknown>>;

export type LoadStatus = 'idle' | 'loading' | 'ready' | 'error';
export type LibrarySig = { in: readonly PortSig[]; out: readonly PortSig[] };
export type SkillItem = { packageId: string; name: string; desc?: string; enabled: boolean };

export type CatalogState = {
  defs: null | {
    registryHash: string;
    summaries: readonly NodeDefItem[];
    full: ReadonlyMap<string, NodeDef>;
    types: ReadonlyMap<string, TypeDef>;
  };
  models: readonly Model[];
  settings: Settings | null;
  status: { defs: LoadStatus; models: LoadStatus };
  presets: { items: readonly PresetItem[]; total: number; status: LoadStatus };
  skills: readonly SkillItem[];
  libSigs: ReadonlyMap<string, LibrarySig>;
};

export type CatalogActions = {
  ensureDefs(registryHash: string): Promise<void>;
  nodeDef(ref: string): Promise<NodeDef>;
  loadModels(): Promise<void>;
  setSettings(s: Settings): void;
  loadPresets(o?: { path?: readonly string[] }): Promise<void>;
  searchPresets(q: string): Promise<readonly PresetItem[]>;
  loadSkills(): Promise<void>;
  searchLibrary(q: string): Promise<readonly LibraryItem[]>;
  countTokens(text: string, model?: string): Promise<number>;
  ensureLibSig(name: string, version: string): Promise<void>;
};

export type CatalogStoreApi = ReadonlyStore<CatalogState> & { actions: CatalogActions };

const LIB_SIG_RETRY_MS = 30_000; // K145
const enc = encodeURIComponent;

// 读设置项：path 是 G.11 的 snake_case 配置路径；packages.<包 id>.<key> 的包 ID 与 key 不转换（K142）
export function settingOf<T>(s: Settings | null, path: string, fallback: T): T {
  if (s === null) return fallback;
  const segs = path.split('.');
  const keys = segs[0] === 'packages' ? ['packages', ...segs.slice(1)] : segs.map(camelKey);
  let cur: unknown = s;
  for (const k of keys) {
    if (cur === null || typeof cur !== 'object') return fallback;
    cur = (cur as Record<string, unknown>)[k];
  }
  return cur === undefined ? fallback : (cur as T);
}

export function createCatalogStore(o: { client: RestClient; now?: () => number }): CatalogStoreApi {
  const now = o.now ?? Date.now;
  const s = createStore<CatalogState>()(() => ({
    defs: null,
    models: [],
    settings: null,
    status: { defs: 'idle', models: 'idle' },
    presets: { items: [], total: 0, status: 'idle' },
    skills: [],
    libSigs: new Map(),
  }));
  let defsInflight: { hash: string; p: Promise<void> } | null = null;
  const sigInflight = new Set<string>();
  const sigFailedAt = new Map<string, number>();

  const actions: CatalogActions = {
    ensureDefs(registryHash) {
      const cur = s.getState();
      if (cur.defs?.registryHash === registryHash && cur.status.defs === 'ready') return Promise.resolve();
      if (defsInflight?.hash === registryHash) return defsInflight.p;
      s.setState({ status: { ...cur.status, defs: 'loading' } });
      const p = Promise.all([o.client.get<NodeDefItem[]>('/nodedefs'), o.client.get<TypeItem[]>('/types')])
        .then(([nodes, types]) => {
          s.setState({
            defs: {
              registryHash,
              summaries: nodes,
              full: new Map(nodes.map((n) => [n.ref, n.def])),
              types: new Map(types.map((t) => [t.ref, t.def])),
            },
            status: { ...s.getState().status, defs: 'ready' },
          });
        })
        .catch((err: unknown) => {
          s.setState({ status: { ...s.getState().status, defs: 'error' } });
          throw err;
        })
        .finally(() => {
          if (defsInflight?.p === p) defsInflight = null;
        });
      defsInflight = { hash: registryHash, p };
      return p;
    },
    async nodeDef(ref) {
      const hit = s.getState().defs?.full.get(ref);
      if (hit) return hit;
      const item = await o.client.get<NodeDefItem>(`/nodedefs/${enc(ref)}`);
      const d = s.getState().defs;
      if (d) s.setState({ defs: { ...d, full: new Map(d.full).set(ref, item.def) } });
      return item.def;
    },
    async loadModels() {
      s.setState({ status: { ...s.getState().status, models: 'loading' } });
      try {
        const models = await o.client.get<Model[]>('/models');
        s.setState({ models, status: { ...s.getState().status, models: 'ready' } });
      } catch (err) {
        s.setState({ status: { ...s.getState().status, models: 'error' } });
        throw err;
      }
    },
    setSettings(settings) {
      s.setState({ settings });
    },
    async loadPresets(q) {
      s.setState({ presets: { ...s.getState().presets, status: 'loading' } });
      try {
        const r = await o.client.get<{ items: PresetItem[]; total: number }>(
          '/node-presets',
          q?.path ? { path: q.path } : undefined,
        );
        s.setState({ presets: { items: r.items, total: r.total, status: 'ready' } });
      } catch (err) {
        s.setState({ presets: { ...s.getState().presets, status: 'error' } });
        throw err;
      }
    },
    async searchPresets(q) {
      const r = await o.client.get<{ items: PresetItem[] }>('/node-presets', { q });
      return r.items;
    },
    async loadSkills() {
      const skills = await o.client.get<SkillItem[]>('/packages', { kind: 'skill' });
      s.setState({ skills });
    },
    searchLibrary(q) {
      return o.client.get<LibraryItem[]>('/library', { q });
    },
    async countTokens(text, model) {
      const r = await o.client.post<{ tokens: number }>('/models/count-tokens', { text, model });
      return r.tokens;
    },
    async ensureLibSig(name, version) {
      const key = `${name}@${version}`;
      if (s.getState().libSigs.has(key) || sigInflight.has(key)) return;
      const failed = sigFailedAt.get(key);
      if (failed !== undefined && now() - failed < LIB_SIG_RETRY_MS) return;
      sigInflight.add(key);
      try {
        const sig = await o.client.get<LibrarySig>(`/library/${enc(name)}/${enc(version)}/ports`);
        sigFailedAt.delete(key);
        s.setState({ libSigs: new Map(s.getState().libSigs).set(key, sig) });
      } catch {
        sigFailedAt.set(key, now());
      } finally {
        sigInflight.delete(key);
      }
    },
  };

  return { getState: s.getState, subscribe: s.subscribe, actions };
}
