package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/mio-cc/anywhere-door/engine/authz"
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/builtin"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/llm/fake"
	"github.com/mio-cc/anywhere-door/engine/llm/protocol/chat"
	"github.com/mio-cc/anywhere-door/engine/llm/protocol/messages"
	"github.com/mio-cc/anywhere-door/engine/llm/protocol/responses"
	"github.com/mio-cc/anywhere-door/engine/llm/quirks"
	"github.com/mio-cc/anywhere-door/engine/obs"
	"github.com/mio-cc/anywhere-door/engine/op"
	"github.com/mio-cc/anywhere-door/engine/run"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/engine/tools"
	"github.com/mio-cc/anywhere-door/gen"
)

// basePrompt 是系统底座在 Assets 里的位置（根就是仓库的 schema/）。
const basePrompt = "builtin/prompts/base.zh.md"

// runLease 是运行租约时长。Deps 没有这一项（E.01.01 §4），M1 固定一分钟。
const runLease = time.Minute

// Deps 是内核的全部依赖（M1）。指针、接口为 nil 表示没有这一项；必填项缺失时 New 返回错误（E01-T2）。
type Deps struct {
	Store    store.Store    // 必填
	Blobs    blob.Store     // 必填
	Clock    sched.Clock    // 必填：生产用 sched.RealClock，测试用 sched.NewVirtualClock
	Secrets  SecretResolver // 必填：按密钥名取密钥（S.03-R3）
	Assets   fs.FS          // 必填：仓库 schema/ 目录的只读视图（根就是 schema/）
	Models   ModelConfig    // 模型提供方配置；可以为空
	Tools    ToolConfig     // 工具配置；可以为空
	Pools    sched.Config   // 资源池配置
	Instance string         // 必填：进程实例 ID（运行租约的 owner）
	Logger   *slog.Logger   // nil 时丢弃
}

// ModelConfig 是模型提供方配置（models.providers）。
type ModelConfig struct {
	Providers []llm.ProviderConfig
	Demo      bool // 演示模式（--fake-llm）：由 E.10.08 的 fake.NewDemoSource 包装已注册的模型源
}

// ToolConfig 是工具配置：工具在组装处显式给出，不用 init。
type ToolConfig struct {
	Tools []tools.Impl
}

// SecretResolver 按密钥名取密钥，只在发请求的那一刻调用（S.03-R3）。
type SecretResolver interface {
	Resolve(ctx context.Context, name string) (string, error)
}

// Engine 是组装好的内核；所有部件都挂在它上面（E-R3）。
type Engine struct {
	store    store.Store
	blobs    blob.Store
	hub      *obs.Hub
	events   *obs.Writer
	registry *schema.Registry
	models   *llm.Registry
	source   llm.Source // 运行管理器用的模型源；演示模式下是 DemoSource
	demo     bool
	ops      *op.Pipeline
	runs     *run.Manager
	execs    *exec.Registry
	cancel   context.CancelFunc
}

