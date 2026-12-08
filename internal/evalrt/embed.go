package evalrt

import (
	"embed"
	"go/build"
	"io"
	"io/fs"
)

// The rt_*.go sources are embedded so the generated runner package is fully
// self-contained: codegen writes them next to the generated main.go with the
// package clause rewritten, giving the runner zero dependency on the replai
// module itself.
//
//go:embed rt_*.go
var rtFS embed.FS

// Sources returns the embedded runtime sources for the current build context.
func Sources() (map[string][]byte, error) {
	entries, err := fs.ReadDir(rtFS, ".")
	if err != nil {
		return nil, err
	}
	// Go ignores build constraints when given an explicit list of source files.
	ctx := build.Default
	ctx.OpenFile = func(name string) (io.ReadCloser, error) {
		return rtFS.Open(name)
	}
	out := make(map[string][]byte, len(entries))
	for _, e := range entries {
		name := e.Name()
		match, err := ctx.MatchFile(".", name)
		if err != nil {
			return nil, err
		}
		if !match {
			continue
		}
		data, err := rtFS.ReadFile(name)
		if err != nil {
			return nil, err
		}
		out[name] = data
	}
	return out, nil
}
