package parse

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strconv"
	"strings"
)

const (
	metaPrefix = ":"

	filePrefix = "package replai\n"
	stmtPrefix = "package replai\nfunc replaiTmp() {\n"
	stmtSuffix = "\n}"
)

// Kind classifies a snippet.
type Kind int

const (
	KindExpr Kind = iota
	KindStmts
	KindDecls
	KindImportOnly
	KindMeta
)

// String returns the session-entry kind name.
func (k Kind) String() string {
	switch k {
	case KindExpr:
		return "expr"
	case KindStmts:
		return "stmt"
	case KindDecls:
		return "decl"
	case KindImportOnly:
		return "import"
	case KindMeta:
		return "meta"
	}
	return "unknown"
}

// Import is a single import requested by a snippet.
type Import struct {
	Alias string `json:"alias,omitempty"`
	Path  string `json:"path"`

	// Position locates the start of the import specification in the current input.
	Position *Position `json:"-"`
}

// Snippet is the classification result for one piece of input.
type Snippet struct {
	Kind           Kind
	Source         string // body source after leading imports are stripped and := rewrites applied
	SourcePosition *Position
	Imports        []*Import // imports declared by the snippet
	Defined        []string  // variables defined or updated by statement code
	DeclNames      []string  // names declared at file level (funcs, types, vars, consts)
	Meta           string    // raw meta command including the leading colon

	// TailExpr is a trailing expression split from a statement block.
	TailExpr     string
	TailPosition *Position
}

// Error is a parse failure with a position in the original snippet.
type Error struct {
	Line, Column int
	Msg          string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%d:%d: %s", e.Line, e.Column, e.Msg)
}

func (e *Error) laterThan(other *Error) bool {
	return e.Line > other.Line || (e.Line == other.Line && e.Column > other.Column)
}

// Classify determines how a snippet must be evaluated. sessionVars holds the
// variables already defined by the session and drives the := redefinition
// rewrite.
func Classify(src string, sessionVars map[string]bool) (*Snippet, error) {
	trimmed := strings.TrimSpace(src)
	if trimmed == "" {
		return nil, &Error{Line: 1, Column: 1, Msg: "empty input"}
	}
	if strings.HasPrefix(trimmed, metaPrefix) {
		return &Snippet{Kind: KindMeta, Meta: src}, nil
	}

	imports, body, err := splitLeadingImports(src)
	if err != nil {
		return nil, err
	}
	text, pos := body.trim(body.text(), 0)
	if text == "" {
		if len(imports) == 0 {
			return nil, &Error{Line: 1, Column: 1, Msg: "empty input"}
		}
		return &Snippet{Kind: KindImportOnly, Imports: imports}, nil
	}

	// File-level declarations (funcs, types) are detected first so they can be
	// hoisted to the top level of the generated program; var/const-only
	// snippets fall through to statement handling so they may reference
	// session variables.
	decls, declError := classifyDecls(body, imports)
	if decls != nil {
		return decls, nil
	}
	if isExpression(text) {
		return &Snippet{Kind: KindExpr, Source: text, SourcePosition: pos, Imports: imports}, nil
	}
	stmts, err := classifyStmts(body, imports, sessionVars, true)
	if stmtError, ok := err.(*Error); ok && declError != nil && declError.laterThan(stmtError) {
		// The declaration parser got farther into the user input.
		return nil, declError
	}
	return stmts, err
}

// AsStmts forces statement classification and retains the input layout,
// including any expression at the end of the block.
func AsStmts(src string, sessionVars map[string]bool) (*Snippet, error) {
	imports, body, err := splitLeadingImports(src)
	if err != nil {
		return nil, err
	}
	return classifyStmts(body, imports, sessionVars, false)
}

func isExpression(src string) bool {
	expr, err := parser.ParseExpr(src)
	if err != nil {
		return false
	}
	// A bare identifier list etc. cannot reach here; reject weird cases where
	// the parser succeeded on a prefix only.
	_ = expr
	return true
}

// splitLeadingImports extracts import declarations from the start of the
// snippet and returns them together with the remaining source.
func splitLeadingImports(src string) ([]*Import, *sourceBody, error) {
	body := &sourceBody{input: src}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "snippet.go", filePrefix+src, parser.ImportsOnly)
	if err != nil {
		return nil, nil, body.parseError(err, len(filePrefix))
	}
	if len(file.Imports) == 0 {
		return nil, body, nil
	}

	var imports []*Import
	end := 0
	tokenFile := fset.File(file.Pos())
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.IMPORT {
			continue
		}
		end = max(end, tokenFile.Offset(gd.End())-len(filePrefix))
	}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		pathOffset := tokenFile.Offset(spec.Pos()) - len(filePrefix)
		imp := &Import{Path: path, Position: PositionAt(src, pathOffset)}
		if spec.Name != nil {
			imp.Alias = spec.Name.Name
		}
		imports = append(imports, imp)
	}
	if end > 0 && end <= len(src) {
		body.offset = end
	}
	return imports, body, nil
}

