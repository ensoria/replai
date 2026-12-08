# Using replai with a coding agent

Run replai through the agent's shell from the Go module under investigation. Start with the [installation and PATH setup](README.md#install), then use the [CLI examples](#quick-start), copy the [reusable Skill](#reusable-agent-skill), or follow the [agent setup checks](#verify-agent-setup).

## Quick start

Run these commands in the target module.

```sh
go version
replai version
replai eval '1 + 2'
replai eval ':funcs fmt'
replai eval ':type fmt.Sprint(1)'
```

Check that both version commands succeed and that the Go on the shell's `PATH` is 1.26.4 or newer. The first evaluation should exit with code 0 and return `ok: true` and `value.json: 3`. The type query should return `type: "string"`. Use `:funcs`, `:fields`, or `:doc` to inspect an unfamiliar API before choosing a call to evaluate.

Use one-shot `eval` for an authorized check with side effects. Start a session when a later evaluation needs variables, imports, or declarations from an earlier step and the earlier snippets can be safely re-executed.

## Choose an input source

Both `replai eval [code]` and `replai session eval <id> [code]` accept a code argument, `-` to read stdin, or `--file FILE` (`-f FILE`). Choose one input source. A missing source, conflicting sources, an empty file path, or a file read error returns exit code 2 and a JSON diagnostic.

The shell examples below evaluate the same two lines and return `42`. A snippet file contains Go snippet text, so it can use a plain text extension.

```sh
replai eval 'n := 40
n + 2'

replai eval - <<'GO'
n := 40
n + 2
GO

cat > snippet.txt <<'GO'
n := 40
n + 2
GO
replai eval --file snippet.txt
```

A snippet can contain a single expression, a block of statements with an optional trailing expression, top-level `func` and `type` declarations, and leading imports. A trailing expression supplies the result of a statement block. A session retains definitions from successful evaluations. When every variable on the left of a top-level `:=` is already defined, replai rewrites it to an assignment.

## Sessions

This example uses `jq` to read the session ID. It uses `snippet.txt` from the input example above.

```sh
session_id=$(replai session start | jq -er '.session_id')
replai session eval "$session_id" --file snippet.txt
replai session eval "$session_id" ':type n'
replai session vars "$session_id"
replai session log "$session_id"
replai session end "$session_id"
```

An evaluation re-executes earlier successful snippets before running the current one. The current snippet's stdout and stderr go into the result. Earlier code can repeat file writes, HTTP requests, or other side effects. Use a session for read-only work or for operations you can safely repeat. Inspection commands such as `:type` and `:vars` read the session without running its snippets.

A session evaluation that reaches the engine records its input and response, including evaluation failures and meta commands. Successful evaluations update the replay state. A lock serializes operations on the same session, and the state and the committed history advance together. If saving fails after evaluation, the CLI can report an error even though the snippet already produced external side effects. Check those effects before retrying.

`session log` returns the committed records in a single JSON object, in evaluation order. Each record contains `time`, `input`, and `output`. `time` is a UTC timestamp and `output` is the recorded JSON response, including any truncation applied when it was produced. State and history are stored under `<module>/.replai/sessions/` as `<id>.json` and `<id>.jsonl`. `:reset` clears the replay entries and imports while retaining the history. `session end` removes the session state and its history.

## Locate the Go module and workspace

replai resolves symlinks and walks up from the current directory to the nearest `go.mod`. That module directory is the base for package resolution, the generated runner, session storage, and the child process's working directory. At a workspace root that has `go.work` and no containing module, enter a member module to evaluate code.

replai uses the first available workspace setting in the following order.

1. An absolute workspace path in `GOWORK`, or `GOWORK=off` to disable workspace mode.
2. The closest `go.work` found at or above the module directory, using Go's usual discovery.
3. A valid workspace previously generated at `<module>/.replai/go.work`.

Unset `GOWORK` or set it to `auto` to use discovery. A selected user workspace supplies the settings for imports, builds, and package inspection. When no user workspace is selected, evaluating a missing explicit import can generate a workspace for an adjacent module and retry the build. Use the full import path on the first evaluation to identify that module.

