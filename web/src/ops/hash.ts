// W.05 §4.3：图文档规范化序列化与哈希，与 E.02.03 共用 schema/examples/hash_vectors.json。
// 规则（E.02.03 §5）：对象键按 Unicode 码点排序；字符串、数字按 JSON.stringify；无多余空白。
// graphHash 的参数是 toWire('Graph', toDoc(model)) 的结果；协议层的 toWire 返回 unknown，没有单独的线上图类型。

function byCodePoint(a: string, b: string): number {
  let i = 0;
  let j = 0;
  while (i < a.length && j < b.length) {
    const ca = a.codePointAt(i) ?? 0;
    const cb = b.codePointAt(j) ?? 0;
    if (ca !== cb) return ca - cb;
    i += ca > 0xffff ? 2 : 1;
    j += cb > 0xffff ? 2 : 1;
  }
  return a.length - i - (b.length - j);
}

function write(v: unknown, out: string[]): void {
  if (v === null) {
    out.push('null');
    return;
  }
  switch (typeof v) {
    case 'boolean':
      out.push(v ? 'true' : 'false');
      return;
    case 'number':
      if (!Number.isFinite(v)) throw new Error('canonicalJson: non-finite number');
      out.push(JSON.stringify(v));
      return;
    case 'string':
      out.push(JSON.stringify(v));
      return;
    case 'object': {
      if (Array.isArray(v)) {
        out.push('[');
        v.forEach((x, k) => {
          if (k > 0) out.push(',');
          write(x === undefined ? null : x, out);
        });
        out.push(']');
        return;
      }
      const o = v as Record<string, unknown>;
      const keys = Object.keys(o)
        .filter((k) => o[k] !== undefined)
        .sort(byCodePoint);
      out.push('{');
      keys.forEach((k, n) => {
        if (n > 0) out.push(',');
        out.push(JSON.stringify(k), ':');
        write(o[k], out);
      });
      out.push('}');
      return;
    }
    default:
      throw new Error(`canonicalJson: unsupported type ${typeof v}`);
  }
}

export function canonicalJson(v: unknown): string {
  const out: string[] = [];
  write(v, out);
  return out.join('');
}

export async function graphHash(doc: unknown): Promise<string> {
  const bytes = new TextEncoder().encode(canonicalJson(doc));
  const digest = await globalThis.crypto.subtle.digest('SHA-256', bytes);
  const hex = Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, '0')).join('');
  return `sha256:${hex}`;
}
