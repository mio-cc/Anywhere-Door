package run

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/gen"
)

const (
	viewInterval = 2 * time.Second
	viewStride   = 200
	viewVersion  = 1
)

type viewIndex interface {
	PutView(context.Context, string, int64, string) error
	ViewBefore(context.Context, string, int64) (int64, string, bool, error)
}

// viewImage 是状态重放的内部检查点（hx_run_views），不是 HTTP RunView，也不是执行器检查点。
type viewImage struct {
	Version int                      `json:"version"`
	ID      gen.Ulid                 `json:"run_id"`
	Seq     int64                    `json:"seq"`
	Status  gen.RunStatus            `json:"status"`
	Nodes   map[string]gen.NodeState `json:"nodes"`
}

// viewWriter 由一次运行的单写者使用：每 2 秒或 200 条事件一份，终态必存。
type viewWriter struct {
	id      gen.Ulid
	index   viewIndex
	blobs   blob.Store
	lastSeq int64
	lastAt  time.Time
}

func newViewWriter(id gen.Ulid, index viewIndex, blobs blob.Store, started time.Time) *viewWriter {
	return &viewWriter{id: id, index: index, blobs: blobs, lastAt: started}
}

func (w *viewWriter) maybeSave(ctx context.Context, p *Projection, now time.Time) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if p == nil || w.id == "" || p.id != w.id || p.seq < w.lastSeq {
		return false, errors.New("视图快照：运行或序号不一致")
	}
	if p.seq == w.lastSeq {
		return false, nil
	}
	if !gen.RunIsTerminal(p.status) && p.seq-w.lastSeq < viewStride && now.Sub(w.lastAt) < viewInterval {
		return false, nil
	}
	b, err := json.Marshal(viewImage{viewVersion, p.id, p.seq, p.status, p.nodes})
	if err != nil {
		return false, err
	}
	ref, err := w.blobs.Put(ctx, bytes.NewReader(b), "application/json")
	if err != nil {
		return false, err
	}
	if err = w.index.PutView(ctx, string(p.id), p.seq, string(ref)); err != nil {
		return false, err
	}
	w.lastAt, w.lastSeq = now, p.seq
	return true, nil
}

// replayAt 只用同一运行、不晚于 through 的快照；已索引的快照损坏即报错，不伪装成空视图。
func replayAt(ctx context.Context, h history, index viewIndex, blobs blob.Reader, id gen.Ulid, through int64) (*Projection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if id == "" || through < 0 {
		return nil, errors.New("视图快照：无效的运行或序号")
	}
	seq, raw, ok, err := index.ViewBefore(ctx, string(id), through)
	if err != nil {
		return nil, err
	}
	if !ok {
		return Replay(ctx, h, id, through)
	}
	if seq < 1 || seq > through {
		return nil, errors.New("视图快照：索引序号越界")
	}
	ref, err := blob.ParseRef(raw)
	if err != nil {
		return nil, err
	}
	rd, _, err := blobs.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	b, readErr := io.ReadAll(rd) // 读到 EOF 完成哈希校验
	if err := errors.Join(readErr, rd.Close()); err != nil {
		return nil, err
	}
	var v viewImage
	if err = json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	if v.Version != viewVersion || v.ID != id || v.Seq != seq || v.Nodes == nil || !validRunState(v.Status) {
		return nil, fmt.Errorf("视图快照：内容与索引不符（运行 %s，序号 %d）", id, seq)
	}
	for k, s := range v.Nodes {
		if k == "" || !validNodeState(s) || gen.RunIsTerminal(v.Status) && !gen.NodeIsTerminal(s) {
			return nil, errors.New("视图快照：无效的节点状态")
		}
	}
	return replayFrom(ctx, h, &Projection{id: id, status: v.Status, seq: seq, nodes: v.Nodes}, through)
}

func validRunState(s gen.RunStatus) bool {
	return gen.RunIsTerminal(s) || s == gen.RunStatusPending || s == gen.RunStatusRunning || s == gen.RunStatusPaused
}

func validNodeState(s gen.NodeState) bool {
	return gen.NodeIsTerminal(s) || s == gen.NodeStateIdle || s == gen.NodeStateQueued || s == gen.NodeStateRunning || s == gen.NodeStateWaiting
}
