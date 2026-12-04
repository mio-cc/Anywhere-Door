import { describe, expect, test } from 'vitest';
import { createSseParser, type SseFrame } from './sse';

function mk(): { feed: (c: string) => void; frames: SseFrame[]; bytes: () => number } {
  const frames: SseFrame[] = [];
  let n = 0;
  const feed = createSseParser(
    (f) => frames.push(f),
    () => {
      n++;
    },
  );
  return { feed, frames, bytes: () => n };
}

describe('W.04.02 SSE 帧解析', () => {
  test('W0402-T1 解析', () => {
    const { feed, frames, bytes } = mk();
    // 多行 data、\r\n 换行、注释行
    feed(': ping\r\nid: 5\r\nevent: run.status\r\ndata: {"a":1,\r\ndata: "b":2}\r\n\r\n');
    // 跨 chunk 切开的帧（含切在 \r 与 \n 之间）
    feed('event: node.state\ndata: {"x"');
    feed(':1}\r');
    feed('\n\r\n');
    // 没有 event 的帧、单独 \r 换行、retry 忽略
    feed('retry: 3000\rdata: hello\r\r');
    // 只有注释的心跳不分发帧
    feed(': ping\n\n');

    expect(frames).toEqual([
      { id: '5', event: 'run.status', data: '{"a":1,\n"b":2}' },
      { event: 'node.state', data: '{"x":1}' },
      { event: 'message', data: 'hello' },
    ]);
    expect(bytes()).toBe(6);
  });
});
