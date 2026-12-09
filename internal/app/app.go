// Package app 是产品层入口：组装内核并交给接口层（B.06-R3，B.06.00）。
package app

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"

	"github.com/mio-cc/anywhere-door/engine"
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/gen"
	"github.com/mio-cc/anywhere-door/internal/app/assets"
	appblob "github.com/mio-cc/anywhere-door/internal/app/blob"
	"github.com/mio-cc/anywhere-door/internal/app/catalog"
	"github.com/mio-cc/anywhere-door/internal/app/graph"
	"github.com/mio-cc/anywhere-door/internal/app/ops"
	"github.com/mio-cc/anywhere-door/internal/app/runs"
	"github.com/mio-cc/anywhere-door/internal/app/session"
	"github.com/oklog/ulid/v2"
)

// 图服务的具名错误（B.06.00 §4，K426）：internal/api 用 errors.Is 或 Is* 判断，不依赖 engine 子包。
var (
	ErrNotFound     = graph.ErrNotFound
	ErrConflict     = graph.ErrConflict
	ErrInvalidGraph = graph.ErrInvalidGraph
)

func IsNotFound(err error) bool     { return errors.Is(err, ErrNotFound) }
func IsConflict(err error) bool     { return errors.Is(err, ErrConflict) }
func IsInvalidGraph(err error) bool { return errors.Is(err, ErrInvalidGraph) }

// Op 服务的具名错误（B.06.00 §4，K428/K429）。
var (
	ErrNodeLocked = ops.ErrNodeLocked
	ErrEstopped   = ops.ErrEstopped
	ErrForbidden  = ops.ErrForbidden
	ErrBadRequest = ops.ErrBadRequest
)

func IsNodeLocked(err error) bool { return errors.Is(err, ErrNodeLocked) }
func IsEstopped(err error) bool   { return errors.Is(err, ErrEstopped) }
func IsForbidden(err error) bool  { return errors.Is(err, ErrForbidden) }
func IsBadRequest(err error) bool { return errors.Is(err, ErrBadRequest) }

// ConflictDetails 取 409 graph_conflict 的 details（K428）。
func ConflictDetails(err error) (gen.GraphConflictDetails, bool) { return ops.ConflictDetails(err) }

// 运行服务的具名错误（K429/K431）。
var (
	ErrRunNotFound    = runs.ErrRunNotFound
	ErrRunState       = runs.ErrRunState
	ErrRunUnsupported = runs.ErrRunUnsupported
	ErrRunInvalid     = runs.ErrRunInvalid
)

func IsRunNotFound(err error) bool    { return errors.Is(err, ErrRunNotFound) }
func IsRunState(err error) bool       { return errors.Is(err, ErrRunState) }
func IsRunUnsupported(err error) bool { return errors.Is(err, ErrRunUnsupported) }
func IsRunInvalid(err error) bool     { return errors.Is(err, ErrRunInvalid) }

// 工作区内容服务的具名错误（B.06.06 §8）。
var (
	ErrBlobNotFound = appblob.ErrNotFound
	ErrBlobBadRef   = appblob.ErrBadRef
)

func IsBlobNotFound(err error) bool { return errors.Is(err, ErrBlobNotFound) }
func IsBlobBadRef(err error) bool   { return errors.Is(err, ErrBlobBadRef) }

// 会话服务的具名错误（B.06.09 §8）。
var (
	ErrSessionNotFound = session.ErrSessionNotFound
	ErrSessionInvalid  = session.ErrInvalid
)

func IsSessionNotFound(err error) bool { return errors.Is(err, ErrSessionNotFound) }
func IsSessionInvalid(err error) bool  { return errors.Is(err, ErrSessionInvalid) }

// 资源目录服务的具名错误（B.06.08 §8）。
var (
	ErrCatalogNotFound = catalog.ErrNotFound
	ErrCatalogInvalid  = catalog.ErrInvalid
)

func IsCatalogNotFound(err error) bool { return errors.Is(err, ErrCatalogNotFound) }
func IsCatalogInvalid(err error) bool  { return errors.Is(err, ErrCatalogInvalid) }

// DefQuery 是节点定义列表的筛选条件（B.06.08 §4）。
type DefQuery = catalog.DefQuery

// DefsService 是资源目录查询入口（B.06.08 §4）；前八方法第二返回值是结果所属快照的 Registry.Hash。
type DefsService interface {
	NodeDefs(ctx context.Context, q DefQuery) ([]gen.NodeDefItem, string, error)
	NodeDef(ctx context.Context, ref string) (gen.NodeDefItem, string, error)
	Types(ctx context.Context, layer string) ([]gen.TypeItem, string, error)
	Type(ctx context.Context, ref string) (gen.TypeItem, string, error)
	Recipes(ctx context.Context) ([]gen.RecipeItem, string, error)
	Recipe(ctx context.Context, ref string) (gen.RecipeItem, string, error)
	RoleCards(ctx context.Context) ([]gen.RolecardItem, string, error)
	RoleCard(ctx context.Context, ref string) (gen.RolecardItem, string, error)
	Compat(ctx context.Context, req gen.TypeCompatRequest) (gen.Assign, error)
}

// ModelService 是离线模型目录入口（B.06.08 §4）。
type ModelService interface {
	List(ctx context.Context) ([]gen.Model, error)
}

