package fake

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mio-cc/anywhere-door/engine/llm"
)

type stubBase struct {
	calls []string
	cli   llm.Client
}

func (b *stubBase) Client(p, m string) (llm.Client, error) {
	b.calls = append(b.calls, "Client:"+p+"/"+m)
	return b.cli, nil
}
func (b *stubBase) ClientWithKey(p, m, k string) (llm.Client, error) {
	b.calls = append(b.calls, "ClientWithKey:"+p+"/"+m+"/"+k)
	return b.cli, nil
}
func (b *stubBase) Keys(p string) []string      { return []string{"k1"} }
func (b *stubBase) Fallbacks(p string) []string { return []string{"backup"} }
func (b *stubBase) Providers() []llm.ProviderConfig {
	return []llm.ProviderConfig{{Name: "real", Protocol: "chat_completions"}}
}

func TestDemoSource(t *testing.T) {
	t.Run("E1008-T5 演示模型源", func(t *testing.T) {
		real := New(llm.Caps{})
		base := &stubBase{cli: real}
		s := NewDemoSource(base)

		ps := s.Providers()
		if len(ps) != 2 || ps[0].Name != "fake" || ps[1].Name != "real" {
			t.Fatalf("fake 在前、真实提供方保留：%+v", ps)
		}
		if !reflect.DeepEqual(ps, s.Providers()) {
			t.Error("Providers 返回值应当稳定")
		}
		want := llm.Target{Provider: "fake", Model: "large-model"}
		first, second := s.DefaultModel(), s.DefaultModel()
		if first != want || second != want {
			t.Errorf("DefaultModel 应当稳定为 fake/large-model：%+v %+v", first, second)
		}

		// fake 调用不联网、返回示例数据，可以反复调用
		c, err := s.Client("fake", "large-model")
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			st, err := c.Complete(context.Background(), llm.Req{Model: "large-model"})
			if err != nil {
				t.Fatal(err)
			}
			r, err := llm.Collect(st)
			if err != nil || r.Text == "" || r.Finish != llm.FinishStop {
				t.Fatalf("第 %d 次应当返回示例数据：%+v %v", i+1, r, err)
			}
		}
		if len(base.calls) != 0 {
			t.Errorf("fake 调用不应转发给 base：%v", base.calls)
		}
		var le *llm.Error
		if _, err := s.Client("fake", "other"); !errors.As(err, &le) || le.Code != "model_not_found" {
			t.Errorf("fake 没有的模型应当报错：%v", err)
		}

		// 真实提供方转发
		if got, err := s.Client("real", "m"); err != nil || got != llm.Client(real) {
			t.Errorf("Client 应当转发给 base：%v", err)
		}
		if _, err := s.ClientWithKey("real", "m", "k1"); err != nil {
			t.Error(err)
		}
		if !reflect.DeepEqual(base.calls, []string{"Client:real/m", "ClientWithKey:real/m/k1"}) {
			t.Errorf("转发记录：%v", base.calls)
		}
		if !reflect.DeepEqual(s.Keys("real"), []string{"k1"}) || !reflect.DeepEqual(s.Fallbacks("real"), []string{"backup"}) {
			t.Error("Keys、Fallbacks 应当转发给 base")
		}
		if s.Keys("fake") != nil || s.Fallbacks("fake") != nil {
			t.Error("fake 没有 keys 和 fallback")
		}

		// base 为 nil：只有 fake
		only := NewDemoSource(nil)
		if ps := only.Providers(); len(ps) != 1 || ps[0].Name != "fake" {
			t.Errorf("base 为 nil 时只有 fake：%+v", ps)
		}
		if _, err := only.Client("real", "m"); !errors.As(err, &le) || le.Code != "provider_not_found" {
			t.Errorf("base 为 nil 时其他提供方应当报错：%v", err)
		}
	})
}
