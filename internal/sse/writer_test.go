package sse

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type testFrame struct {
	id      int64
	event   string
	data    []byte
	comment string
}

type responseCapture struct {
	header       http.Header
	mu           sync.Mutex
	body         bytes.Buffer
	status       int
	flushes      int
	writes       chan struct{}
	writeErr     error
	block        bool
	blockStarted chan struct{}
	deadlineSpan time.Duration
	deadlines    []time.Time
}

func newResponseCapture() *responseCapture {
	return &responseCapture{header: make(http.Header), writes: make(chan struct{}, 8)}
}

func (w *responseCapture) Header() http.Header { return w.header }

func (w *responseCapture) WriteHeader(status int) {
	w.mu.Lock()
	w.status = status
	w.mu.Unlock()
}

func (w *responseCapture) Write(p []byte) (int, error) {
	w.mu.Lock()
	if w.writeErr != nil {
		err := w.writeErr
		w.mu.Unlock()
		select {
		case w.writes <- struct{}{}:
		default:
		}
		return 0, err
	}
	if w.block {
		deadline := time.Time{}
		for _, d := range w.deadlines {
			if !d.IsZero() {
				deadline = d
			}
		}
		w.mu.Unlock()
		if w.blockStarted != nil {
			select {
			case w.blockStarted <- struct{}{}:
			default:
			}
		}
		if wait := time.Until(deadline); wait > 0 {
			time.Sleep(wait)
		}
		select {
		case w.writes <- struct{}{}:
		default:
		}
		return 0, context.DeadlineExceeded
	}
	n, err := w.body.Write(p)
	w.mu.Unlock()
	select {
	case w.writes <- struct{}{}:
	default:
	}
	return n, err
}

func (w *responseCapture) SetWriteDeadline(deadline time.Time) error {
	w.mu.Lock()
	w.deadlines = append(w.deadlines, deadline)
	if !deadline.IsZero() {
		w.deadlineSpan = time.Until(deadline)
	}
	w.mu.Unlock()
	return nil
}

func (w *responseCapture) FlushError() error {
	w.mu.Lock()
	w.flushes++
	w.mu.Unlock()
	return nil
}

func (w *responseCapture) snapshot() (string, int, int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.body.String(), w.status, w.flushes
}

func (w *responseCapture) deadlineDuration() time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.deadlineSpan
}