Generated source and binaries are written under `<module>/.replai/run/eval-*/`. The per-evaluation directory is cleaned up after use. The `.replai` directory has its own ignore file. Snippets themselves can interact with files outside that directory according to the shell process's permissions.

Auto-import resolves package names by the referenced symbol and reports the added paths in `auto_imports`. Go's rules for dependencies and `internal` packages apply. A module-root `internal` package can be used from its own module. An `internal` package nested under another package can only be used within the tree allowed by Go. Move the verification into an eligible Go package if you need to inspect it directly.

This example creates a temporary pair of modules. The first evaluation uses the app's `internal` package from a subdirectory and returns `"app"`. The explicit import makes the sibling module available in the next evaluation, which resolves it automatically. Both sibling evaluations return `"shared"`.

```sh
workspace=$(mktemp -d)
mkdir -p "$workspace/app/cmd/demo" "$workspace/app/internal/identity" "$workspace/shared"

(
  cd "$workspace/shared"
  go mod init example.com/shared
  cat > shared.go <<'GO'
package shared

func Label() string { return "shared" }
GO
)

(
  cd "$workspace/app"
  go mod init example.com/app
  cat > internal/identity/identity.go <<'GO'
package identity

func Label() string { return "app" }
GO
  cd cmd/demo
  GOWORK=auto replai eval 'import "example.com/app/internal/identity"
identity.Label()'
  GOWORK=auto replai eval 'import "example.com/shared"
shared.Label()'
  GOWORK=auto replai eval 'shared.Label()'
)
```

If a package qualifier is undefined, first verify the symbol with `:funcs` or `:doc` and try an explicit import. A misspelled symbol can prevent auto-import from finding a candidate. Once the import path is resolved, the diagnostic may suggest a similar exported name. For workspace problems, check `GOWORK`, the target module directory, and the import path in the first explicit sibling import.

## CLI commands and responses

The commands below print one JSON object to stdout followed by a newline. Values such as session IDs, absolute paths, timestamps, and execution times can vary. Parse the fields of the returned object and check the process exit code.

| Command | Fields on success |
| --- | --- |
| `replai eval [code]` | Evaluation envelope or the response of a meta command. |
| `replai session start` | `ok`, `session_id`, `project` containing the module root, and `note`. |
| `replai session eval <id> [code]` | The same evaluation or meta response as `eval`. |
| `replai session vars <id>` | `ok` and `vars`, an array of objects with `name` and `type`. |
| `replai session log <id>` | `ok`, `session_id`, and the `log` array of committed records. |
| `replai session end <id>` | `ok` and `ended`, the deleted session ID. |
| `replai version` | `ok` and `version` from Go build metadata. This can be a tag, a pseudo-version, a version with `+dirty`, or `(devel)`. Missing version metadata yields `(devel)`. |
| `replai --help --json` | `ok` and `command`. A command has `name`, `usage`, `description`, and optional `flags` and `subcommands`. Each flag has `name`, `type`, `default`, `description`, and `shorthand` when available. |

Use `replai eval --help --json` or `replai session eval --help --json` to discover flags, including the `file` flag with shorthand `f`. `replai completion bash`, `zsh`, `fish`, or `powershell` prints a shell completion script. Route that output to the shell completion setup.

### Evaluation envelope

| Field | Meaning |
| --- | --- |
| `ok` | The evaluation completed successfully. |
| `value` or `values` | Single result or an array of multiple results. A result may contain `repr`, `type`, `json`, and `err`. Statement-only snippets can omit both result fields. |
| `stdout` and `stderr` | Text produced by the evaluated snippet, stored separately from the result value. |
| `defined` | Variable names defined or updated by the snippet. |
| `auto_imports` | Import paths added automatically, when present. |
| `duration_ms` | Time spent running the current snippet in milliseconds. |
| `truncated` and `truncated_fields` | Whether a JSON payload was shortened, and the affected fields when present. |
| `error` | The diagnostic on failure. |

`repr` expands pointers into their values and marks cycles and formatter omissions. Time values use RFC 3339 with optional fractional seconds. Durations show a readable value and nanoseconds. Byte slices display UTF-8 text or a bounded hexadecimal representation. `json` is available when the result can be marshaled and fits the size limits.

