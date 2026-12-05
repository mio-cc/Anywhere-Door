package run

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mio-cc/anywhere-door/engine/authz"
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/gen"
)

// headVersion 与 op.Head 相同：读 head。
const headVersion int64 = -1

// StartRequest 见 E.16.01 §4。Version 为 0 表示最新。
type StartRequest struct {
	GraphID, Branch string
	Version         int64
	Inputs          map[string]json.RawMessage
	Budget          *gen.Budget // §4 写作 obs.Budget；obs 无此类型，按 C.09 §3 的 gen.Budget
	By              gen.Actor
	SessionID       *gen.Ulid
	ReplayOf        string
	ForkOf          string
	ForkSeq         int64
	ForkLoc         *gen.Loc
}

// GraphReader 是读图入口；op.Pipeline 满足它。
type GraphReader interface {
	Read(ctx context.Context, graphID, branch string, version int64) (*graph.Graph, []gen.Diag, error)
}

// ErrStartDeps 表示启动依赖没有组装完整。
var ErrStartDeps = errors.New("run start: incomplete dependencies")

// ErrForbidden 表示授权没有放行 run.start。
var ErrForbidden = errors.New("run start: not allowed")

// starter 完成派发前的启动事务，不启动 goroutine。
type starter struct {
	store     store.Store
	blobs     blob.Store
	registry  *schema.Registry
	executors *exec.Registry
	authz     authz.Checker
	graphs    GraphReader
	now       func() time.Time
	newID     func() gen.Ulid
	owner     string
	lease     time.Duration
	hub       *obs.Hub
	seed      func() int64
}

type prepared struct {
	meta    gen.RunMeta
	snap    *Snapshot
	created gen.RunEvent
}

// prepare 按 §5 第 1 条：授权 → 读图 → 校验与冻结预检 → 快照存工作区 → 建 run → run.created → 租约。
// 任一步失败都不建 run；后三步在同一事务里，提交后才广播。
func (s *starter) prepare(ctx context.Context, req StartRequest) (*prepared, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.store == nil || s.blobs == nil || s.registry == nil || s.executors == nil || s.authz == nil ||
		s.graphs == nil || s.now == nil || s.newID == nil || s.owner == "" || s.lease <= 0 {
		return nil, ErrStartDeps
	}
	if req.By.ID == "" || req.By.Kind == "" || req.GraphID == "" {
		return nil, errors.New("run start: actor and graph id required")
	}
	if req.Version < 0 {
		return nil, errors.New("run start: version must be non-negative")
	}
	res := s.authz.Check(ctx, authz.Request{Actor: req.By, Action: gen.ActRunStart, Target: authz.Target{Graph: req.GraphID}})
	if res.Effect != authz.EffectAllow {
		return nil, ErrForbidden
	}
	branch := req.Branch
	if branch == "" {
		branch = "main"
	}
	version := req.Version
	if version == 0 {
		version = headVersion
	}
	g, diags, err := s.graphs.Read(ctx, req.GraphID, branch, version)
	if err != nil {
		return nil, fmt.Errorf("run start: read graph %s: %w", req.GraphID, err)
	}
	if schema.HasError(diags) {
		return nil, &ValidationError{Diags: diags}
	}
	if g == nil || g.ID() != req.GraphID || (req.Version != 0 && g.Version() != req.Version) {
		return nil, errors.New("run start: graph read back does not match request")
	}
	var seed int64
	if s.seed != nil {
		seed = s.seed()
	}
	inputs := req.Inputs
	if inputs == nil {
		inputs = map[string]json.RawMessage{}
	}
	snap, err := FreezeSnapshot(g, s.registry, s.executors, SnapshotOptions{Inputs: inputs, Budget: req.Budget, Seed: seed})
	if err != nil {
		return nil, err
	}
	id := s.newID()
	if id == "" {
		return nil, errors.New("run start: empty run id")
	}
	put := func(v any) (gen.WsRef, error) {
		b, err := json.Marshal(v)
		if err != nil {
			return "", fmt.Errorf("run start: encode: %w", err)
		}
		ref, err := s.blobs.Put(ctx, bytes.NewReader(b), "application/json")
		if err != nil {
			return "", fmt.Errorf("run start: put blob: %w", err)
		}
		return gen.WsRef(ref), nil
	}
	inputsRef, err := put(snap.Record.Inputs)
	if err != nil {
		return nil, err
	}
	snapRef, err := put(snap.Record)
	if err != nil {
		return nil, err
	}
	budget := json.RawMessage(`{}`)
	if snap.Record.Budget != nil {
		if budget, err = json.Marshal(snap.Record.Budget); err != nil {
			return nil, fmt.Errorf("run start: encode budget: %w", err)
		}
	}
	branchJSON, err := json.Marshal(branch)
	if err != nil {
		return nil, fmt.Errorf("run start: encode branch: %w", err)
	}
	hash := snap.RegistryHash
	hashJSON, err := json.Marshal(hash)
	if err != nil {
		return nil, fmt.Errorf("run start: encode registry hash: %w", err)
	}
	gid := gen.Ulid(req.GraphID)
	data, err := json.Marshal(gen.DataRunCreated{Branch: branchJSON, Budget: budget, GraphID: gid, GraphVersion: snap.GraphVersion,
		InputsRef: inputsRef, RegistryHash: hashJSON, SnapshotRef: snapRef})
	if err != nil {
		return nil, fmt.Errorf("run start: encode run.created: %w", err)
	}
	now := s.now().UTC()
	meta := gen.RunMeta{ID: id, GraphID: gid, GraphVersion: snap.GraphVersion, Branch: gen.Branch(branch), SessionID: req.SessionID,
		CreatedAt: gen.Timestamp{Time: now}, StartedBy: req.By, Status: gen.RunStatusPending, Kind: "run",
		RegistryHash: &hash, SnapshotRef: &snapRef}
	if req.ReplayOf != "" {
		r := gen.Ulid(req.ReplayOf)
		meta.ReplayOf = &r
	}
	if req.ForkOf != "" {
		f, seq := gen.Ulid(req.ForkOf), req.ForkSeq
		meta.ForkOf, meta.ForkSeq = &f, &seq
	}
	var created gen.RunEvent
	err = s.store.Tx(ctx, func(tx store.Store) error {
		m, err := tx.Runs().Create(ctx, meta)
		if err != nil {
			return fmt.Errorf("create run: %w", err)
		}
		meta = m
		w := obs.NewWriter(tx.Events(), nil, obs.WriterOpts{Now: func() time.Time { return now }})
		ev := gen.RunEvent{Actor: req.By, GraphID: &gid, SessionID: req.SessionID, Kind: gen.EvRunCreated, Data: data}
		if err := w.EmitRun(ctx, string(id), ev); err != nil {
			return fmt.Errorf("emit run.created: %w", err)
		}
		es, err := tx.Events().RunRange(ctx, string(id), 0, 2)
		if err != nil {
			return fmt.Errorf("read run.created: %w", err)
		}
		if len(es) != 1 {
			return fmt.Errorf("expected one run.created, got %d", len(es))
		}
		created = es[0]
		meta.LastSeq = created.Seq
		ok, err := tx.Runs().AcquireLease(ctx, string(id), s.owner, now, now.Add(s.lease))
		if err != nil {
			return fmt.Errorf("acquire lease: %w", err)
		}
		if !ok {
			return store.ErrLeaseHeld
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("run start: %w", err)
	}
	if s.hub != nil {
		s.hub.Publish(obs.StreamKey{Kind: obs.StreamRun, ID: string(id)}, created)
	}
	return &prepared{meta: meta, snap: snap, created: created}, nil
}
