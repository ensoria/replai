package parse

import (
	"go/scanner"
	"strings"
	"unicode"
)

// Position is a one-based line and byte column in the original input.
type Position struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

// PositionAt locates a byte offset, clamping synthetic offsets to the input.
func PositionAt(input string, offset int) *Position {
	prefix := input[:min(max(offset, 0), len(input))]
	return &Position{
		Line:   strings.Count(prefix, "\n") + 1,
		Column: len(prefix) - strings.LastIndexByte(prefix, '\n'),
	}
}

// Rebase translates a position from a fragment to the source containing it.
func (p *Position) Rebase(start *Position) *Position {
	column := p.Column
	if p.Line == 1 {
		column += start.Column - 1
	}
	return &Position{Line: start.Line + p.Line - 1, Column: column}
}

type sourceBody struct {
	input  string
	offset int
}

func (b *sourceBody) text() string { return b.input[b.offset:] }

func (b *sourceBody) trim(text string, offset int) (string, *Position) {
	left := strings.TrimLeftFunc(text, unicode.IsSpace)
	start := b.offset + offset + len(text) - len(left)
	return strings.TrimRightFunc(left, unicode.IsSpace), PositionAt(b.input, start)
}

func (b *sourceBody) parseError(err error, prefixLength int) *Error {
	pos := PositionAt(b.input, b.offset)
	if diagnostic, ok := err.(scanner.ErrorList); ok && len(diagnostic) > 0 {
		first := diagnostic[0]
		offset := min(max(first.Pos.Offset-prefixLength, 0), len(b.text()))
		pos = PositionAt(b.input, b.offset+offset)
		return &Error{Line: pos.Line, Column: pos.Column, Msg: first.Msg}
	}
	return &Error{Line: pos.Line, Column: pos.Column, Msg: err.Error()}
}
