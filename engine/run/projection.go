package run

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/gen"
)

// Projection 是运行的状态投影（K265）：只消费持久事件，按节点执行键记状态。由单写者拥有。
type Projection struct {
	id     gen.Ulid
	seq    int64
	status gen.RunStatus
	nodes  map[string]gen.NodeState
}

func NewProjection(id gen.Ulid) *Projection {
	return &Projection{id: id, nodes: make(map[string]gen.NodeState)}
}

func (p *Projection) Sequence() int64                  { return p.seq }
func (p *Projection) Status() gen.RunStatus            { return p.status }
func (p *Projection) States() map[string]gen.NodeState { return maps.Clone(p.nodes) }

// Apply 校验通过才推进游标；seq=0 的实时消息不属于持久日志。
func (p *Projection) Apply(e gen.RunEvent) error {
	if p.id == "" || e.RunID != p.id {
		return fmt.Errorf("投影：运行标识不匹配：%q", e.RunID)
	}
	if e.Seq != p.seq+1 {
		return fmt.Errorf("投影：需要序号 %d，收到 %d", p.seq+1, e.Seq)
	}
	if p.seq == 0 && e.Kind != gen.EvRunCreated {
		return fmt.Errorf("投影：首条事件不是 run.created")
	}
	switch e.Kind {
	case gen.EvRunCreated:
		if p.seq != 0 {
			return fmt.Errorf("投影：重复的 run.created，序号 %d", e.Seq)
		}
		p.status = gen.RunStatusPending
	case gen.EvRunStatus:
		var d gen.DataRunStatus
		if err := json.Unmarshal(e.Data, &d); err != nil {
			return fmt.Errorf("投影：序号 %d 的运行状态不可读：%w", e.Seq, err)
		}
		if p.status != d.From || !gen.RunCanTransition(d.From, d.To) {
			return fmt.Errorf("投影：序号 %d 的运行转换无效：当前 %s，事件 %s → %s", e.Seq, p.status, d.From, d.To)
		}
		if gen.RunIsTerminal(d.To) {
			for _, s := range p.nodes {
				if !gen.NodeIsTerminal(s) {
					return fmt.Errorf("投影：运行进入 %s 前仍有执行未终止", d.To)
				}
			}
		}
		p.status = d.To
	case gen.EvNodeState:
		if gen.RunIsTerminal(p.status) || e.Loc == nil || e.Loc.NodeID == "" {
			return fmt.Errorf("投影：序号 %d 的节点事件缺少有效运行或位置", e.Seq)
		}
		var d gen.DataNodeState
		if err := json.Unmarshal(e.Data, &d); err != nil {
			return fmt.Errorf("投影：序号 %d 的节点状态不可读：%w", e.Seq, err)
		}
		k := obs.ExecKey(*e.Loc)
		from, ok := p.nodes[k]
		if !ok {
			from = gen.NodeStateIdle
		}
		if from != d.From || !gen.NodeCanTransition(d.From, d.To) {
			return fmt.Errorf("投影：序号 %d，%s 当前 %s，事件 %s → %s", e.Seq, k, from, d.From, d.To)
		}
		p.nodes[k] = d.To
	}
	p.seq = e.Seq
	return nil
}

type history interface {
	RunRange(context.Context, string, int64, int) ([]gen.RunEvent, error)
}

// Replay 从空状态重放到 through（含）；不追赶读取期间新增的事件；失败不返回部分投影。
func Replay(ctx context.Context, h history, id gen.Ulid, through int64) (*Projection, error) {
	if id == "" || through < 0 {
		return nil, fmt.Errorf("投影：无效的运行或截止序号")
	}
	return replayFrom(ctx, h, NewProjection(id), through)
}

func replayFrom(ctx context.Context, h history, p *Projection, through int64) (*Projection, error) {
	for p.seq < through {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := h.RunRange(ctx, string(p.id), p.seq, int(min(through-p.seq, 200)))
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			return nil, fmt.Errorf("投影：日志在 %d 中断，期望到 %d", p.seq, through)
		}
		for _, e := range batch {
			if err := p.Apply(e); err != nil {
				return nil, err
			}
			if p.seq == through {
				break
			}
		}
	}
	return p, nil
}
