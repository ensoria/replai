package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/mod/modfile"
)

const (
	goModFile  = "go.mod"
	goWorkFile = "go.work"

	replaiDirName   = ".replai"
	runDirName      = "run"
	sessionsDirName = "sessions"
	runDirPrefix    = "eval-"

	gitignoreName    = ".gitignore"
	gitignoreContent = "*\n"

	dirPerm = 0o755
)

// ErrNotFound reports that the current directory is outside a Go module.
var ErrNotFound = errors.New("no go.mod found in this directory or any parent; run replai inside a Go module")

// ErrWorkspaceRoot reports that a workspace exists without a containing module.
var ErrWorkspaceRoot = errors.New("no go.mod found in this directory; run replai inside a workspace member module")

// Project is the Go module replai operates on.
type Project struct {
	// Root is the physical directory containing go.mod.
	Root string
	// ModulePath is the module path declared in go.mod.
	ModulePath string

	userWorkspace string
	workspace     string
}

// Find resolves symbolic links and walks up to the nearest Go module.
func Find(start string) (*Project, error) {
	abs, err := filepath.Abs(start)
	if err != nil {
		return nil, err
	}
	physical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}

	dir, data, err := findModule(physical)
	if err == ErrNotFound && findWorkspaceFile(physical) != "" {
		return nil, ErrWorkspaceRoot
	}
	if err != nil {
		return nil, err
	}

	module := modfile.ModulePath(data)
	if module == "" {
		return nil, fmt.Errorf("no module directive in %s", filepath.Join(dir, goModFile))
	}
	p := &Project{Root: dir, ModulePath: module}
	p.selectWorkspace()
	return p, nil
}

func findModule(start string) (string, []byte, error) {
	for dir := start; ; dir = filepath.Dir(dir) {
		data, err := os.ReadFile(filepath.Join(dir, goModFile))
		if err == nil {
			return dir, data, nil
		}
		if !os.IsNotExist(err) {
			return "", nil, err
		}
		if filepath.Dir(dir) == dir {
			return "", nil, ErrNotFound
		}
	}
}

// EnsureLayout creates the .replai working directories and the self-ignoring
// .gitignore. It never touches files outside .replai.
func (p *Project) EnsureLayout() error {
	for _, dir := range []string{p.RunDir(), p.SessionsDir()} {
		if err := os.MkdirAll(dir, dirPerm); err != nil {
			return err
		}
	}
	gi := filepath.Join(p.ReplaiDir(), gitignoreName)
	if _, err := os.Stat(gi); os.IsNotExist(err) {
		return os.WriteFile(gi, []byte(gitignoreContent), 0o644)
	}
	return nil
}

func (p *Project) ReplaiDir() string   { return filepath.Join(p.Root, replaiDirName) }
func (p *Project) RunDir() string      { return filepath.Join(p.ReplaiDir(), runDirName) }
func (p *Project) SessionsDir() string { return filepath.Join(p.ReplaiDir(), sessionsDirName) }

// NewRunDir creates a private directory for one evaluation. The caller removes
// it after the build, execution, or type check finishes.
func (p *Project) NewRunDir() (string, error) {
	return os.MkdirTemp(p.RunDir(), runDirPrefix)
}