func classifyDecls(body *sourceBody, imports []*Import) (*Snippet, *Error) {
	src := body.text()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "snippet.go", filePrefix+src, 0)
	if err != nil {
		return nil, body.parseError(err, len(filePrefix))
	}
	hoistable := false
	var names []string
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			hoistable = true
			names = append(names, d.Name.Name)
		case *ast.GenDecl:
			switch d.Tok {
			case token.IMPORT:
				continue
			case token.TYPE:
				hoistable = true
				for _, s := range d.Specs {
					if ts, ok := s.(*ast.TypeSpec); ok {
						names = append(names, ts.Name.Name)
					}
				}
			case token.VAR, token.CONST:
				for _, s := range d.Specs {
					if vs, ok := s.(*ast.ValueSpec); ok {
						for _, n := range vs.Names {
							names = append(names, n.Name)
						}
					}
				}
			}
		default:
			return nil, nil
		}
	}
	// var/const-only snippets are evaluated as statements so they can use
	// session variables; only funcs and types require top-level hoisting.
	if !hoistable {
		return nil, nil
	}
	text, pos := body.trim(src, 0)
	return &Snippet{Kind: KindDecls, Source: text, SourcePosition: pos, Imports: imports, DeclNames: names}, nil
}

func classifyStmts(body *sourceBody, imports []*Import, sessionVars map[string]bool, splitTail bool) (*Snippet, error) {
	src := body.text()
	fset := token.NewFileSet()
	wrapped := stmtPrefix + src + stmtSuffix
	file, err := parser.ParseFile(fset, "snippet.go", wrapped, 0)
	if err != nil {
		return nil, body.parseError(err, len(stmtPrefix))
	}
	fn, ok := file.Decls[len(file.Decls)-1].(*ast.FuncDecl)
	if !ok || fn.Body == nil {
		return nil, &Error{Line: 1, Column: 1, Msg: "could not parse input as statements"}
	}

	known := make(map[string]bool, len(sessionVars))
	for k := range sessionVars {
		known[k] = true
	}
	var defined []string
	seen := map[string]bool{}
	addDefined := func(name string) {
		if name == "_" || seen[name] {
			return
		}
		seen[name] = true
		defined = append(defined, name)
	}

	// Offsets (in the original snippet) of ":=" tokens to rewrite to "=".
	var rewrites []int
	offsetOf := func(pos token.Pos) int {
		return fset.File(file.Pos()).Offset(pos) - len(stmtPrefix)
	}

	for _, stmt := range fn.Body.List {
		switch s := stmt.(type) {
		case *ast.AssignStmt:
			if s.Tok == token.DEFINE {
				allKnown := true
				for _, lhs := range s.Lhs {
					id, ok := lhs.(*ast.Ident)
					if !ok {
						allKnown = false
						continue
					}
					if id.Name != "_" && !known[id.Name] {
						allKnown = false
					}
				}
				if allKnown {
					rewrites = append(rewrites, offsetOf(s.TokPos))
				}
			}
			for _, lhs := range s.Lhs {
				if id, ok := lhs.(*ast.Ident); ok {
					addDefined(id.Name)
					known[id.Name] = true
				}
			}
		case *ast.IncDecStmt:
			if id, ok := s.X.(*ast.Ident); ok {
				addDefined(id.Name)
			}
		case *ast.DeclStmt:
			gd, ok := s.Decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gd.Specs {
				if vs, ok := spec.(*ast.ValueSpec); ok {
					for _, n := range vs.Names {
						addDefined(n.Name)
						known[n.Name] = true
					}
				}
			}
		}
	}

	rewritten := applyRewrites(src, rewrites)
	text, pos := body.trim(rewritten, 0)
	sn := &Snippet{Kind: KindStmts, Source: text, SourcePosition: pos, Imports: imports, Defined: defined}
	if len(fn.Body.List) == 0 {
		return nil, &Error{Line: pos.Line, Column: pos.Column, Msg: "empty input"}
	}
	if !splitTail || len(fn.Body.List) == 1 {
		return sn, nil
	}

	// A trailing expression is evaluated separately as the result of the block.
	last, ok := fn.Body.List[len(fn.Body.List)-1].(*ast.ExprStmt)
	if !ok {
		return sn, nil
	}
	start := offsetOf(last.Pos())
	if start > 0 && start < len(rewritten) {
		sn.Source, sn.SourcePosition = body.trim(rewritten[:start], 0)
		sn.TailExpr, sn.TailPosition = body.trim(rewritten[start:], start)
	}
	return sn, nil
}

// applyRewrites replaces ":=" with "= " at the given byte offsets, keeping
// the source length (and thus line/column positions) unchanged.
func applyRewrites(src string, offsets []int) string {
	if len(offsets) == 0 {
		return src
	}
	sort.Sort(sort.Reverse(sort.IntSlice(offsets)))
	b := []byte(src)
	for _, off := range offsets {
		if off >= 0 && off+1 < len(b) && b[off] == ':' && b[off+1] == '=' {
			b[off] = '='
			b[off+1] = ' '
		}
	}
	return string(b)
}