func TestB0503(t *testing.T) {
	t.Run("B0503-T1 心跳", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		frames := make(chan testFrame)
		ticks := make(chan time.Time, 2)
		w := newResponseCapture()
		closed := make(chan struct{}, 1)
		done := make(chan struct{})
		go func() {
			writeFramesWithTicker(ctx, w, frames, nil, func() { closed <- struct{}{} }, func(f testFrame) []byte {
				return frameBytes(f.id, f.event, f.data, f.comment)
			}, ticks)
			close(done)
		}()

		base := time.Date(2026, time.December, 10, 0, 0, 0, 0, time.UTC)
		for i := 0; i < 2; i++ {
			ticks <- base.Add(time.Duration(i+1) * 15 * time.Second)
			select {
			case <-w.writes:
			case <-time.After(time.Second):
				t.Fatal("虚拟 15 秒心跳没有写出")
			}
		}
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("ctx 取消后 writer 未退出")
		}
		<-closed

		body, status, flushes := w.snapshot()
		if strings.Count(body, ": ping\n\n") != 2 {
			t.Fatalf("40 秒内应收到至少两帧心跳，实际正文：%q", body)
		}
		if status != http.StatusOK {
			t.Errorf("HTTP 状态=%d，要 200", status)
		}
		if w.Header().Get("Content-Type") != "text/event-stream" || w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("X-Accel-Buffering") != "no" || w.Header().Get("Connection") != "keep-alive" {
			t.Errorf("SSE 响应头不完整：%v", w.Header())
		}
		if flushes < 3 {
			t.Errorf("响应头与每个心跳都应 Flush，实际 %d 次", flushes)
		}
		if got := string(frameBytes(7, "run.updated", []byte(`{"seq":7}`), "")); got != "event: run.updated\nid: 7\ndata: {\"seq\":7}\n\n" {
			t.Errorf("事件帧编码=%q", got)
		}
		prodCtx, prodCancel := context.WithCancel(context.Background())
		prodCancel()
		prod := newResponseCapture()
		prodClosed := false
		writeFrames(prodCtx, prod, make(chan testFrame), nil, func() { prodClosed = true }, func(f testFrame) []byte {
			return frameBytes(f.id, f.event, f.data, f.comment)
		})
		if !prodClosed {
			t.Fatal("生产 ticker writer 退出时未释放订阅")
		}
	})

	t.Run("B0503-T2 写超时", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		slow := newResponseCapture()
		slow.block = true
		slow.blockStarted = make(chan struct{}, 1)
		frames := make(chan testFrame, 1)
		frames <- testFrame{id: 1, event: "run.updated", data: []byte(`{}`)}
		closed := make(chan struct{}, 1)
		done := make(chan struct{})
		testTimeout := 100 * time.Millisecond
		go func() {
			writeFramesWithTimeout(ctx, slow, frames, nil, func() { closed <- struct{}{} }, func(f testFrame) []byte {
				return frameBytes(f.id, f.event, f.data, f.comment)
			}, nil, testTimeout)
			close(done)
		}()
		select {
		case <-slow.blockStarted:
		case <-time.After(time.Second):
			t.Fatal("慢 writer 没有进入阻塞写")
		}

		// 慢 writer 仍阻塞时，另一个 writer 应能正常处理帧。
		ctx2, cancel2 := context.WithCancel(context.Background())
		defer cancel2()
		healthy := newResponseCapture()
		frames2 := make(chan testFrame, 1)
		frames2 <- testFrame{id: 2, event: "session.updated", data: []byte(`{}`)}
		closed2 := make(chan struct{}, 1)
		done2 := make(chan struct{})
		go func() {
			writeFramesWithTicker(ctx2, healthy, frames2, nil, func() { closed2 <- struct{}{} }, func(f testFrame) []byte {
				return frameBytes(f.id, f.event, f.data, f.comment)
			}, nil)
			close(done2)
		}()
		select {
		case <-healthy.writes:
		case <-time.After(time.Second):
			t.Fatal("慢连接阻塞了健康 writer")
		}
		select {
		case <-done:
			t.Fatal("慢 writer 在超时前意外退出")
		default:
		}
		cancel2()
		select {
		case <-done2:
		case <-time.After(time.Second):
			t.Fatal("健康 writer 取消后未退出")
		}
		<-closed2
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("写 deadline 到期后慢 writer 未退出")
		}
		<-closed
		if span := slow.deadlineDuration(); span < testTimeout-5*time.Millisecond || span > testTimeout+5*time.Millisecond {
			t.Errorf("帧写入 deadline 间隔=%v，要 %v", span, testTimeout)
		}
		if writeTimeout != 10*time.Second {
			t.Errorf("生产写超时=%v，要 10 秒上限", writeTimeout)
		}
		body, _, _ := healthy.snapshot()
		if !strings.Contains(body, "event: session.updated") {
			t.Errorf("健康 writer 帧未输出：%q", body)
		}
	})

	t.Run("B0503-T3 服务关闭终止帧", func(t *testing.T) {
		stop := make(chan struct{})
		close(stop)
		frames1 := make(chan testFrame, 1)
		frames1 <- testFrame{id: 1, event: "run.updated", data: []byte(`{"seq":1}`)}
		frames2 := make(chan testFrame, 1)
		frames2 <- testFrame{id: 2, event: "session.updated", data: []byte(`{"seq":2}`)}

		ctx1, cancel1 := context.WithCancel(context.Background())
		defer cancel1()
		ctx2, cancel2 := context.WithCancel(context.Background())
		defer cancel2()
		slow := newResponseCapture()
		slow.block = true
		slow.blockStarted = make(chan struct{}, 1)
		healthy := newResponseCapture()
		closed1, closed2 := make(chan struct{}, 1), make(chan struct{}, 1)
		done1, done2 := make(chan struct{}), make(chan struct{})
		encode := func(f testFrame) []byte { return frameBytes(f.id, f.event, f.data, f.comment) }
		testTimeout := 250 * time.Millisecond
		go func() {
			writeFramesWithTimeout(ctx1, slow, frames1, stop, func() { closed1 <- struct{}{} }, encode, nil, testTimeout)
			close(done1)
		}()
		go func() {
			writeFramesWithTimeout(ctx2, healthy, frames2, stop, func() { closed2 <- struct{}{} }, encode, nil, testTimeout)
			close(done2)
		}()
		select {
		case <-slow.blockStarted:
		case <-time.After(time.Second):
			t.Fatal("慢 writer 没有进入 shutdown 阻塞写")
		}
		select {
		case <-healthy.writes:
		case <-time.After(time.Second):
			t.Fatal("慢 shutdown writer 阻塞了健康连接")
		}
		select {
		case <-done1:
			t.Fatal("慢 writer 应在健康 shutdown 帧写出时仍处于 deadline 阻塞")
		default:
		}
		select {
		case <-done2:
		case <-time.After(time.Second):
			t.Fatal("健康 writer 未在 shutdown 帧后退出")
		}
		select {
		case <-done1:
		case <-time.After(time.Second):
			t.Fatal("shutdown 写 deadline 到期后慢 writer 未退出")
		}
		<-closed1
		<-closed2
		if body, _, _ := slow.snapshot(); body != "" {
			t.Errorf("超时 writer 不应继续输出普通帧：%q", body)
		}
		if span := slow.deadlineDuration(); span < testTimeout-5*time.Millisecond || span > testTimeout+5*time.Millisecond {
			t.Errorf("shutdown 写超时 deadline=%v，要小于既有 10 秒上限的测试期限 %v", span, testTimeout)
		}
		if writeTimeout != 10*time.Second {
			t.Errorf("生产 shutdown 写超时=%v，要 10 秒上限", writeTimeout)
		}
		if body, _, flushes := healthy.snapshot(); body != "event: shutdown\n\n" || flushes < 2 {
			t.Errorf("健康 writer 应只发 shutdown 并 Flush：body=%q flushes=%d", body, flushes)
		}

		// 普通客户端断开只释放订阅，不发送服务关闭帧。
		ctx3, cancel3 := context.WithCancel(context.Background())
		cancel3()
		client := newResponseCapture()
		closed3 := make(chan struct{}, 1)
		writeFramesWithTicker(ctx3, client, make(chan testFrame), nil, func() { closed3 <- struct{}{} }, encode, nil)
		<-closed3
		if body, _, _ := client.snapshot(); strings.Contains(body, "event: shutdown") {
			t.Errorf("客户端断开不应收到 shutdown：%q", body)
		}
	})
}
