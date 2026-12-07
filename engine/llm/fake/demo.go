package fake

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/gen"
)

// 演示模式的 fake 提供方与默认模型（设计文档 E.10.08 §4、§5）。
const (
	DemoProvider = "fake"
	DemoModel    = "large-model"
	demoText     = "这是演示模式的示例回复（没有调用真实模型）。"
)

// DemoSource 是不联网的演示模式模型源；它同时提供 fake Provider 的列表和默认模型。
type DemoSource interface {
	llm.Source
	Providers() []llm.ProviderConfig
	DefaultModel() llm.Target
}

type demoBase interface {
	llm.Source
	Providers() []llm.ProviderConfig
}

// NewDemoSource 在 base 前面加一个名为 fake 的不联网提供方；其他提供方转发给 base。base 可以为 nil。
func NewDemoSource(base interface {
	llm.Source
	Providers() []llm.ProviderConfig
}) DemoSource {
	return &demoSource{base: base}
}

type demoSource struct{ base demoBase }

var demoCaps = llm.Caps{Window: 128000, MaxOutput: 8192, Tools: true, NativeSchema: true}

func demoConfig() llm.ProviderConfig {
	return llm.ProviderConfig{
		Name:     DemoProvider,
		Protocol: DemoProvider,
		Auth:     llm.Auth{Type: "none"},
		Models:   []llm.ModelEntry{{ID: DemoModel}},
	}
}

func (s *demoSource) Providers() []llm.ProviderConfig {
	out := []llm.ProviderConfig{demoConfig()}
	if s.base != nil {
		out = append(out, s.base.Providers()...)
	}
	return out
}

func (s *demoSource) DefaultModel() llm.Target {
	return llm.Target{Provider: DemoProvider, Model: DemoModel}
}

func notFound(provider string) error {
	return &llm.Error{Class: gen.FailureClassUserInput, Provider: provider, Code: "provider_not_found",
		Message: fmt.Sprintf("没有名为 %s 的模型提供方", provider)}
}

func (s *demoSource) Client(provider, model string) (llm.Client, error) {
	if provider == DemoProvider {
		if model != DemoModel {
			return nil, &llm.Error{Class: gen.FailureClassUserInput, Provider: provider, Code: "model_not_found",
				Message: fmt.Sprintf("提供方 %s 没有模型 %s", provider, model)}
		}
		return demoClient{}, nil
	}
	if s.base == nil {
		return nil, notFound(provider)
	}
	return s.base.Client(provider, model)
}

func (s *demoSource) ClientWithKey(provider, model, key string) (llm.Client, error) {
	if provider == DemoProvider {
		return nil, &llm.Error{Class: gen.FailureClassUserInput, Provider: provider, Code: llm.CodeKeyNotFound,
			Message: fmt.Sprintf("提供方 %s 的 keys 里没有密钥 %s", provider, key)}
	}
	if s.base == nil {
		return nil, notFound(provider)
	}
	return s.base.ClientWithKey(provider, model, key)
}

func (s *demoSource) Keys(provider string) []string {
	if provider == DemoProvider || s.base == nil {
		return nil
	}
	return slices.Clone(s.base.Keys(provider))
}

func (s *demoSource) Fallbacks(provider string) []string {
	if provider == DemoProvider || s.base == nil {
		return nil
	}
	return s.base.Fallbacks(provider)
}

// demoClient 每次调用都返回同一份示例数据，不联网、不会用完。
type demoClient struct{}

func (demoClient) Caps() llm.Caps { return demoCaps }

func (demoClient) Complete(ctx context.Context, r llm.Req) (llm.Stream, error) {
	if err := ctx.Err(); err != nil {
		return nil, &llm.Error{Class: gen.FailureClassCancelled, Provider: DemoProvider, Message: err.Error()}
	}
	resp := &llm.Resp{Text: demoText, Finish: llm.FinishStop, Model: DemoModel, Usage: llm.Usage{In: 1, Out: 1}}
	if r.Output != nil {
		resp.Text = ""
		resp.Structured = json.RawMessage(`{}`)
	}
	return &stream{ds: []llm.Delta{{Text: resp.Text}, {Done: true, Resp: resp}}}, nil
}
