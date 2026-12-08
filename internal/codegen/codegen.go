package codegen

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/tools/imports"

	"github.com/ensoria/replai/internal/evalrt"
	"github.com/ensoria/replai/internal/parse"
	"github.com/ensoria/replai/internal/project"
	"github.com/ensoria/replai/internal/session"
)

const (
	mainFileName = "main.go"
	rtFilePrefix = "zz_replai_"

	evalrtPackageClause = "package evalrt"
	mainPackageClause   = "package main"

	filePerm = 0o644

	importIndent = "\t"
)

// Line-map origin markers; non-negative values are session entry indices.
const (
	// EntryCurrent marks lines of the snippet being evaluated now.
	EntryCurrent = -1
	// EntryHarness marks generated harness lines with no user origin.
	EntryHarness = -2
)

// LineRange maps a generated-file line span back to its origin.
type LineRange struct {
	Start           int // first generated line (1-based, inclusive)
	End             int // last generated line (inclusive)
	Entry           int // session entry index, EntryCurrent, or EntryHarness
	SrcStart        int // snippet line corresponding to Start
	SrcColumnOffset int // byte-column adjustment on the first generated line
}

// Result describes the generated runner package.
type Result struct {
	Dir           string
	MainPath      string
	FilePaths     []string // all files to hand to `go build`, main.go first
	LineMap       []*LineRange
	AutoImports   []string          // import paths added by goimports resolution
	ImportsByName map[string]string // qualifier to import path for diagnostic suggestions
	FinalImports  []*parse.Import   // the generated import block, including blank imports
}

// CompileError is a body error surfaced during the goimports pass, already
// expressed in generated-file coordinates compatible with the line map.
type CompileError struct {
	Msg string
}

func (e *CompileError) Error() string { return e.Msg }

// Generate assembles the runner package in the current evaluation's directory.
func Generate(p *project.Project, st *session.State, sn *parse.Snippet, runDir string) (*Result, error) {
	explicit := mergeImports(st, sn)
	mainPath := filepath.Join(runDir, mainFileName)

	draft, draftMap := assemble(mainPath, st, sn, explicit)
	processed, err := processInProject(p, mainPath, []byte(draft))
	if err != nil {
		return &Result{MainPath: mainPath, LineMap: draftMap}, &CompileError{Msg: err.Error()}
	}

	final, autoImports := reconcileImports(explicit, processed)
	src, lineMap := draft, draftMap
	if !sameImports(explicit, final) {
		src, lineMap = assemble(mainPath, st, sn, final)
	}

	res := &Result{
		Dir:           runDir,
		MainPath:      mainPath,
		LineMap:       lineMap,
		AutoImports:   autoImports,
		ImportsByName: importMap(final),
		FinalImports:  final,
	}
	if err := writeRunner(src, res); err != nil {
		return nil, err
	}
	return res, nil
}

// The public goimports API uses the process directory and environment.
var importsMu sync.Mutex

func processInProject(p *project.Project, filename string, src []byte) ([]byte, error) {
	importsMu.Lock()
	defer importsMu.Unlock()

	previousDir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	if err := os.Chdir(p.Root); err != nil {
		return nil, err
	}
	defer os.Chdir(previousDir)

	for _, assignment := range p.WorkEnv() {
		key, value, _ := strings.Cut(assignment, "=")
		restore, err := setProcessEnv(key, value)
		if err != nil {
			return nil, err
		}
		defer restore()
	}
	return imports.Process(filename, src, nil)
}

func setProcessEnv(key, value string) (func(), error) {
	previous, existed := os.LookupEnv(key)
	if err := os.Setenv(key, value); err != nil {
		return nil, err
	}
	return func() {
		if existed {
			_ = os.Setenv(key, previous)
			return
		}
		_ = os.Unsetenv(key)
	}, nil
}

func mergeImports(st *session.State, sn *parse.Snippet) []*parse.Import {
	var merged []*parse.Import
	seen := make(map[[2]string]bool)
	addImports := func(imports []*parse.Import) {
		for _, imported := range imports {
			key := [2]string{imported.Path, imported.Alias}
			if seen[key] {
				continue
			}
			seen[key] = true
			merged = append(merged, imported)
		}
	}
	if st != nil {
		addImports(st.Imports)
	}
	if sn != nil {
		addImports(sn.Imports)
	}
	return merged
}

