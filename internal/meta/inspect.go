package meta

import (
	"fmt"
	"go/ast"
	"go/doc"
	"go/token"
	"go/types"
	"slices"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/ensoria/replai/internal/envelope"
	"github.com/ensoria/replai/internal/project"
)

var loadMode = packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
	packages.NeedTypes | packages.NeedTypesInfo | packages.NeedSyntax | packages.NeedImports

func load(p *project.Project, pattern string) (*packages.Package, []byte, int) {
	cfg := &packages.Config{Mode: loadMode, Dir: p.Root, Env: p.GoEnv(), Fset: token.NewFileSet()}
	pkgs, err := packages.Load(cfg, pattern)
	if err != nil {
		data, exit := errOutput(envelope.KindInternal, fmt.Sprintf("failed to load %q: %v", pattern, err), "", exitError)
		return nil, data, exit
	}
	if len(pkgs) == 0 {
		return packageNotFound(p, pattern)
	}

	pkg := pkgs[0]
	for _, diagnostic := range pkg.Errors {
		if diagnostic.Kind == packages.ListError {
			data, exit := errOutput(envelope.KindInternal, diagnostic.Msg, "", exitError)
			return pkg, data, exit
		}
	}
	if pkg.Types == nil {
		_, out, exit := packageNotFound(p, pattern)
		return pkg, out, exit
	}
	return pkg, nil, exitOK
}

func packageNotFound(p *project.Project, pattern string) (*packages.Package, []byte, int) {
	data, exit := errOutput(envelope.KindInternal, fmt.Sprintf("package %q not found from %s", pattern, p.Root),
		"use a full import path (e.g. github.com/ensoria/rest) or a relative one (./pkg/foo)", exitError)
	return nil, data, exit
}

// fullQualifier renders type names with complete package paths.
func fullQualifier(p *types.Package) string { return p.Path() }

// shortQualifier renders type names with package short names for signature
// readability.
func shortQualifier(p *types.Package) string { return p.Name() }

type funcInfo struct {
	Name      string `json:"name"`
	Signature string `json:"signature"`
	Doc       string `json:"doc,omitempty"`
}

type funcsOut struct {
	OK        bool        `json:"ok"`
	Package   string      `json:"package"`
	Functions []*funcInfo `json:"functions"`
}

func runFuncs(p *project.Project, arg string) ([]byte, int) {
	if arg == "" {
		return errOutput(envelope.KindInternal, "usage: :funcs <pkg>", "", exitUsage)
	}
	pkg, errData, exit := load(p, arg)
	if errData != nil {
		return errData, exit
	}
	funcs := exportedFunctions(pkg.Types.Scope(), collectDocs(pkg))
	sort.Slice(funcs, func(i, j int) bool { return funcs[i].Name < funcs[j].Name })
	return marshal(&funcsOut{OK: true, Package: pkg.PkgPath, Functions: funcs}, exitOK)
}

func exportedFunctions(scope *types.Scope, docs map[string]string) []*funcInfo {
	funcs := []*funcInfo{}
	for _, name := range scope.Names() {
		if !token.IsExported(name) {
			continue
		}
		switch obj := scope.Lookup(name).(type) {
		case *types.Func:
			funcs = append(funcs, newFuncInfo(name, obj, docs[name]))
		case *types.TypeName:
			funcs = append(funcs, exportedMethods(obj, docs)...)
		}
	}
	return funcs
}

func exportedMethods(obj *types.TypeName, docs map[string]string) []*funcInfo {
	named, ok := obj.Type().(*types.Named)
	if !ok {
		return nil
	}

	var methods []*funcInfo
	for i := 0; i < named.NumMethods(); i++ {
		method := named.Method(i)
		if !method.Exported() {
			continue
		}
		name := obj.Name() + "." + method.Name()
		methods = append(methods, newFuncInfo(name, method, docs[name]))
	}
	return methods
}

func newFuncInfo(name string, fn *types.Func, doc string) *funcInfo {
	return &funcInfo{Name: name, Signature: types.ObjectString(fn, shortQualifier), Doc: doc}
}

// collectDocs maps "Func" and "Type.Method" to the first line of their doc
// comments.
func collectDocs(pkg *packages.Package) map[string]string {
	out := map[string]string{}
	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Doc == nil {
				continue
			}
			out[funcDocKey(fd)] = firstLine(fd.Doc.Text())
		}
	}
	return out
}

func funcDocKey(fn *ast.FuncDecl) string {
	name := fn.Name.Name
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return name
	}
	receiver := recvTypeName(fn.Recv.List[0].Type)
	if receiver == "" {
		return name
	}
	return receiver + "." + name
}

func recvTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return recvTypeName(t.X)
	case *ast.IndexExpr:
		return recvTypeName(t.X)
	case *ast.IndexListExpr:
		return recvTypeName(t.X)
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

type fieldInfo struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Tag  string `json:"tag,omitempty"`
}

