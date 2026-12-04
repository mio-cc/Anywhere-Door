import { afterEach, describe, expect, test, vi } from 'vitest';
import type * as UlidModule from './ulid';

// 每个用例用一份新的模块实例，避免单调状态在用例之间串扰
async function fresh(): Promise<typeof UlidModule> {
  vi.resetModules();
  return await import('./ulid');
}

describe('W.04.01 ulid', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  test('W0401-T13 ULID：同一毫秒生成 1000 个严格递增、格式合法；小写不合法', async () => {
    const { newUlid, isUlid } = await fresh();
    const t = 1_700_000_000_000;
    const ids = Array.from({ length: 1000 }, () => newUlid(() => t));
    for (let i = 0; i < ids.length; i++) {
      const id = ids[i] ?? '';
      expect(isUlid(id)).toBe(true);
      expect(id).toHaveLength(26);
      if (i > 0) expect(id > (ids[i - 1] ?? '')).toBe(true);
    }
    expect(new Set(ids).size).toBe(1000);
    expect(isUlid('01ARYZ6S41TSV4RRFFQ69G5FAV')).toBe(true);
    expect(isUlid('01ARYZ6S41TSV4RRFFQ69G5FAV'.toLowerCase())).toBe(false);
    expect(isUlid('01J0000000000000000000000a')).toBe(false);
  });

  test('W0401-T13/time-prefix 时间戳编码与规范示例一致', async () => {
    const { newUlid } = await fresh();
    expect(newUlid(() => 1_469_918_176_385).slice(0, 10)).toBe('01ARYZ6S41');
  });

  test('W0401-T13/alphabet 排除 I L O U、长度不对、非法字符', async () => {
    const { isUlid } = await fresh();
    for (const bad of [
      '01ARYZ6S41TSV4RRFFQ69G5FAI',
      '01ARYZ6S41TSV4RRFFQ69G5FAL',
      '01ARYZ6S41TSV4RRFFQ69G5FAO',
      '01ARYZ6S41TSV4RRFFQ69G5FAU',
      '01ARYZ6S41TSV4RRFFQ69G5FA',
      '01ARYZ6S41TSV4RRFFQ69G5FAVX',
      '01ARYZ6S41TSV4RRFFQ69G5FA-',
      '',
    ]) {
      expect(isUlid(bad)).toBe(false);
    }
  });

  test('W0401-T13/clock-back 时钟回拨仍严格递增', async () => {
    const { newUlid } = await fresh();
    const a = newUlid(() => 2_000_000);
    const b = newUlid(() => 1_000_000);
    expect(b > a).toBe(true);
    expect(b.slice(0, 10)).toBe(a.slice(0, 10));
  });

  test('W0401-T13/overflow 随机部分溢出时借用下一毫秒', async () => {
    vi.stubGlobal('crypto', {
      getRandomValues: (arr: Uint8Array): Uint8Array => arr.fill(0xff),
    });
    const { newUlid } = await fresh();
    const a = newUlid(() => 5000);
    const b = newUlid(() => 5000);
    expect(b > a).toBe(true);
    const ref = await fresh();
    expect(b.slice(0, 10)).toBe(ref.newUlid(() => 5001).slice(0, 10));
  });
});
