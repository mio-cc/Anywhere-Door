// Package agent 实现 Agent 节点的模型循环及结构化终态输出。
package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/llm/structured"
	"github.com/mio-cc/anywhere-door/gen"
)

const inlineLimit = 8 << 10

// finishOutput 接手已经结束工具循环的那一次响应；剩余轮数不含此次。
// 输出契约和校验器都来自同一冻结视图。不能用 nil 校验器降级成只解析 JSON。
func finishOutput(rc exec.RunCtx, client llm.Client, req llm.Req, first *llm.Resp, strategy structured.Strategy, spec llm.OutputSpec, typ string, validator structured.Validator, repairs, remaining int) (exec.Value, error) {
	if typ == "" || validator == nil || !json.Valid(spec.Schema) {
		return exec.Value{}, exec.Fail(gen.FailureClassInternal, errors.New("缺少冻结的输出契约"))
	}
	resp := first
	for attempt := 0; ; attempt++ {
		if err := rc.Err(); err != nil {
			return exec.Value{}, err
		}
		var result structured.Result
		var err error
		if resp == nil || resp.Finish == llm.FinishLength || resp.Finish == llm.FinishFiltered || len(resp.ToolCalls) > 0 {
			err = exec.Fail(gen.FailureClassFormatInvalid, errors.New("响应未完成或仍含工具调用，不能作为最终结果"))
		} else {
			result, err = structured.Decode(resp, strategy, spec, validator)
		}
		if err == nil {
			val := exec.Value{Type: typ}
			if len(result.JSON) > inlineLimit {
				store := rc.Blobs()
				if store == nil {
					return exec.Value{}, exec.Fail(gen.FailureClassInternal, errors.New("缺少本运行的工作区"))
				}
				ref, putErr := store.Put(rc, bytes.NewReader(result.JSON), "application/json")
				if putErr != nil {
					return exec.Value{}, fmt.Errorf("保存节点输出：%w", putErr)
				}
				val.Ref = ref
			} else {
				dec := json.NewDecoder(bytes.NewReader(result.JSON))
				dec.UseNumber()
				if err := dec.Decode(&val.Data); err != nil {
					return exec.Value{}, exec.Fail(gen.FailureClassInternal, err)
				}
			}
			return val, nil
		}
		if attempt >= min(repairs, remaining) || exec.ClassOf(err) != gen.FailureClassFormatInvalid {
			return exec.Value{}, err
		}
		// 原请求可能含业务工具。修复轮只允许结构化输出协议自身的 emit 工具。
		req.Tools = nil
		req.ToolChoice = ""
		req.Output = nil
		req.Messages = append(slices.Clone(req.Messages), structured.Feedback(result.Errors))
		stream, err := client.Complete(rc, structured.Prepare(req, strategy, spec))
		if err != nil {
			return exec.Value{}, err
		}
		resp, err = llm.Collect(stream)
		if err != nil {
			return exec.Value{}, err
		}
	}
}