type fieldsOut struct {
	OK     bool         `json:"ok"`
	Type   string       `json:"type"`
	Fields []*fieldInfo `json:"fields"`
}

func runFields(p *project.Project, arg string) ([]byte, int) {
	pkgPath, typeName, ok := splitSymbol(strings.TrimPrefix(arg, "*"))
	if !ok {
		return errOutput(envelope.KindInternal, "usage: :fields <pkg>.<Type>", "example: :fields github.com/ensoria/rest.Server", exitUsage)
	}
	pkg, errData, exit := load(p, pkgPath)
	if errData != nil {
		return errData, exit
	}
	obj := pkg.Types.Scope().Lookup(typeName)
	if obj == nil {
		return errOutput(envelope.KindInternal,
			fmt.Sprintf("type %s not found in %s", typeName, pkg.PkgPath),
			fmt.Sprintf("use `:funcs %s` to list the package API", pkg.PkgPath), exitError)
	}
	structType, ok := obj.Type().Underlying().(*types.Struct)
	if !ok {
		return errOutput(envelope.KindInternal,
			fmt.Sprintf("%s.%s is not a struct (underlying: %s)", pkg.PkgPath, typeName, obj.Type().Underlying().String()),
			"", exitError)
	}
	fields := make([]*fieldInfo, 0, structType.NumFields())
	for i := 0; i < structType.NumFields(); i++ {
		f := structType.Field(i)
		fields = append(fields, &fieldInfo{
			Name: f.Name(),
			Type: types.TypeString(f.Type(), shortQualifier),
			Tag:  structType.Tag(i),
		})
	}
	return marshal(&fieldsOut{OK: true, Type: pkg.PkgPath + "." + typeName, Fields: fields}, exitOK)
}

type docOut struct {
	OK     bool   `json:"ok"`
	Symbol string `json:"symbol"`
	Doc    string `json:"doc"`
}

func runDoc(p *project.Project, arg string) ([]byte, int) {
	if arg == "" {
		return errOutput(envelope.KindInternal, "usage: :doc <pkg>[.<Symbol>]", "", exitUsage)
	}
	// Try the whole argument as a package first, then as pkg.Symbol.
	if pkg, errData, _ := load(p, arg); errData == nil {
		text, err := packageDoc(pkg, "")
		if err == nil {
			return marshal(&docOut{OK: true, Symbol: pkg.PkgPath, Doc: text}, exitOK)
		}
	}
	pkgPath, symbol, ok := splitSymbol(arg)
	if !ok {
		return errOutput(envelope.KindInternal, fmt.Sprintf("package or symbol %q not found", arg), "", exitError)
	}
	pkg, errData, exit := load(p, pkgPath)
	if errData != nil {
		return errData, exit
	}
	text, err := packageDoc(pkg, symbol)
	if err != nil {
		return errOutput(envelope.KindInternal, err.Error(),
			fmt.Sprintf("use `:funcs %s` to list the package API", pkg.PkgPath), exitError)
	}
	return marshal(&docOut{OK: true, Symbol: pkgPath + "." + symbol, Doc: text}, exitOK)
}

func packageDoc(pkg *packages.Package, symbol string) (string, error) {
	dp, err := doc.NewFromFiles(pkg.Fset, pkg.Syntax, pkg.PkgPath)
	if err != nil {
		return "", err
	}
	if symbol == "" {
		return strings.TrimSpace(dp.Doc), nil
	}
	for _, fn := range dp.Funcs {
		if fn.Name == symbol {
			return strings.TrimSpace(fn.Doc), nil
		}
	}
	for _, typ := range dp.Types {
		if text, found := typeDoc(typ, symbol); found {
			return strings.TrimSpace(text), nil
		}
	}
	if text, found := valueDoc(dp.Consts, symbol); found {
		return strings.TrimSpace(text), nil
	}
	if text, found := valueDoc(dp.Vars, symbol); found {
		return strings.TrimSpace(text), nil
	}
	return "", fmt.Errorf("symbol %s not found in %s", symbol, pkg.PkgPath)
}

func typeDoc(typ *doc.Type, symbol string) (string, bool) {
	if typ.Name == symbol {
		return typ.Doc, true
	}
	for _, member := range append(typ.Methods, typ.Funcs...) {
		if member.Name == symbol || typ.Name+"."+member.Name == symbol {
			return member.Doc, true
		}
	}
	return "", false
}

func valueDoc(values []*doc.Value, symbol string) (string, bool) {
	for _, value := range values {
		if slices.Contains(value.Names, symbol) {
			return value.Doc, true
		}
	}
	return "", false
}

// splitSymbol splits "pkg/path.Symbol" at the last dot after the last slash.
func splitSymbol(arg string) (string, string, bool) {
	lastSlash := strings.LastIndexByte(arg, '/')
	lastDot := strings.LastIndexByte(arg, '.')
	if lastDot <= lastSlash || lastDot == len(arg)-1 {
		return "", "", false
	}
	return arg[:lastDot], arg[lastDot+1:], true
}
