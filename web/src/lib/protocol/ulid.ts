// ULID 生成与校验（W.04.01 §6.5、INV-23）：48 位毫秒时间戳 + 80 位随机数，Crockford Base32 大写 26 位。
// 单调：同一毫秒（或时钟回拨）时沿用上一次的时间戳，随机部分加 1，保证同一页面里生成的 ID 严格递增。
import type { Ulid } from './types';

const ENC = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';
const ULID_RE = /^[0-9A-HJKMNP-TV-Z]{26}$/;
const TIME_MAX = 2 ** 48 - 1;

let lastTime = -1;
const lastRand = new Uint8Array(10);

function fillRandom(r: Uint8Array<ArrayBuffer>): void {
  globalThis.crypto.getRandomValues(r);
}

// 80 位随机数按大端加 1；全部进位溢出时返回 false
function incRand(r: Uint8Array): boolean {
  for (let i = r.length - 1; i >= 0; i--) {
    const v = r[i] ?? 0;
    if (v < 255) {
      r[i] = v + 1;
      return true;
    }
    r[i] = 0;
  }
  return false;
}

function encodeTime(t: number): string {
  let out = '';
  let rest = t;
  for (let i = 0; i < 10; i++) {
    const m = rest % 32;
    out = (ENC[m] ?? '0') + out;
    rest = (rest - m) / 32;
  }
  return out;
}

function encodeRand(r: Uint8Array): string {
  let out = '';
  let acc = 0;
  let bits = 0;
  for (const b of r) {
    acc = (acc << 8) | b;
    bits += 8;
    while (bits >= 5) {
      bits -= 5;
      out += ENC[(acc >> bits) & 31] ?? '0';
    }
    acc &= (1 << bits) - 1;
  }
  return out;
}

export function newUlid(now: () => number = () => Date.now()): Ulid {
  let t = Math.min(Math.max(Math.floor(now()), 0), TIME_MAX);
  if (t > lastTime) {
    lastTime = t;
    fillRandom(lastRand);
  } else {
    t = lastTime;
    if (!incRand(lastRand)) {
      // 同一毫秒内 2^80 个用尽：借用下一毫秒
      t = Math.min(lastTime + 1, TIME_MAX);
      lastTime = t;
      fillRandom(lastRand);
    }
  }
  return (encodeTime(t) + encodeRand(lastRand)) as Ulid;
}

export function isUlid(s: string): s is Ulid {
  return ULID_RE.test(s);
}
