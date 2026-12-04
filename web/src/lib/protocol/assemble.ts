// 协议层组装（W.04 §4.2、§6.1）：全应用一个 Protocol，REST 与三条流共用同一个 Connectivity。
import type { RestClient, StreamClient } from '@/state/deps';
import { createRestClient } from './client';
import { createStreamClient } from './events';
import { createConnectivity, type Connectivity } from './offline';

export type Protocol = { client: RestClient; streams: StreamClient; net: Connectivity };

export function createProtocol(o: {
  buildVersion: string;
  onVersionMismatch?: (v: { server: string; client: string }) => void;
  fetch?: typeof fetch;
  now?: () => number;
}): Protocol {
  const shared: { fetch?: typeof fetch; now?: () => number } = {};
  if (o.fetch !== undefined) shared.fetch = o.fetch;
  if (o.now !== undefined) shared.now = o.now;
  const net = createConnectivity(shared);
  const rest: Parameters<typeof createRestClient>[0] = { net, buildVersion: o.buildVersion };
  if (o.fetch !== undefined) rest.fetch = o.fetch;
  if (o.onVersionMismatch !== undefined) rest.onVersionMismatch = o.onVersionMismatch;
  const client = createRestClient(rest);
  const streams = createStreamClient({ net, ...shared });
  return { client, streams, net };
}