A trailing Go `error` is represented as `err` on the final result, or as an error-only result when there are no other return values. Read `err.nil` and, when present, `err.message` and `err.type`. A non-nil returned error is result data, so the command can exit with code 0 and `ok: true`. A final untyped nil in a multiple-value result is interpreted as a nil error.

```sh
replai eval 'strconv.Atoi("invalid")'
replai eval 'fmt.Println("hello")'
```

The first command returns `value.err.nil: false`. The second returns `stdout: "hello\n"` alongside the result values.

### Meta commands

Pass a colon-prefixed command as the input to `eval` or `session eval`. Package arguments can be full import paths, standard library paths, or paths relative to the module root.

| Meta command | Fields on success, in addition to `ok` |
| --- | --- |
| `:type <expr>` | `expr` and its static `type`. |
| `:funcs <pkg>` | `package` and `functions`, with `name`, `signature`, and an optional first doc line in `doc`. |
| `:fields <pkg>.<Type>` | `type` and `fields`, with `name`, `type`, and an optional `tag`. |
| `:doc <pkg>[.<Symbol>]` | `symbol` and `doc`. |
| `:vars` | `vars`, with `name` and `type` for each session variable. |
| `:imports` | `imports`, with `path` and an optional `alias`. |
| `:reset` | `reset: true`. |
| `:help` | `commands`, with `command`, `usage`, and `description`. |

```sh
replai eval ':fields net/url.URL'
replai eval ':doc fmt.Sprintf'
replai eval ':help'
```

### Exit codes and recovery

| Exit code | Diagnostic | Recovery |
| --- | --- | --- |
| `0` | Success. A result may contain a Go error value. | Check the command's payload and any `err` on the result. |
| `1` | `compile`, `panic`, `runtime`, or a meta lookup failure such as `internal`. | Read `error.message` and any `error.suggestion`. Inspect `error.position` or `error.stack` if available. |
| `2` | Usage or setup error, commonly `internal`. | Check the command, input source, project directory, flags, or reported session/storage error. |
| `124` | `timeout`. | Inspect partial stdout/stderr. Check for blocking code or use a longer timeout for a known slow evaluation. |

Failures return `ok: false` and `error.kind` and `error.message`. The diagnostic may include `position`, `suggestion`, and `stack`. Source positions use 1-based lines and byte columns. For `:type` the position includes the command prefix. When a replayed snippet fails to compile, the message identifies its 0-based session entry and uses that entry's source coordinates. Panic frames can refer to `snippet:<line>` or `session entry[<index>]:<line>`. If replay fails, examine `session log`, then use `:reset` or a new session to evaluate a corrected sequence.

### Flags and output limits

| Flag | Default | Behavior |
| --- | --- | --- |
| `--file`, `-f` | Unset | Read a snippet file for `eval` or `session eval`. |
| `--timeout` | `30s` | Time limit for the evaluation child, including session replay. The build has a separate five-minute deadline per attempt. |
| `--depth` | `5` | Maximum nesting depth of expanded values in `repr`. |
| `--max-items` | `50` | Maximum items rendered per slice, array, or map in `repr`. |
| `--max-str` | `2000` | Maximum string bytes rendered per string in `repr`. |
| `--max-output` | `16384` | JSON body limit in bytes for `eval`, `session eval`, and `session vars`. Use `0` to disable this budget or a value of at least `256`. |
| `--max-mem` | `512MiB` | Sets the evaluation child's `GOMEMLIMIT`, a soft target for Go's runtime. The child process can use more memory. |
| `--restrict` | `false` | Checks direct import paths in generated snippets before evaluation. |
| `--json` | `false` | Requests JSON CLI help with `--help`. CLI help already uses JSON by default. |

The JSON byte limit excludes the final newline. It can remove value JSON, shorten output and diagnostic strings, or replace an oversized response with a compact result. The response preserves `ok`, the exit code, and the error kind on failure. Read `truncated_fields` to identify lost payload, such as `value.json`, `stdout`, `meta`, or `envelope`. A compact success can describe an evaluation that already ran and was saved to a session. Before retrying, consider whether it can safely run again.

