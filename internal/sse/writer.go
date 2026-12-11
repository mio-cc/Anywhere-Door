package sse

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	heartbeatInterval = 15 * time.Second
	writeTimeout      = 10 * time.Second
)

func writeFrames[T any](ctx context.Context, w http.ResponseWriter, frames <-chan T, stop <-chan struct{}, closeSub func(), encode func(T) []byte) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	writeFramesWithTicker(ctx, w, frames, stop, closeSub, encode, ticker.C)
}

func writeFramesWithTicker[T any](ctx context.Context, w http.ResponseWriter, frames <-chan T, stop <-chan struct{}, closeSub func(), encode func(T) []byte, ticks <-chan time.Time) {
	writeFramesWithTimeout(ctx, w, frames, stop, closeSub, encode, ticks, writeTimeout)
}

func writeFramesWithTimeout[T any](ctx context.Context, w http.ResponseWriter, frames <-chan T, stop <-chan struct{}, closeSub func(), encode func(T) []byte, ticks <-chan time.Time, timeout time.Duration) {
	if closeSub != nil {
		defer closeSub()
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Connection", "keep-alive")

	rc := http.NewResponseController(w)
	w.WriteHeader(http.StatusOK)
	if err := rc.Flush(); err != nil {
		return
	}

	for {
		if stopped(stop) {
			writeShutdown(w, rc, timeout)
			return
		}
		if ctx.Err() != nil {
			return
		}
		select {
		case <-stop:
			writeShutdown(w, rc, timeout)
			return
		case <-ctx.Done():
			return
		case frame, ok := <-frames:
			if !ok {
				return
			}
			if stopped(stop) {
				writeShutdown(w, rc, timeout)
				return
			}
			if ctx.Err() != nil {
				return
			}
			if err := writeFrameWithTimeout(w, rc, encode(frame), timeout); err != nil {
				return
			}
		case <-ticks:
			if stopped(stop) {
				writeShutdown(w, rc, timeout)
				return
			}
			if ctx.Err() != nil {
				return
			}
			if err := writeFrameWithTimeout(w, rc, []byte(": ping\n\n"), timeout); err != nil {
				return
			}
		}
	}
}

func stopped(stop <-chan struct{}) bool {
	if stop == nil {
		return false
	}
	select {
	case <-stop:
		return true
	default:
		return false
	}
}

func writeShutdown(w io.Writer, rc *http.ResponseController, timeout time.Duration) {
	_ = writeFrameWithTimeout(w, rc, []byte("event: shutdown\n\n"), timeout)
}

func writeFrameWithTimeout(w io.Writer, rc *http.ResponseController, frame []byte, timeout time.Duration) error {
	if err := rc.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	n, err := w.Write(frame)
	if err == nil && n != len(frame) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = rc.Flush()
	}
	if resetErr := rc.SetWriteDeadline(time.Time{}); err == nil {
		err = resetErr
	}
	return err
}

func frameBytes(id int64, event string, data []byte, comment string) []byte {
	var b strings.Builder
	if comment != "" {
		comment = strings.ReplaceAll(comment, "\r\n", "\n")
		for _, line := range strings.Split(comment, "\n") {
			fmt.Fprintf(&b, ": %s\n", line)
		}
		b.WriteByte('\n')
		return []byte(b.String())
	}
	if event != "" {
		fmt.Fprintf(&b, "event: %s\n", event)
	}
	fmt.Fprintf(&b, "id: %d\n", id)
	dataText := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, line := range strings.Split(dataText, "\n") {
		fmt.Fprintf(&b, "data: %s\n", line)
	}
	b.WriteByte('\n')
	return []byte(b.String())
}
