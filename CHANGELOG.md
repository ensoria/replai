# Changelog

## v0.0.5

### Added

- Both `replai eval` and `replai session eval` accept a code argument, stdin selected with `-`, or a file selected with `--file` or `-f`. Conflicting input sources return a JSON usage error.
- Added Linux arm64 support. The Go 1.26.4 CI matrix covers macOS arm64, Linux amd64, and Linux arm64.
- Added installation and coding-agent setup instructions to the [README](README.md), and published a [CLI and AI usage guide](AI_USAGE.md) with JSON response shapes, workspace examples, and a reusable Skill.

### Changed

- Installing and evaluating with replai now requires Go 1.26.4 or newer. The project being evaluated may require a newer Go version.
- `replai version` reports the main module version recorded in the executable's Go build information. It returns `(devel)` when the version is unavailable.
- The JSON body limit defaults to 16,384 bytes on `eval`, `session eval`, and `session vars`. Set `--max-output` to `0` to disable the parent limit or to a value of at least `256`. Truncated responses preserve success or failure, the exit code, and the error kind when present. The child still limits each value's JSON representation to 262,144 bytes.

### Fixed

- Isolated generated source and binaries per evaluation so concurrent CLI calls receive their own values and types.
- Serialized operations on the same session and committed replay state and history together. Ending a session prevents waiting evaluations from recreating it, and `session log` reads only committed history.
- Resolved the Go module from the physical working directory and respected explicit and discovered Go workspace settings. The first explicit sibling import can create a fallback workspace when the user has delegated workspace selection.
- Mapped syntax and compiler errors to the original input's lines and byte columns, including `:type` and replayed session entries. Panic frames show the relevant source lines, including on paths containing spaces.
- Applied `--restrict` to the direct import paths in generated code, including blank, dot, aliased, automatic, and session imports. Diagnostics consistently select the first blocked path in lexical order.

### Build caching

Each evaluation uses a fresh build directory. Even with identical input, the generated source path can change the runner's cache key and cause a rebuild. Go can still reuse cached dependencies.
