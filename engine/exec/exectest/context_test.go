package exectest_test

import (
	"context"
	"github.com/mio-cc/anywhere-door/engine/blob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/exectest"
	"github.com/mio-cc/anywhere-door/engine/graph"
	"github.com/mio-cc/anywhere-door/engine/schema"
	"github.com/mio-cc/anywhere-door/gen"
	"io"
	"reflect"
	"strings"
	"testing"
)

type view struct{ schema.View }

func (view) RoleCard(ref string) (*gen.Rolecard, bool) { return &gen.Rolecard{}, ref == "r@1" }

type mem struct{ data string }

func (m *mem) Put(_ context.Context, r io.Reader, _ string) (blob.Ref, error) {
	b, err := io.ReadAll(r)
	m.data = string(b)
	return "test-ref", err
}
func (m *mem) Get(_ context.Context, r blob.Ref) (io.ReadCloser, blob.Meta, error) {
	if r != "test-ref" {
		return nil, blob.Meta{}, blob.ErrNotFound
	}
	return io.NopCloser(strings.NewReader(m.data)), blob.Meta{Size: int64(len(m.data))}, nil
}
func (m *mem) Stat(ctx context.Context, r blob.Ref) (blob.Meta, error) {
	if r != "test-ref" {
		return blob.Meta{}, blob.ErrNotFound
	}
	return blob.Meta{Size: int64(len(m.data))}, nil
}
func TestFixture(t *testing.T) {
	t.Run("E1415-T5 基础节点上下文", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		n := &graph.Node{}
		loc := gen.Loc{}
		f := exectest.Fixture{RunID: "test", Node: n, Loc: loc, Params: exec.Params{"a": 1}, Meta: map[string]any{"b": 2}, View: view{}, Providers: map[string]bool{"p": true}, Wired: map[string]bool{"items": true, "endpoint": true}, Blobs: &mem{}}
		rc := exectest.New(ctx, nil, f)
		if rc.RunID() != "test" || rc.Node() != n || !reflect.DeepEqual(rc.Loc(), loc) || rc.Params()["a"] != 1 || rc.Meta()["b"] != 2 || !rc.HasProvider("p") || rc.HasProvider("unknown") || !rc.HasOutput("items") || !rc.HasOutput("endpoint") || rc.HasOutput("result") {
			t.Fatal("替身未使用注入的值")
		}
		if _, ok := rc.View().RoleCard("r@1"); !ok {
			t.Fatal("角色卡缺失")
		}
		ref, err := rc.Blobs().Put(rc, strings.NewReader("text"), "text/plain")
		if err != nil {
			t.Fatal(err)
		}
		rd, _, err := rc.Blobs().Get(rc, ref)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rd)
		if ce := rd.Close(); ce != nil || err != nil || string(b) != "text" {
			t.Fatal(string(b), err, ce)
		}
		cancel()
		if rc.Err() != context.Canceled {
			t.Fatal(rc.Err())
		}
	})
}
