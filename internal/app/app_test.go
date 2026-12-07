package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/sched"
	"github.com/mio-cc/anywhere-door/engine/store/memstore"
)

type fakeSecrets struct{}

func (fakeSecrets) Resolve(context.Context, string) (string, error) {
	return "", errors.New("测试不发请求")
}

func testOptions(t *testing.T) Options {
	t.Helper()
	bs, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := memstore.New()
	t.Cleanup(func() { _ = st.Close() })
	return Options{Store: st, Blobs: bs, Clock: sched.NewVirtualClock(time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)),
		Secrets: fakeSecrets{}, Instance: "test"}
}

func TestB0600(t *testing.T) {
	t.Run("B0600-T1 打开与资产", func(t *testing.T) {
		a, err := Open(t.Context(), testOptions(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Close(context.Background()) })
		if n := len(a.Engine().Registry().Snapshot().NodeDefs()); n != 13 {
			t.Fatalf("内置节点定义 %d 个，要 13 个", n)
		}
		src := os.DirFS("../../schema")
		names, err := fs.Glob(src, "*.schema.json")
		if err != nil || len(names) == 0 {
			t.Fatalf("仓库 schema/ 下没有 *.schema.json：%v", err)
		}
		for _, n := range names {
			if _, err := fs.ReadFile(a.Assets(), n); err != nil {
				t.Errorf("Assets() 读不到 %s：%v", n, err)
			}
		}
		ex, err := fs.Glob(src, "examples/*")
		if err != nil || len(ex) == 0 {
			t.Fatalf("仓库 schema/examples/ 是空的：%v", err)
		}
		for _, n := range ex {
			if _, err := fs.Stat(a.Assets(), n); err == nil {
				t.Errorf("Assets() 不应读到 %s", n)
			}
		}
		// 副本与仓库源逐项一致由 assets 包的 TestAssetsCopyMatchesSource 核对；这里抽查根文件字节一致。
		for _, n := range names {
			want, _ := fs.ReadFile(src, n)
			got, _ := fs.ReadFile(a.Assets(), n)
			if string(want) != string(got) {
				t.Errorf("%s 的嵌入副本与仓库源不一致", n)
			}
		}
	})

	t.Run("B0600-T2 内核组装失败", func(t *testing.T) {
		o := testOptions(t)
		o.Instance = ""
		a, err := Open(t.Context(), o)
		if err == nil || a != nil {
			t.Fatal("缺 Instance 时 Open 应返回错误且不返回 App")
		}
		if !strings.Contains(err.Error(), "Instance") {
			t.Fatalf("错误里没写明缺的是 Instance：%v", err)
		}
	})
}
