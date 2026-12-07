package meta_test

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/ensoria/replai/internal/meta"
	"github.com/ensoria/replai/internal/project"
)

func newMetaFixture() *project.Project {
	GinkgoHelper()
	GinkgoT().Setenv("GOWORK", "off")
	root := GinkgoT().TempDir()
	pkgDir := filepath.Join(root, "sample")
	Expect(os.Mkdir(pkgDir, 0o755)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/inspect\n\ngo 1.26.4\n"), 0o644)).To(Succeed())
	const source = `// Package sample provides examples.
//
// This is the second paragraph.
package sample

// Widget holds two types.
type Widget[T, U any] struct {
	Value T ` + "`json:\"value\"`" + `
	hidden U
}

// NewWidget creates a widget.
func NewWidget() *Widget[int, string] { return nil }

// Grow updates the widget.
//
// The function list shows only the first line.
func (*Widget[T, U]) Grow() {}

// secret is private.
func (*Widget[T, U]) secret() {}

// Open starts the example.
func Open() int { return 1 }

// Count is the default count.
const Count = 7

// Label is the display label.
var Label = "sample"
`
	Expect(os.WriteFile(filepath.Join(pkgDir, "sample.go"), []byte(source), 0o644)).To(Succeed())
	p, err := project.Find(root)
	Expect(err).NotTo(HaveOccurred())
	Expect(p.EnsureLayout()).To(Succeed())
	return p
}

var _ = Describe("Package inspection", func() {
	var p *project.Project

	BeforeEach(func() { p = newMetaFixture() })

	It("lists documented exported functions and generic methods in name order", func() {
		out, exit := meta.Run(p, nil, ":funcs ./sample")
		Expect(exit).To(BeZero(), string(out))
		functions := mustJSON(out)["functions"]
		Expect(functions).To(HaveLen(3))
		Expect(functions).To(ConsistOf(
			And(HaveKeyWithValue("name", "NewWidget"), HaveKeyWithValue("doc", "NewWidget creates a widget.")),
			And(HaveKeyWithValue("name", "Open"), HaveKeyWithValue("doc", "Open starts the example.")),
			And(HaveKeyWithValue("name", "Widget.Grow"), HaveKeyWithValue("doc", "Grow updates the widget.")),
		))
		names := []string{}
		for _, fn := range functions.([]any) {
			names = append(names, fn.(map[string]any)["name"].(string))
		}
		Expect(names).To(Equal([]string{"NewWidget", "Open", "Widget.Grow"}))
	})

	It("lists struct fields in declaration order with their tags", func() {
		out, exit := meta.Run(p, nil, ":fields *./sample.Widget")
		Expect(exit).To(BeZero(), string(out))
		Expect(out).To(MatchJSON(`{
			"ok": true,
			"type": "example.com/inspect/sample.Widget",
			"fields": [
				{"name": "Value", "type": "T", "tag": "json:\"value\""},
				{"name": "hidden", "type": "U"}
			]
		}`))
	})

	DescribeTable("retrieves documentation through the public meta command",
		func(arg, symbol, doc string) {
			out, exit := meta.Run(p, nil, ":doc "+arg)
			Expect(exit).To(BeZero(), string(out))
			Expect(mustJSON(out)).To(Equal(map[string]any{"ok": true, "symbol": symbol, "doc": doc}))
		},
		Entry("package", "./sample", "example.com/inspect/sample", "Package sample provides examples.\n\nThis is the second paragraph."),
		Entry("function", "./sample.Open", "./sample.Open", "Open starts the example."),
		Entry("type", "./sample.Widget", "./sample.Widget", "Widget holds two types."),
		Entry("constructor", "./sample.NewWidget", "./sample.NewWidget", "NewWidget creates a widget."),
		Entry("method", "./sample.Grow", "./sample.Grow", "Grow updates the widget.\n\nThe function list shows only the first line."),
		Entry("constant", "./sample.Count", "./sample.Count", "Count is the default count."),
		Entry("variable", "./sample.Label", "./sample.Label", "Label is the display label."),
	)

	It("suggests listing the API when documentation for a symbol is missing", func() {
		out, exit := meta.Run(p, nil, ":doc ./sample.Missing")
		Expect(exit).To(Equal(1))
		Expect(mustJSON(out)["error"]).To(And(
			HaveKeyWithValue("message", ContainSubstring("symbol Missing not found")),
			HaveKeyWithValue("suggestion", ContainSubstring(":funcs example.com/inspect/sample")),
		))
	})
})
