import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { describe, expect, test } from 'vitest';
import { canonicalJson, graphHash } from './hash';

type Vec = { name: string; doc: unknown; canonical: string; hash: string };

function load(name: string): { vectors: Vec[] } {
  const p = fileURLToPath(new URL(`../../../schema/examples/${name}`, import.meta.url));
  return JSON.parse(readFileSync(p, 'utf8')) as { vectors: Vec[] };
}

describe('hash', () => {
  test('W05-T17 哈希向量', async () => {
    const { vectors } = load('hash_vectors.json');
    expect(vectors.length).toBeGreaterThan(0);
    for (const v of vectors) {
      expect(canonicalJson(v.doc), v.name).toBe(v.canonical);
      expect(await graphHash(v.doc), v.name).toBe(v.hash);
    }
  });
});