// New 按依赖顺序组装内核（E.01.01 §5 第 1 条）；失败时不留下半组装的 Engine。
func New(d Deps) (*Engine, error) {
	if err := checkDeps(d); err != nil {
		return nil, err
	}
	log := d.Logger
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	reg := schema.NewRegistry(schema.Options{Logger: log})
	if err := reg.LoadBuiltin(d.Assets); err != nil {
		return nil, fmt.Errorf("engine: 加载内置资产: %w", err)
	}
	base, err := fs.ReadFile(d.Assets, basePrompt)
	if err != nil {
		return nil, fmt.Errorf("engine: 读系统底座 %s: %w", basePrompt, err)
	}
	if strings.TrimSpace(string(base)) == "" {
		return nil, fmt.Errorf("engine: 系统底座 %s 是空的", basePrompt)
	}

	hub := obs.NewHub(1024)
	events := obs.NewWriter(d.Store.Events(), hub, obs.WriterOpts{Now: d.Clock.Now})

	caps, err := quirks.Load(quirks.Files)
	if err != nil {
		return nil, fmt.Errorf("engine: 加载厂商差异表: %w", err)
	}
	models := llm.NewRegistry([]llm.Protocol{chat.New(), responses.New(), messages.New()}, caps, d.Secrets, llm.Options{Logger: log})
	if err := models.SetProviders(d.Models.Providers); err != nil {
		return nil, fmt.Errorf("engine: 模型提供方配置: %w", err)
	}
	// 演示模式：DemoSource 包装已注册的模型源（E.01.01 §5 第 3 条）。
	var source llm.Source = models
	if d.Models.Demo {
		source = fake.NewDemoSource(models)
	}

	treg := tools.NewRegistry()
	for _, t := range d.Tools.Tools {
		if err := treg.Register(t); err != nil {
			return nil, fmt.Errorf("engine: 注册工具: %w", err)
		}
	}
	pools := sched.NewPools(d.Pools, d.Clock)

	ops := op.New(op.Options{Repo: NewOpStore(d.Store), View: reg.Live(), Authz: authz.Fixed{}, Now: d.Clock.Now,
		NewID: func() string { return ulid.Make().String() }, Logger: log})

	clock := d.Clock
	msvc := run.NewModelService(source, run.ModelOptions{Now: clock.Now, Sleep: func(ctx context.Context, dur time.Duration) error {
		select {
		case <-clock.After(dur):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}})
	tsvc := run.NewToolService(run.ToolOptions{Registry: treg, Now: clock.Now,
		Pool: func(name string) tools.Limiter { return pools.Snapshot().Get("tool:" + name) }})

	ctx, cancel := context.WithCancel(context.Background())
	cfg := run.ManagerConfig{Store: d.Store, Blobs: d.Blobs, Registry: reg, Executors: exec.NewRegistry(), Authz: authz.Fixed{},
		Graphs: ops, Clock: clock, NewID: func() gen.Ulid { return gen.Ulid(ulid.Make().String()) }, Owner: d.Instance,
		Lease: runLease, Hub: hub, Pools: pools, Logger: log, Context: ctx, Models: msvc, Tools: tsvc}

	// Agent、上下文装配执行器的钩子是进程级的（manager.go Executors 注释），先用临时管理器取出，
	// 再用 NewM1 收成六项表，交给正式的管理器（E.01.01 §5 第 4 条）。
	boot, err := run.NewManager(cfg)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("engine: 运行管理器: %w", err)
	}
	a, c, err := boot.Executors()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("engine: 执行器: %w", err)
	}
	a.Base = string(base)
	execs, err := builtin.NewM1(a, c)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("engine: 执行器表: %w", err)
	}
	cfg.Executors = execs
	runs, err := run.NewManager(cfg)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("engine: 运行管理器: %w", err)
	}

	return &Engine{store: d.Store, blobs: d.Blobs, hub: hub, events: events, registry: reg, models: models,
		source: source, demo: d.Models.Demo, ops: ops, runs: runs, execs: execs, cancel: cancel}, nil
}

func checkDeps(d Deps) error {
	var miss []string
	if d.Store == nil {
		miss = append(miss, "Store")
	}
	if d.Blobs == nil {
		miss = append(miss, "Blobs")
	}
	if d.Clock == nil {
		miss = append(miss, "Clock")
	}
	if d.Secrets == nil {
		miss = append(miss, "Secrets")
	}
	if d.Assets == nil {
		miss = append(miss, "Assets")
	}
	if strings.TrimSpace(d.Instance) == "" {
		miss = append(miss, "Instance")
	}
	if len(miss) > 0 {
		return errors.New("engine: 缺必需依赖: " + strings.Join(miss, "、"))
	}
	return nil
}

func (e *Engine) Store() store.Store         { return e.store }
func (e *Engine) Blobs() blob.Store          { return e.blobs }
func (e *Engine) Hub() *obs.Hub              { return e.hub }
func (e *Engine) Events() *obs.Writer        { return e.events }
func (e *Engine) Registry() *schema.Registry { return e.registry }
func (e *Engine) Ops() *op.Pipeline          { return e.ops }
func (e *Engine) Runs() *run.Manager         { return e.runs }
func (e *Engine) Authz() authz.Checker       { return authz.Fixed{} }

// Models 返回运行管理器用的模型源：演示模式下是 DemoSource，否则是 llm.Registry（E.01.01 §5 第 3 条）。
func (e *Engine) Models() llm.Source { return e.source }

// DefaultModel 在演示模式下返回 fake/large-model；否则返回 false。
func (e *Engine) DefaultModel() (llm.Target, bool) {
	if !e.demo {
		return llm.Target{}, false
	}
	return llm.Target{Provider: fake.DemoProvider, Model: fake.DemoModel}, true
}
func (e *Engine) Executors() (*exec.Registry, error) { return e.execs, nil }

// closeWait 是 Close 等在飞运行到安全点的上限（E.01.01 §5 第 5 条、B.01 §4）。
const closeWait = 10 * time.Second

// Close 只关内核自己建的东西（E.01.01 §5 第 5 条）：停止派发 → 等在飞运行到安全点（最多 10 秒）→ 刷新事件写入。
// obs.Writer 返回时事件已落库，没有缓冲要刷；Store、Blobs 由调用方关闭。
func (e *Engine) Close(ctx context.Context) error {
	// 先停止派发（管理器与调度循环共用的生命周期 context），再由运行管理器拒绝新启动、
	// 等在途 Start 与全部活动句柄（E.01.01 §5 第 5 条、E.16.08）。
	e.cancel()
	wctx, stop := context.WithTimeout(ctx, closeWait)
	defer stop()
	if err := e.runs.Shutdown(wctx); err != nil {
		return fmt.Errorf("engine: 关闭时等待运行退出: %w", err)
	}
	return ctx.Err()
}
