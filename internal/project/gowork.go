package project

import (
	"go/version"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"
)

const (
	workspaceEnv     = "GOWORK"
	workspaceAuto    = "auto"
	defaultGoVersion = "1.24"
)

func (p *Project) selectWorkspace() {
	p.userWorkspace = os.Getenv(workspaceEnv)
	if p.userWorkspace == "" || p.userWorkspace == workspaceAuto {
		p.userWorkspace = findWorkspaceFile(p.Root)
	}
	p.workspace = p.userWorkspace
	path := p.GoWorkPath()
	if p.workspace == "" && validGeneratedWorkspace(path) {
		p.workspace = path
	}
}

// Older replai versions could write unquoted paths to the generated cache.
func validGeneratedWorkspace(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	_, err = modfile.ParseWork(path, data, nil)
	return err == nil
}

func findWorkspaceFile(dir string) string {
	for {
		path := filepath.Join(dir, goWorkFile)
		if isFile(path) {
			return path
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// GoWorkPath is the location of replai's generated sibling workspace.
func (p *Project) GoWorkPath() string {
	return filepath.Join(p.ReplaiDir(), goWorkFile)
}

// WorkEnv contains the same workspace and physical directory overrides for
// each tool that resolves imports in this project.
func (p *Project) WorkEnv() []string {
	return []string{workspaceEnv + "=" + p.workspace, "PWD=" + p.Root}
}

// GoEnv returns the environment for Go package loading in this project.
func (p *Project) GoEnv() []string {
	return append(os.Environ(), p.WorkEnv()...)
}

// EnsureSiblingWork selects a generated workspace when importPath belongs to
// a sibling module and the user has delegated workspace selection to replai.
func (p *Project) EnsureSiblingWork(importPath string) (bool, error) {
	if p.userWorkspace != "" {
		return false, nil
	}

	parent := filepath.Dir(p.Root)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return false, err
	}

	work := &modfile.WorkFile{Syntax: &modfile.FileSyntax{}}
	goVersion := defaultGoVersion
	foundSibling := false
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(parent, entry.Name())
		module, matches, err := p.readWorkspaceModule(dir, importPath)
		if err != nil {
			return false, err
		}
		if module == nil {
			continue
		}
		foundSibling = foundSibling || matches
		if module.Go != nil && version.Compare("go"+module.Go.Version, "go"+goVersion) > 0 {
			goVersion = module.Go.Version
		}
		work.AddNewUse(dir, "")
	}

	if !foundSibling {
		return false, nil
	}
	if err := work.AddGoStmt(goVersion); err != nil {
		return false, err
	}
	work.SortBlocks()

	path := p.GoWorkPath()
	if err := writeWorkspace(path, modfile.Format(work.Syntax)); err != nil {
		return false, err
	}
	p.workspace = path
	return true, nil
}

func (p *Project) readWorkspaceModule(dir, importPath string) (*modfile.File, bool, error) {
	path := filepath.Join(dir, goModFile)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	module := modfile.ModulePath(data)
	if module == "" {
		return nil, false, nil
	}

	matches := dir != p.Root && (importPath == module || strings.HasPrefix(importPath, module+"/"))
	file, err := modfile.ParseLax(path, data, nil)
	if err != nil && !matches && dir != p.Root {
		return nil, false, nil
	}
	return file, matches, err
}

func writeWorkspace(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".go.work-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
