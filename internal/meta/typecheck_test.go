package meta_test

import (
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/ensoria/replai/internal/meta"
	"github.com/ensoria/replai/internal/session"
)

var _ = Describe(":type", func() {
	It("reports tuple types from session expressions without executing them", func() {
		p := newMetaFixture()
		st := &session.State{Entries: []*session.Entry{
			{Kind: "stmt", Source: "n := 1", Defined: map[string]string{"n": "int"}},
		}}
		const expr = `func(int) (int, string) { panic("must not run") }(n)`
		out, exit := meta.Run(p, st, ":type "+expr)
		Expect(exit).To(BeZero(), string(out))
		Expect(mustJSON(out)).To(Equal(map[string]any{"ok": true, "expr": expr, "type": "(int, string)"}))
		entries, err := os.ReadDir(p.RunDir())
		Expect(err).NotTo(HaveOccurred())
		Expect(entries).To(BeEmpty())
	})
})
