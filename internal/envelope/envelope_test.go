package envelope_test

import (
	"encoding/json"
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/ensoria/replai/internal/envelope"
	"github.com/ensoria/replai/internal/evalrt"
)

var _ = Describe("Envelope", func() {
	Describe("Marshal", func() {
		It("keeps the top-level JSON keys in a stable order", func() {
			env := envelope.New()
			env.OK = true
			env.Value = &evalrt.ReplaiValue{Repr: "42", Type: "int"}
			data := env.Marshal(0)
			s := string(data)
			Expect(strings.Index(s, `"ok"`)).To(BeNumerically("<", strings.Index(s, `"value"`)))
			Expect(strings.Index(s, `"value"`)).To(BeNumerically("<", strings.Index(s, `"stdout"`)))
			Expect(strings.Index(s, `"stdout"`)).To(BeNumerically("<", strings.Index(s, `"stderr"`)))
			Expect(strings.Index(s, `"stderr"`)).To(BeNumerically("<", strings.Index(s, `"defined"`)))
			Expect(strings.Index(s, `"defined"`)).To(BeNumerically("<", strings.Index(s, `"duration_ms"`)))
			Expect(strings.Index(s, `"duration_ms"`)).To(BeNumerically("<", strings.Index(s, `"truncated"`)))
		})

		It("always carries stdout, stderr, defined, and truncated keys", func() {
			data := envelope.New().Marshal(0)
			var m map[string]any
			Expect(json.Unmarshal(data, &m)).To(Succeed())
			Expect(m).To(HaveKey("stdout"))
			Expect(m).To(HaveKey("stderr"))
			Expect(m).To(HaveKey("defined"))
			Expect(m).To(HaveKey("truncated"))
		})

		It("returns compact output below the budget unchanged", func() {
			env := envelope.New()
			env.OK = true
			env.Stdout = "small"
			data := env.Marshal(16384)
			Expect(len(data)).To(BeNumerically("<", 200))
			Expect(env.Truncated).To(BeFalse())
		})
	})

	Describe("budget trimming", func() {
		It("drops value.json first and records it in truncated_fields", func() {
			env := envelope.New()
			env.OK = true
			env.Value = &evalrt.ReplaiValue{
				Repr: "short",
				Type: "string",
				JSON: json.RawMessage(`"` + strings.Repeat("j", 5000) + `"`),
			}
			data := env.Marshal(1000)
			var m map[string]any
			Expect(json.Unmarshal(data, &m)).To(Succeed())
			Expect(m["truncated"]).To(BeTrue())
			Expect(m["truncated_fields"]).To(ContainElement("value.json"))
			value := m["value"].(map[string]any)
			Expect(value).NotTo(HaveKey("json"))
			Expect(value["repr"]).To(Equal("short"))
		})

		It("trims stdout with an explicit marker, never silently", func() {
			env := envelope.New()
			env.OK = true
			env.Stdout = strings.Repeat("x", 50000)
			data := env.Marshal(2000)
			Expect(len(data)).To(BeNumerically("<=", 2000))
			var m map[string]any
			Expect(json.Unmarshal(data, &m)).To(Succeed())
			Expect(m["stdout"].(string)).To(ContainSubstring("truncated by --max-output"))
			Expect(m["truncated_fields"]).To(ContainElement("stdout"))
		})

		It("trims in priority order: json, stdout, stderr, repr", func() {
			env := envelope.New()
			env.OK = true
			env.Stdout = strings.Repeat("o", 3000)
			env.Stderr = strings.Repeat("e", 3000)
			env.Value = &evalrt.ReplaiValue{Repr: strings.Repeat("r", 3000), Type: "string"}
			data := env.Marshal(2500)
			var m map[string]any
			Expect(json.Unmarshal(data, &m)).To(Succeed())
			fields := m["truncated_fields"].([]any)
			Expect(fields).To(Equal([]any{"stdout", "stderr", "value.repr"}))
		})

		It("trims long error messages and suggestions", func() {
			env := envelope.NewError(envelope.KindCompile, "undefined: "+strings.Repeat("a", 2000))
			env.Error.Suggestion = strings.Repeat("b", 2000)
			data := env.Marshal(1000)
			Expect(len(data)).To(BeNumerically("<=", 1000))
			var m map[string]any
			Expect(json.Unmarshal(data, &m)).To(Succeed())
			Expect(m["truncated"]).To(BeTrue())
			Expect(m["truncated_fields"]).To(ContainElement("error.message"))
			Expect(m["truncated_fields"]).To(ContainElement("error.suggestion"))
		})

		It("keeps the first twenty stack frames until the budget requires dropping the stack", func() {
			env := envelope.NewError(envelope.KindPanic, "panic: stop")
			frames := make([]string, 40)
			for i := range frames {
				frames[i] = fmt.Sprintf("frame %d %s", i, strings.Repeat("x", 24))
			}
			env.Error.Stack = frames

			rendered := &envelope.Envelope{}
			Expect(json.Unmarshal(env.Marshal(1000), rendered)).To(Succeed())
			Expect(rendered.Error).NotTo(BeNil())
			Expect(rendered.Error.Stack).To(Equal(frames[:20]))
			Expect(rendered.TruncatedFields).To(Equal([]string{"error.stack"}))

			rendered = &envelope.Envelope{}
			Expect(json.Unmarshal(env.Marshal(256), rendered)).To(Succeed())
			Expect(rendered.Error).NotTo(BeNil())
			Expect(rendered.Error.Stack).To(BeEmpty())
			Expect(rendered.Error.Message).To(Equal("panic: stop"))
			Expect(rendered.TruncatedFields).To(Equal([]string{"error.stack"}))
			Expect(env.Error.Stack).To(Equal(frames))
		})

		It("retains the evaluation schema and whole UTF-8 characters when trimming", func() {
			env := envelope.New()
			env.OK = true
			env.Stdout = strings.Repeat("界", 1000)
			data := env.Marshal(1000)
			Expect(len(data)).To(BeNumerically("<=", 1000))
			var m map[string]any
			Expect(json.Unmarshal(data, &m)).To(Succeed())
			Expect(m["ok"]).To(BeTrue())
			Expect(m["stdout"]).To(HavePrefix("界"))
			Expect(m["stdout"]).NotTo(ContainSubstring("\ufffd"))
			Expect(m["truncated_fields"]).To(ContainElement("stdout"))
			Expect(env.Stdout).To(Equal(strings.Repeat("界", 1000)))
		})

		It("keeps returned error status in a shortened evaluation value", func() {
			env := envelope.New()
			env.OK = true
			message := strings.Repeat("long error", 1000)
			env.Value = &evalrt.ReplaiValue{
				Repr: "42", Type: "int",
				Err: &evalrt.ReplaiErrValue{Message: message, Type: "*errors.errorString"},
			}
			data := env.Marshal(256)
			Expect(len(data)).To(BeNumerically("<=", 256))
			rendered := &envelope.Envelope{}
			Expect(json.Unmarshal(data, rendered)).To(Succeed())
			Expect(rendered.OK).To(BeTrue())
			Expect(rendered.Value).NotTo(BeNil())
			Expect(rendered.Value.Err).NotTo(BeNil())
			Expect(rendered.Value.Err.Nil).To(BeFalse())
			Expect(rendered.TruncatedFields).To(ContainElement("value.err.message"))
			Expect(env.Value.Err.Message).To(Equal(message))
		})

		It("shortens the escaped diagnostic again when the compact response exceeds the budget", func() {
			env := envelope.NewError(envelope.KindPanic, strings.Repeat("\x00", 3000))
			env.Defined = []string{strings.Repeat("x", 300)}
			env.Truncated = true
			env.TruncatedFields = []string{"value.json"}
			data := env.Marshal(256)
			Expect(len(data)).To(BeNumerically("<=", 256))

			rendered := &envelope.Envelope{}
			Expect(json.Unmarshal(data, rendered)).To(Succeed())
			Expect(rendered.OK).To(BeFalse())
			Expect(rendered.Error).NotTo(BeNil())
			Expect(rendered.Error.Kind).To(Equal("panic"))
			Expect(rendered.Error.Message).To(Equal(strings.Repeat("\x00", 16)))
			Expect(rendered.TruncatedFields).To(Equal([]string{"envelope", "value.json"}))
		})

		It("keeps later fields when removing an escaped field is sufficient", func() {
			env := envelope.New()
			env.OK = true
			env.Stdout = strings.Repeat("\x00", 1000)
			env.Stderr = "keep this"
			data := env.Marshal(256)
			Expect(len(data)).To(BeNumerically("<=", 256))

			rendered := &envelope.Envelope{}
			Expect(json.Unmarshal(data, rendered)).To(Succeed())
			Expect(rendered.Stdout).To(BeEmpty())
			Expect(rendered.Stderr).To(Equal("keep this"))
			Expect(rendered.TruncatedFields).To(Equal([]string{"stdout"}))
		})

		It("trims all matching fields in multi-value results in their established order", func() {
			env := envelope.New()
			env.OK = true
			first := strings.Repeat("a", 2500)
			second := strings.Repeat("b", 2100)
			message := strings.Repeat("e", 2200)
			env.Values = []*evalrt.ReplaiValue{
				nil,
				{Repr: first},
				{Repr: second, Err: &evalrt.ReplaiErrValue{Message: message}},
				{Repr: "42"},
			}

			data := env.Marshal(2000)
			Expect(len(data)).To(BeNumerically("<=", 2000))
			rendered := &envelope.Envelope{}
			Expect(json.Unmarshal(data, rendered)).To(Succeed())
			Expect(rendered.TruncatedFields).To(Equal([]string{"values[].repr", "values[].err.message"}))
			Expect(rendered.Values).To(HaveLen(4))
			Expect(rendered.Values[0]).To(BeNil())
			Expect(rendered.Values[1].Repr).To(Equal(first[:500] + "...(+2000 bytes, truncated by --max-output)"))
			Expect(rendered.Values[2].Repr).To(Equal(second[:500] + "...(+1600 bytes, truncated by --max-output)"))
			Expect(rendered.Values[2].Err.Message).To(Equal(message[:500] + "...(+1700 bytes, truncated by --max-output)"))
			Expect(rendered.Values[3].Repr).To(Equal("42"))
			Expect(env.Values[1].Repr).To(Equal(first))
			Expect(env.Values[2].Repr).To(Equal(second))
			Expect(env.Values[2].Err.Message).To(Equal(message))
		})

		It("uses the compact response when the original envelope cannot be encoded", func() {
			env := envelope.New()
			env.OK = true
			env.Value = &evalrt.ReplaiValue{Repr: "value", JSON: json.RawMessage("{")}
			Expect(string(env.Marshal(256))).To(Equal(`{"ok":true,"truncated":true,"truncated_fields":["envelope"]}`))
		})

		It("keeps the reason for oversized meta errors", func() {
			raw := []byte(`{"ok":false,"error":{"kind":"compile","message":"` + strings.Repeat("x", 5000) + `"}}`)
			data := envelope.MarshalRaw(raw, 256)
			Expect(len(data)).To(BeNumerically("<=", 256))
			var m map[string]any
			Expect(json.Unmarshal(data, &m)).To(Succeed())
			Expect(m["ok"]).To(BeFalse())
			Expect(m["error"]).To(HaveKeyWithValue("kind", "compile"))
			Expect(m["truncated_fields"]).To(ContainElement("meta"))
		})

		It("preserves the success of oversized meta output", func() {
			data := envelope.MarshalRaw([]byte(`{"ok":true,"doc":"`+strings.Repeat("x", 5000)+`"}`), 1000)
			Expect(len(data)).To(BeNumerically("<=", 1000))
			var m map[string]any
			Expect(json.Unmarshal(data, &m)).To(Succeed())
			Expect(m["ok"]).To(BeTrue())
			Expect(m["truncated"]).To(BeTrue())
			Expect(m["truncated_fields"]).To(ContainElement("meta"))
		})
	})
})
