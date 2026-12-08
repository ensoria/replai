package errmap

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ensoria/replai/internal/codegen"
	"github.com/ensoria/replai/internal/envelope"
)

// Origin of a mapped build error.
const (
	OriginSnippet = "snippet"
	OriginEntry   = "entry"
	OriginHarness = "harness"
)

var (
	buildErrRe = regexp.MustCompile(`(?m)^(.*\.go):(\d+)(?::(\d+))?: (.+)$`)
	positionRe = regexp.MustCompile(`^(.*\.go):(\d+)(?::(\d+))?$`)

	panicHeadRe = regexp.MustCompile(`(?m)^(panic: .*|fatal error: .*)$`)
)

// BuildErr is one compiler diagnostic mapped back to user coordinates.
type BuildErr struct {
	Origin string
	Entry  int // session entry index when Origin == OriginEntry
	Line   int // line within the originating snippet
	Column int
	Msg    string
}

// Position returns a user-source position when both coordinates are known.
func (e *BuildErr) Position() *envelope.Position {
	if e.Origin == OriginHarness || e.Line <= 0 || e.Column <= 0 {
		return nil
	}
	return &envelope.Position{Line: e.Line, Column: e.Column}
}

// MapBuildErrors parses go build diagnostics, including those outside the
// generated file, and maps positions attributable to the current evaluation.
func MapBuildErrors(stderr, mainPath string, lineMap []*codegen.LineRange) []*BuildErr {
	var out []*BuildErr
	for _, match := range buildErrRe.FindAllStringSubmatch(stderr, -1) {
		diagnostic := newBuildError(match[2], match[3], match[4])
		if isGeneratedFile(match[1], mainPath) {
			mapPosition(diagnostic, lineMap)
		}
		out = append(out, diagnostic)
	}
	return out
}

// MapDiagnostic maps a diagnostic whose filename and position are separate
// from its message, as returned by Go package loading.
func MapDiagnostic(position, message, mainPath string, lineMap []*codegen.LineRange) *BuildErr {
	match := positionRe.FindStringSubmatch(position)
	if match == nil || !isGeneratedFile(match[1], mainPath) {
		return nil
	}
	diagnostic := newBuildError(match[2], match[3], message)
	mapPosition(diagnostic, lineMap)
	return diagnostic
}

func newBuildError(line, column, message string) *BuildErr {
	row, _ := strconv.Atoi(line)
	col, _ := strconv.Atoi(column)
	return &BuildErr{Origin: OriginHarness, Line: row, Column: col, Msg: message}
}

func isGeneratedFile(file, mainPath string) bool {
	file = filepath.Clean(file)
	mainPath = filepath.Clean(mainPath)
	return file == mainPath || (!filepath.IsAbs(file) && strings.HasSuffix(mainPath, string(filepath.Separator)+file))
}

func mapPosition(diagnostic *BuildErr, lineMap []*codegen.LineRange) {
	for _, lr := range lineMap {
		if diagnostic.Line < lr.Start || diagnostic.Line > lr.End || lr.Entry == codegen.EntryHarness {
			continue
		}
		if diagnostic.Line == lr.Start && diagnostic.Column > 0 {
			diagnostic.Column += lr.SrcColumnOffset
		}
		diagnostic.Line = lr.SrcStart + diagnostic.Line - lr.Start
		if lr.Entry == codegen.EntryCurrent {
			diagnostic.Origin = OriginSnippet
		} else {
			diagnostic.Origin = OriginEntry
			diagnostic.Entry = lr.Entry
		}
		return
	}
}

// Primary picks the diagnostic to surface: the first snippet error, else the
// first entry error, else the first one at all.
func Primary(errs []*BuildErr) *BuildErr {
	for _, e := range errs {
		if e.Origin == OriginSnippet {
			return e
		}
	}
	for _, e := range errs {
		if e.Origin == OriginEntry {
			return e
		}
	}
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// CleanCrash extracts a concise message and a cleaned stack from the raw
// stderr of a child that died without writing its envelope (fatal error,
// unrecovered goroutine panic, os.Exit). References to the generated file
// are remapped to snippet/entry coordinates via the line map.
func CleanCrash(diag, mainPath string, lineMap []*codegen.LineRange) (string, []string) {
	msg := strings.TrimSpace(diag)
	if m := panicHeadRe.FindString(diag); m != "" {
		msg = m
	} else if idx := strings.IndexByte(msg, '\n'); idx > 0 {
		msg = msg[:idx]
	}
	var stack []string
	for _, line := range strings.Split(diag, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "goroutine ") {
			continue
		}
		if strings.HasPrefix(trimmed, "panic: ") || strings.HasPrefix(trimmed, "fatal error: ") {
			continue
		}
		if strings.Contains(trimmed, "zz_replai_rt_") || strings.HasPrefix(trimmed, "runtime.") {
			continue
		}
		stack = append(stack, remapGenFileRefs(trimmed, mainPath, lineMap))
		if len(stack) >= maxCrashStackLines {
			break
		}
	}
	return msg, stack
}

var genLineRefRe = regexp.MustCompile(`:(\d+)`)

// remapGenFileRefs rewrites "<mainPath>:NN" references into snippet/entry
// coordinates.
func remapGenFileRefs(line, mainPath string, lineMap []*codegen.LineRange) string {
	if mainPath == "" || !strings.Contains(line, mainPath) {
		return line
	}
	idx := strings.Index(line, mainPath)
	rest := line[idx+len(mainPath):]
	m := genLineRefRe.FindStringSubmatch(rest)
	if m == nil {
		return line
	}
	genLine, _ := strconv.Atoi(m[1])
	for _, lr := range lineMap {
		if genLine >= lr.Start && genLine <= lr.End {
			src := lr.SrcStart + (genLine - lr.Start)
			loc := fmt.Sprintf("snippet:%d", src)
			if lr.Entry >= 0 {
				loc = fmt.Sprintf("session entry[%d]:%d", lr.Entry, src)
			}
			return line[:idx] + loc
		}
	}
	return line
}

const maxCrashStackLines = 20
