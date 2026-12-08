package parse_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/ensoria/replai/internal/parse"
)

var _ = Describe("Source positions", func() {
	It("uses byte columns and clamps synthetic offsets to the source bounds", func() {
		const input = "\t界\r\nz"
		Expect(parse.PositionAt(input, 4)).To(Equal(&parse.Position{Line: 1, Column: 5}))
		Expect(parse.PositionAt(input, -1)).To(Equal(&parse.Position{Line: 1, Column: 1}))
		Expect(parse.PositionAt(input, len(input)+1)).To(Equal(&parse.Position{Line: 2, Column: 2}))
	})

	It("applies the starting column only on a fragment's first line", func() {
		start := &parse.Position{Line: 3, Column: 8}
		Expect((&parse.Position{Line: 1, Column: 2}).Rebase(start)).To(Equal(&parse.Position{Line: 3, Column: 9}))
		Expect((&parse.Position{Line: 2, Column: 2}).Rebase(start)).To(Equal(&parse.Position{Line: 4, Column: 2}))
	})
})
