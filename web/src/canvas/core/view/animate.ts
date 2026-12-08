// W.06.02 §4、§6.6：动效令牌解析（时长、缓动曲线）。
const easeOutCubic = (t: number): number => 1 - (1 - t) ** 3;

export function parseMs(token: string): number {
  const m = /^\s*(\d*\.?\d+)\s*(ms|s)\s*$/.exec(token);
  if (!m) return 0;
  const n = Number(m[1]);
  if (!Number.isFinite(n)) return 0;
  return m[2] === 's' ? n * 1000 : n;
}

export function parseEase(token: string): (t: number) => number {
  const m = /^\s*cubic-bezier\(([^)]*)\)\s*$/.exec(token);
  const p = m?.[1]?.split(',').map((s) => Number(s.trim()));
  if (!p || p.length !== 4 || p.some((v) => !Number.isFinite(v))) return easeOutCubic;
  const [x1, y1, x2, y2] = p as [number, number, number, number];
  if (x1 < 0 || x1 > 1 || x2 < 0 || x2 > 1) return easeOutCubic;
  const bx = (t: number): number => 3 * (1 - t) ** 2 * t * x1 + 3 * (1 - t) * t * t * x2 + t ** 3;
  const by = (t: number): number => 3 * (1 - t) ** 2 * t * y1 + 3 * (1 - t) * t * t * y2 + t ** 3;
  return (x: number): number => {
    if (x <= 0) return 0;
    if (x >= 1) return 1;
    let lo = 0;
    let hi = 1;
    for (let i = 0; i < 40; i++) {
      const mid = (lo + hi) / 2;
      if (bx(mid) < x) lo = mid;
      else hi = mid;
    }
    return by((lo + hi) / 2);
  };
}
