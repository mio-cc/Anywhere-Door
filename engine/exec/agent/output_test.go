package agent

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/mio-cc/anywhere-door/engine/blob/fsblob"
	"github.com/mio-cc/anywhere-door/engine/exec"
	"github.com/mio-cc/anywhere-door/engine/exec/exectest"
	"github.com/mio-cc/anywhere-door/engine/llm"
	"github.com/mio-cc/anywhere-door/engine/llm/fake"
	"github.com/mio-cc/anywhere-door/engine/llm/structured"
	"github.com/mio-cc/anywhere-door/gen"
	js "github.com/santhosh-tekuri/jsonschema/v6"
)

func TestOutput(t *testing.T) {
	const raw = `{"type":"object","required":["answer"],"properties":{"answer":{"type":"string"}}}`
	input, err := js.UnmarshalJSON(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := js.NewCompiler()
	if err := c.AddResource("urn:output", input); err != nil {
		t.Fatal(err)
	}
	v, err := c.Compile("urn:output")
	if err != nil {
		t.Fatal(err)
	}
	spec := llm.OutputSpec{Name: "result", Schema: json.RawMessage(raw), Strict: true}
	store, err := fsblob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rc := exectest.New(t.Context(), nil, exectest.Fixture{Blobs: store})
	req := llm.Req{Tools: []llm.ToolSpec{{Name: "foo"}}, Messages: []llm.Message{{Role: llm.RoleUser}}}
	bad := &llm.Resp{Text: `{}`, Finish: llm.FinishStop}
	t.Run("E140203-T1 修正重试", func(t *testing.T) {
		client := fake.New(llm.Caps{}, fake.Step{Resp: &llm.Resp{Text: `{"answer":"yes"}`, Finish: llm.FinishStop}})
		out, err := finishOutput(rc, client, req, bad, structured.TextParse, spec, "答案@1", v, 2, 1)
		if err != nil || out.Type != "答案@1" || out.Data.(map[string]any)["answer"] != "yes" {
			t.Fatal(out, err)
		}
		rs := client.Requests()
		if len(rs) != 1 || len(rs[0].Tools) != 0 || len(req.Tools) != 1 || !strings.Contains(rs[0].Messages[len(rs[0].Messages)-1].Parts[0].Text, "answer") {
			t.Fatal(rs)
		}
	})
	t.Run("E140203-T2 失败", func(t *testing.T) {
		for _, n := range []int{0, 1} {
			client := fake.New(llm.Caps{}, fake.Step{Resp: bad})
			out, err := finishOutput(rc, client, req, bad, structured.TextParse, spec, "答案@1", v, 2, n)
			if exec.ClassOf(err) != gen.FailureClassFormatInvalid || out.Data != nil || out.Ref != "" || len(client.Requests()) != n {
				t.Fatal(out, err)
			}
		}
		partial := &llm.Resp{Text: `{"answer":"plausible"}`, Finish: llm.FinishLength}
		if _, err := finishOutput(rc, nil, req, partial, structured.TextParse, spec, "答案@1", v, 0, 0); exec.ClassOf(err) != gen.FailureClassFormatInvalid {
			t.Fatal(err)
		}
	})
	t.Run("E140203-T3 大输出转引用", func(t *testing.T) {
		for _, n := range []int{inlineLimit, inlineLimit + 1} {
			payload := `{"answer":"` + strings.Repeat("a", n-len(`{"answer":""}`)) + `"}`
			out, err := finishOutput(rc, nil, req, &llm.Resp{Text: payload, Finish: llm.FinishStop}, structured.TextParse, spec, "答案@1", v, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if n == inlineLimit {
				if out.Ref != "" || out.Data == nil {
					t.Fatal("边界值应内联")
				}
				continue
			}
			if out.Ref == "" || out.Data != nil {
				t.Fatal("大结果未独立存储")
			}
			rd, _, err := store.Get(rc, out.Ref)
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(rd)
			closeErr := rd.Close()
			if err != nil || closeErr != nil || string(b) != payload {
				t.Fatal(err, closeErr)
			}
		}
	})
}
