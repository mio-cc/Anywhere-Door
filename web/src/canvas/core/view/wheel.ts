// W.06.02 §6.4：滚轮与触控板意图判定（纯函数）。
export type WheelIntent = { kind: 'zoom'; f: number } | { kind: 'pan'; dx: number; dy: number };

const STEP = 1.1;

function clampF(f: number): number {
  return Math.min(2, Math.max(0.5, f));
}

export function readWheel(
  e: Pick<WheelEvent, 'deltaX' | 'deltaY' | 'deltaMode' | 'ctrlKey' | 'metaKey'>,
): WheelIntent {
  const { deltaX, deltaY, deltaMode } = e;
  if ((e.ctrlKey || e.metaKey) && Math.abs(deltaY) < 50 && deltaMode === 0) {
    return { kind: 'zoom', f: clampF(STEP ** (-deltaY / 10)) };
  }
  if (deltaMode === 1 || deltaMode === 2) {
    return { kind: 'zoom', f: clampF(STEP ** -Math.sign(deltaY)) };
  }
  if (deltaMode === 0 && deltaX === 0 && Math.abs(deltaY) >= 50) {
    return { kind: 'zoom', f: clampF(STEP ** (-deltaY / 100)) };
  }
  return { kind: 'pan', dx: -deltaX, dy: -deltaY };
}
