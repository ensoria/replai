package meta

import (
	"fmt"
	"go/ast"
	"go/types"
	"os"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/ensoria/replai/internal/codegen"
	"github.com/ensoria/replai/internal/envelope"
	"github.com/ensoria/replai/internal/errmap"
	"github.com/ensoria/replai/internal/parse"
	"github.com/ensoria/replai/internal/project"
	"github.com/ensoria/replai/internal/session"
)

const captureFuncName = "replaiCapture"

type typeOut struct {
	OK   bool   `json:"ok"`
	Expr string `json:"expr"`
	Type string `json:"type"`
}

// runType reports the static type of an expression in the session context
// without executing anything: the usual runner package is generated, then
// type-checked in-process via go/packages.
func runType(p *project.Project, st *session.State, arg string, start *parse.Position) ([]byte, int) {
	if arg == "" {
		return errOutput(envelope.KindInternal, "usage: :type <expr>", "", exitUsage)
	}
	vars := map[string]bool{}
	if st != nil {
		vars = st.VarNames()
	}
	sn, err := parse.Classify(arg, vars)
	if err != nil {
		return typeParseError(err, start)
	}
	if sn.Kind != parse.KindExpr {
		return errOutput(envelope.KindInternal, "argument of :type must be a single expression",
			"statements and declarations have no type; evaluate them instead", exitUsage)
	}

	sn.SourcePosition = sn.SourcePosition.Rebase(start)
	for _, imported := range sn.Imports {
		imported.Position = imported.Position.Rebase(start)
	}

	runDir, err := p.NewRunDir()
	if err != nil {
		return errOutput(envelope.KindInternal, err.Error(), "", exitUsage)
	}
	defer os.RemoveAll(runDir)

	res, err := codegen.Generate(p, st, sn, runDir)
	if err != nil {
		if res != nil {
			diagnostics := errmap.MapBuildErrors(err.Error(), res.MainPath, res.LineMap)
			if diagnostic := errmap.Primary(diagnostics); diagnostic != nil {
				return typeBuildError(diagnostic)
			}
		}
		return errOutput(envelope.KindCompile, err.Error(), "", exitError)
	}
	pkg, errData, exit := load(p, res.Dir)
	if diagnostic := snippetTypeError(pkg, res); diagnostic != nil {
		return typeBuildError(diagnostic)
	}
	if errData != nil {
		return errData, exit
	}

	typ := captureArgType(pkg)
	if typ == "" {
		return errOutput(envelope.KindInternal, "could not determine the expression type", "", exitError)
	}
	return marshal(&typeOut{OK: true, Expr: sn.Source, Type: typ}, exitOK)
}

func typeParseError(err error, start *parse.Position) ([]byte, int) {
	if parsed, ok := err.(*parse.Error); ok {
		pos := (&parse.Position{Line: parsed.Line, Column: parsed.Column}).Rebase(start)
		return marshalDiagnostic(&envelope.Error{
			Kind: envelope.KindCompile, Message: parsed.Msg,
			Position: &envelope.Position{Line: pos.Line, Column: pos.Column},
		}, exitError)
	}
	return errOutput(envelope.KindCompile, err.Error(), "", exitError)
}

func typeBuildError(diagnostic *errmap.BuildErr) ([]byte, int) {
	message := diagnostic.Msg
	if diagnostic.Origin == errmap.OriginEntry {
		message = fmt.Sprintf("in session entry %d: %s", diagnostic.Entry, message)
	}
	return marshalDiagnostic(&envelope.Error{
		Kind: envelope.KindCompile, Message: message, Position: diagnostic.Position(),
	}, exitError)
}

// snippetTypeError handles both structured type errors and compiler
// diagnostics carried in a package-loading error.
func snippetTypeError(pkg *packages.Package, res *codegen.Result) *errmap.BuildErr {
	if pkg == nil {
		return nil
	}
	var diagnostics []*errmap.BuildErr
	for _, diagnostic := range pkg.Errors {
		switch diagnostic.Kind {
		case packages.TypeError, packages.ParseError:
			if mapped := errmap.MapDiagnostic(diagnostic.Pos, diagnostic.Msg, res.MainPath, res.LineMap); mapped != nil {
				diagnostics = append(diagnostics, mapped)
			}
		case packages.ListError:
			for _, mapped := range errmap.MapBuildErrors(diagnostic.Msg, res.MainPath, res.LineMap) {
				if mapped.Origin != errmap.OriginHarness {
					diagnostics = append(diagnostics, mapped)
				}
			}
		}
	}
	return errmap.Primary(diagnostics)
}

// captureArgType finds the replaiCapture call and reports the type of its
// value argument(s) with full package qualification.
func captureArgType(pkg *packages.Package) string {
	if pkg.TypesInfo == nil {
		return ""
	}
	for _, file := range pkg.Syntax {
		if result := findCaptureType(file, pkg.TypesInfo); result != "" {
			return result
		}
	}
	return ""
}

func findCaptureType(file *ast.File, info *types.Info) string {
	var result string
	ast.Inspect(file, func(node ast.Node) bool {
		if result != "" {
			return false
		}
		call, ok := node.(*ast.CallExpr)
		if !ok || !isCaptureCall(call) {
			return true
		}
		result = argumentTypes(call.Args, info)
		return false
	})
	return result
}

func isCaptureCall(call *ast.CallExpr) bool {
	ident, ok := call.Fun.(*ast.Ident)
	return ok && ident.Name == captureFuncName && len(call.Args) > 0
}

func argumentTypes(args []ast.Expr, info *types.Info) string {
	var parts []string
	for _, arg := range args {
		tv, ok := info.Types[arg]
		if !ok || tv.Type == nil {
			continue
		}
		parts = append(parts, typeString(tv.Type))
	}
	return strings.Join(parts, ", ")
}

func typeString(t types.Type) string {
	tuple, ok := t.(*types.Tuple)
	if !ok {
		return types.TypeString(t, fullQualifier)
	}

	parts := make([]string, tuple.Len())
	for i := range parts {
		parts[i] = types.TypeString(tuple.At(i).Type(), fullQualifier)
	}
	return "(" + strings.Join(parts, ", ") + ")"
}
