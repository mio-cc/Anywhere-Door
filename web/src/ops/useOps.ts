// W.05 §4.2：按画布的 graph store 找到本图的 OpsApi；只读画布为 null。
import { useCanvasStores } from '@/state/hooks';
import type { GraphStoreApi } from '@/state/graphStore';
import { lookup } from './registry';
import type { OpsApi } from './types';

export function opsFor(graph: GraphStoreApi): OpsApi | null {
  return lookup(graph);
}

export function useOps(): OpsApi | null {
  return opsFor(useCanvasStores().graph);
}