The child separately omits a captured value's JSON form when it exceeds 262,144 bytes, with the omission reported in `truncated_fields` even if the parent budget is disabled. Formatter limits insert markers in `repr`. For large values, ask for a smaller projection or adjust the relevant formatter flag. CLI help and session history have their own response shapes and are available in full.

`--restrict` checks `os`, `os/exec`, `net`, `syscall`, and their subpackages by path. Explicit, automatic, and session imports all use this check regardless of import alias. If several are blocked, the first path in lexical order appears in the diagnostic. Evaluate trusted local code. Imported packages still run with the child process's permissions, and the restriction checks only the generated snippet's direct imports.

## Reusable agent Skill

Copy the following file contents into the `replai/SKILL.md` path for your agent listed in the [README](README.md#use-replai-with-a-coding-agent).

````markdown
---
name: replai
description: Use replai from a Go module to inspect package APIs, check static types, or verify small Go examples at runtime.
---

# replai

- Run shell commands from the relevant Go module. Confirm that `go version` and `replai version` work in that shell. For a smoke test, run `replai eval '1 + 2'` and check that it exits with code 0 and that `value` contains `"json": 3`.
- Inspect unfamiliar APIs with `replai eval ':funcs <pkg>'`, `:fields <pkg>.<Type>`, or `:doc <pkg>[.<Symbol>]`. Use `:type <expr>` when only the static type is needed.
- Use one-shot evaluation for an authorized check with side effects. For multiline snippets, pass one code argument, pipe the snippet into `replai eval -`, or use `replai eval --file FILE`.
- Use a session when later snippets need earlier definitions and re-execution is acceptable. Earlier snippets run again on each code evaluation. End the session when it is no longer needed.
- Read the exit code and JSON together. Check `error` on failure, `value.err` or the last item's `err` for a returned Go error, and `truncated_fields` for missing payload. Prefer selecting a smaller part of the value if the response is too large.
- Use `replai --help --json` for CLI usage and `replai eval ':help'` for meta commands. If replai is unavailable, report what failed and use the project's usual Go tools.
````

## Verify agent setup

1. **Check instruction discovery.** Put the README's short instruction in the repository file for your client. Start a fresh agent session in the target module. Ask the agent which repository instructions it loaded and check that it identifies the expected file and rule. To check the rule itself, ask it to inspect the exported functions in `fmt` and observe whether it uses replai.
2. **Check explicit Skill selection.** Place the Skill in the documented project path. Start a fresh session. In Codex CLI or the IDE, select `$replai`. In Claude Code, use `/replai`. In a supported Copilot client, explicitly ask it to use the replai Skill and check any Skill listing or trace the client provides. Ask for the `1 + 2` smoke test. [Codex Skills](https://learn.chatgpt.com/docs/build-skills) · [Claude Code Skills](https://code.claude.com/docs/en/skills) · [Copilot Skills](https://docs.github.com/en/copilot/how-tos/copilot-on-github/customize-copilot/customize-cloud-agent/add-skills)
3. **Check execution.** Inspect the shell call and its result. The command should run in the intended Go module, return exit code 0, and produce a JSON object with `ok: true` and `value.json: 3`. If the client loads instructions but cannot execute the command, check its shell permissions, working directory, and `PATH`. For Go build-cache errors, run `go env GOCACHE` in the agent's shell and check that the directory is writable there.
4. **Check automatic selection if you use it.** In a new session, ask for a small Go API inspection without naming replai. Record the client, version, prompt, and whether it selected the Skill or ran the CLI. Automatic selection depends on the client and request.

For Copilot cloud agent running on GitHub Actions, add Go and replai to the `copilot-setup-steps` job in `.github/workflows/copilot-setup-steps.yml` on the default branch. Inspect the job log, then repeat the version checks and smoke test in the agent session. [Configure the Copilot environment](https://docs.github.com/en/copilot/how-tos/copilot-on-github/customize-copilot/customize-cloud-agent/customize-the-agent-environment)