// reconcileImports diffs the goimports result against the explicit set:
// additions become auto-imports; explicitly requested imports that goimports
// dropped (unused) are preserved as blank imports for their init side effects.
func reconcileImports(explicit []*parse.Import, processed []byte) ([]*parse.Import, []string) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, mainFileName, processed, parser.ImportsOnly)
	if err != nil || file == nil {
		return explicit, nil
	}
	var final []*parse.Import
	have := map[string]bool{}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		imp := &parse.Import{Path: path}
		if spec.Name != nil {
			imp.Alias = spec.Name.Name
		}
		final = append(final, imp)
		have[path] = true
	}
	explicitPaths := map[string]bool{}
	for _, imp := range explicit {
		explicitPaths[imp.Path] = true
		if !have[imp.Path] {
			final = append(final, &parse.Import{Alias: "_", Path: imp.Path})
			have[imp.Path] = true
		}
	}
	var auto []string
	for _, imp := range final {
		if !explicitPaths[imp.Path] {
			auto = append(auto, imp.Path)
		}
	}
	sort.Strings(auto)
	return final, auto
}

func sameImports(a, b []*parse.Import) bool {
	if len(a) != len(b) {
		return false
	}
	key := func(imps []*parse.Import) string {
		parts := make([]string, len(imps))
		for i, imp := range imps {
			parts[i] = imp.Alias + " " + imp.Path
		}
		sort.Strings(parts)
		return strings.Join(parts, "\n")
	}
	return key(a) == key(b)
}

func importMap(imps []*parse.Import) map[string]string {
	out := map[string]string{}
	for _, imp := range imps {
		name := imp.Alias
		if name == "" {
			name = filepath.Base(imp.Path)
		}
		if name != "_" {
			out[name] = imp.Path
		}
	}
	return out
}

// lineWriter builds the generated source while tracking line numbers.
type lineWriter struct {
	b       strings.Builder
	line    int // line number of the next line to be written (1-based)
	lineMap []*LineRange
}

func newLineWriter() *lineWriter { return &lineWriter{line: 1} }

func (w *lineWriter) writeLine(s string) {
	w.b.WriteString(s)
	w.b.WriteByte('\n')
	w.line++
}

// writeMappedBlock writes user source without extra indentation so generated
// columns match the snippet. It records the corresponding generated span.
func (w *lineWriter) writeMappedBlock(src, suffix string, entry int, pos *parse.Position) {
	lines := strings.Split(strings.TrimRight(src, "\n"), "\n")
	lines[len(lines)-1] += suffix
	start := w.line
	for _, line := range lines {
		w.writeLine(line)
	}
	w.mapRange(start, entry, pos, 1)
}

func (w *lineWriter) mapRange(start, entry int, pos *parse.Position, generatedColumn int) {
	// Older session entries lack an original source position.
	if pos == nil {
		pos = &parse.Position{Line: 1, Column: 1}
	}
	w.lineMap = append(w.lineMap, &LineRange{
		Start: start, End: w.line - 1, Entry: entry,
		SrcStart: pos.Line, SrcColumnOffset: pos.Column - generatedColumn,
	})
}

func (w *lineWriter) writeWrappedBlock(function, source string, entry int, pos *parse.Position) {
	w.writeLine(function + "(")
	w.writeMappedBlock(source, ",", entry, pos)
	w.writeLine(")")
}

// assemble renders the generated main.go and its line map.
func assemble(mainPath string, st *session.State, sn *parse.Snippet, imports []*parse.Import) (string, []*LineRange) {
	var entries []*session.Entry
	if st != nil {
		entries = st.Entries
	}

	var currentImports []*parse.Import
	if sn != nil {
		currentImports = sn.Imports
	}
	w := newLineWriter()
	w.writeHeader(imports, currentImports)
	w.writeDeclarations(entries, sn)

	w.writeLine("func replaiBody(rc *replaiCtx) {")
	w.writeReplay(entries)
	w.writeLine("rc.replaiBegin()")
	w.writeSnippet(sn)
	w.writeLine("rc.replaiEnd()")
	defined := w.writeDefinedVariables(sn)
	if names := usedVariables(entries, defined); len(names) > 0 {
		w.writeLine("replaiUse(" + strings.Join(names, ", ") + ")")
	}
	w.writeLine("}")
	w.writeLine("")

	w.writeEntryPoint(mainPath)
	return w.b.String(), w.lineMap
}

func (w *lineWriter) writeHeader(imports, currentImports []*parse.Import) {
	w.writeLine("// Code generated by replai. DO NOT EDIT.")
	w.writeLine(mainPackageClause)
	w.writeLine("")
	if len(imports) == 0 {
		return
	}

	w.writeLine("import (")
	for _, imported := range imports {
		line := importIndent
		if imported.Alias != "" {
			line += imported.Alias + " "
		}
		w.writeLine(line + strconv.Quote(imported.Path))
		if pos := currentImportPosition(currentImports, imported); pos != nil {
			w.mapRange(w.line-1, EntryCurrent, pos, len(importIndent)+1)
		}
	}
	w.writeLine(")")
	w.writeLine("")
}

