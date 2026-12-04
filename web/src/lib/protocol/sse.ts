// SSE 帧解析（W.04.02 §4、§6.3 第 1 步），按 WHATWG SSE 规范；纯函数，不做网络和映射。

// event 缺省为 'message'
export type SseFrame = { id?: string; event: string; data: string };

// 返回的函数每收到一段解码后的文本调用一次；帧可以跨段切开。
// 行尾支持 \n、\r\n、\r；':' 开头是注释（心跳）；retry 字段忽略（退避由 W.04.02 §6.4 决定）。
export function createSseParser(
  onFrame: (f: SseFrame) => void,
  onBytes: () => void,
): (chunk: string) => void {
  let buf = '';
  let skipLf = false;
  let data: string[] = [];
  let hasData = false;
  let event = '';
  let id: string | undefined;

  function reset(): void {
    data = [];
    hasData = false;
    event = '';
    id = undefined;
  }

  function line(l: string): void {
    if (l === '') {
      if (hasData) {
        const f: SseFrame = { event: event === '' ? 'message' : event, data: data.join('\n') };
        if (id !== undefined) f.id = id;
        onFrame(f);
      }
      reset();
      return;
    }
    if (l.startsWith(':')) return;
    const i = l.indexOf(':');
    const name = i < 0 ? l : l.slice(0, i);
    let v = i < 0 ? '' : l.slice(i + 1);
    if (v.startsWith(' ')) v = v.slice(1);
    if (name === 'data') {
      data.push(v);
      hasData = true;
    } else if (name === 'event') {
      event = v;
    } else if (name === 'id' && !v.includes('\0')) {
      id = v;
    }
  }

  return (chunk: string): void => {
    if (chunk.length === 0) return;
    onBytes();
    let s = chunk;
    // 上一段以 \r 结尾、这一段以 \n 开头：是同一个 \r\n
    if (skipLf && s.startsWith('\n')) s = s.slice(1);
    skipLf = false;
    buf += s;
    let start = 0;
    for (let i = 0; i < buf.length; i++) {
      const c = buf[i];
      if (c !== '\n' && c !== '\r') continue;
      line(buf.slice(start, i));
      if (c === '\r') {
        if (i + 1 < buf.length) {
          if (buf[i + 1] === '\n') i++;
        } else {
          skipLf = true;
        }
      }
      start = i + 1;
    }
    buf = buf.slice(start);
  };
}