// 会话服务的查询与更新类型（B.06.09 §4）。
type (
	SessionListQuery = session.ListQuery
	SessionPatch     = session.SessionPatch
)

// SessionService 是接口层可用的 M1 会话入口（B.06.09 §4）。
type SessionService interface {
	Create(ctx context.Context, title string) (*gen.Session, error)
	Get(ctx context.Context, id string) (*gen.Session, error)
	List(ctx context.Context, q SessionListQuery) (gen.SessionPage, error)
	Update(ctx context.Context, id string, patch SessionPatch) (*gen.Session, error)
	Delete(ctx context.Context, id string) error
	AttachGraph(ctx context.Context, id, graphID string, makeActive bool) error
	DetachGraph(ctx context.Context, id, graphID string) error
}

// BlobService 是接口层唯一可以使用的工作区内容读取入口（B.06.06 §4）。
type BlobService interface {
	Open(ctx context.Context, actor gen.Actor, ref gen.WsRef) (io.ReadCloser, BlobMeta, error)
}

// BlobMeta 是脱敏后内容的元信息；Size 是脱敏后字节数。
type BlobMeta = appblob.Meta

// Op、运行服务的接口和查询类型（B.06.00 §4）。
type (
	OpsService   = ops.Service
	HistoryQuery = ops.HistoryQuery
	RunService   = runs.Service
	RunQuery     = runs.RunQuery
	NodeQuery    = runs.NodeQuery
)

// GraphHead 表示读最新版本。
const GraphHead = graph.Head

// 图服务的接口和请求 / 响应类型（B.06.00 §4）。
type (
	GraphService    = graph.Service
	GraphListQuery  = graph.ListQuery
	GraphPage       = gen.GraphMetaPage
	GraphCreate     = gen.GraphCreate
	GraphRead       = gen.GraphRead
	GraphMetaUpdate = gen.GraphMetaUpdate
	OpsApplied      = gen.OpsApplied
	GraphValidation = gen.GraphValidation
)

// Options 是 cmd/anydoor 准备好的东西（B.02 §5）。
type Options struct {
	Store    store.Store // 已打开、已迁移
	Blobs    blob.Store
	Clock    sched.Clock           // nil：sched.RealClock
	Secrets  engine.SecretResolver // 平台层的 secret.Store
	Models   engine.ModelConfig    // 提供方配置、演示模式
	Pools    sched.Config
	Instance string
	Logger   *slog.Logger
}

// App 是产品层给接口层的入口；方法随各产品叶子交付逐个加。
type App struct {
	eng    *engine.Engine
	assets fs.FS
	graphs graph.Service
	ops    ops.Service
	runs   runs.Service
	blobs  appblob.Service  // B.06.06
	sess   SessionService   // B.06.09
	cat    *catalog.Service // B.06.08
}

// Open 组装内核；失败原样返回内核的错误，不留下半初始化的 App。
func Open(ctx context.Context, o Options) (*App, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	clock := o.Clock
	if clock == nil {
		clock = sched.RealClock
	}
	e, err := engine.New(engine.Deps{Store: o.Store, Blobs: o.Blobs, Clock: clock, Secrets: o.Secrets,
		Assets: assets.FS, Models: o.Models, Pools: o.Pools, Instance: o.Instance, Logger: o.Logger})
	if err != nil {
		return nil, err
	}
	newID := func() string { return ulid.Make().String() }
	gs := graph.New(e, graph.Options{Now: clock.Now, NewID: newID})
	ss := session.NewAppFacade(session.New(e, session.Options{Now: clock.Now, NewID: newID}))
	return &App{eng: e, assets: assets.FS, graphs: gs, ops: ops.New(e), runs: runs.New(e, runs.Options{}),
		blobs: appblob.New(e), sess: ss, cat: catalog.New(e, o.Models.Providers)}, nil
}

func (a *App) Engine() *engine.Engine { return a.eng }
func (a *App) Assets() fs.FS          { return a.assets }

// Graphs 是图服务（B.06.00 §4）。
func (a *App) Graphs() GraphService { return a.graphs }

// Ops 是 Op 服务（B.06.00 §4，K428/K429）。
func (a *App) Ops() OpsService { return a.ops }

// Runs 是运行服务（B.06.00 §4、§5 第 4 条，K431）。
func (a *App) Runs() RunService { return a.runs }

// Blobs 是工作区内容服务（B.06.06 §4）：已做引用可见性检查和二次脱敏。
func (a *App) Blobs() BlobService { return a.blobs }

// Sessions 是 M1 会话服务（B.06.09 §4）；App 生命周期内为同一实例。
func (a *App) Sessions() SessionService { return a.sess }

// Defs 是资源目录服务（B.06.08 §4）；与 Models 是同一服务的不同接口。
func (a *App) Defs() DefsService { return a.cat }

// Models 是离线模型目录（B.06.08 §4）。
func (a *App) Models() ModelService { return a.cat }

// Close 关闭内核自己建的东西；Store、Blobs 由调用方关闭。
func (a *App) Close(ctx context.Context) error {
	if a == nil || a.eng == nil {
		return errors.New("app: 未打开")
	}
	return a.eng.Close(ctx)
}