func currentImportPosition(imports []*parse.Import, generated *parse.Import) *parse.Position {
	var position *parse.Position
	matches := 0
	for _, imported := range imports {
		if imported.Path != generated.Path {
			continue
		}
		if imported.Alias == generated.Alias {
			return imported.Position
		}
		position = imported.Position
		matches++
	}
	// Goimports can turn a single unused explicit import into a blank import.
	if generated.Alias == "_" && matches == 1 {
		return position
	}
	return nil
}

func (w *lineWriter) writeDeclarations(entries []*session.Entry, sn *parse.Snippet) {
	for i, entry := range entries {
		if entry.Kind != parse.KindDecls.String() {
			continue
		}
		w.writeMappedBlock(entry.Source, "", i, entry.Position)
		w.writeLine("")
	}
	if sn != nil && sn.Kind == parse.KindDecls {
		w.writeMappedBlock(sn.Source, "", EntryCurrent, sn.SourcePosition)
		w.writeLine("")
	}
}

func (w *lineWriter) writeReplay(entries []*session.Entry) {
	for i, entry := range entries {
		switch entry.Kind {
		case parse.KindStmts.String():
			w.writeMappedBlock(entry.Source, "", i, entry.Position)
		case parse.KindExpr.String():
			w.writeWrappedBlock("replaiDiscard", entry.Source, i, entry.Position)
		}
	}
}

func (w *lineWriter) writeSnippet(sn *parse.Snippet) {
	if sn == nil {
		return
	}
	switch sn.Kind {
	case parse.KindExpr:
		w.writeWrappedBlock("replaiCapture", sn.Source, EntryCurrent, sn.SourcePosition)
	case parse.KindStmts:
		w.writeMappedBlock(sn.Source, "", EntryCurrent, sn.SourcePosition)
		if sn.TailExpr != "" {
			w.writeWrappedBlock("replaiCapture", sn.TailExpr, EntryCurrent, sn.TailPosition)
		}
	}
}

func (w *lineWriter) writeDefinedVariables(sn *parse.Snippet) []string {
	if sn == nil || sn.Kind != parse.KindStmts {
		return nil
	}
	for _, name := range sn.Defined {
		w.writeLine(fmt.Sprintf("rc.replaiDefined(%q, %s)", name, name))
	}
	return sn.Defined
}

func usedVariables(entries []*session.Entry, defined []string) []string {
	var names []string
	seen := make(map[string]bool)
	addNames := func(vars []string) {
		for _, name := range vars {
			if seen[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	for _, entry := range entries {
		if entry.Kind == parse.KindStmts.String() {
			addNames(sortedKeys(entry.Defined))
		}
	}
	addNames(defined)
	return names
}

func (w *lineWriter) writeEntryPoint(mainPath string) {
	w.writeLine("const replaiGenFile = " + strconv.Quote(mainPath))
	w.writeLine("")
	w.writeLine("func main() { replaiRun(replaiBody, replaiGenLineMap, replaiGenFile) }")
	w.writeLine("")
	w.writeLine("var replaiGenLineMap = []replaiLineRange{")
	for _, lr := range w.lineMap {
		if lr.Entry == EntryHarness {
			continue
		}
		w.writeLine(fmt.Sprintf("\t{Start: %d, End: %d, Entry: %d, SrcStart: %d},", lr.Start, lr.End, lr.Entry, lr.SrcStart))
	}
	w.writeLine("}")
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// writeRunner writes main.go and the runtime files, overwriting the sources
// from a previous build attempt within the same evaluation.
func writeRunner(mainSrc string, res *Result) error {
	if err := os.WriteFile(res.MainPath, []byte(mainSrc), filePerm); err != nil {
		return err
	}
	res.FilePaths = []string{res.MainPath}

	sources, err := evalrt.Sources()
	if err != nil {
		return err
	}
	names := make([]string, 0, len(sources))
	for name := range sources {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		content := strings.Replace(string(sources[name]), evalrtPackageClause, mainPackageClause, 1)
		path := filepath.Join(res.Dir, rtFilePrefix+name)
		if err := os.WriteFile(path, []byte(content), filePerm); err != nil {
			return err
		}
		res.FilePaths = append(res.FilePaths, path)
	}
	return nil
}
