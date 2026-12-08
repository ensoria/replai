# replai — Go REPL for AI Agents

replai lets coding agents evaluate small Go snippets and inspect package APIs from the shell. It uses the nearest Go module, so you can check a function, inspect a return value, or look up a type using your project's code and dependencies.

Use replai locally with projects and snippets you trust. Evaluation runs with the permissions of the shell process.

## Install

Use **Go 1.26.4 or newer** for both installation and evaluation. replai is tested on macOS arm64, Linux amd64, and Linux arm64. The target module, workspace, or its dependencies can require a newer toolchain. [Go toolchain selection](https://go.dev/doc/toolchain)

```sh
go install github.com/ensoria/replai@latest
```

To pin the version, install the release tag.

```sh
go install github.com/ensoria/replai@v0.0.5
```

Go installs `replai` in the directory shown by `go env GOBIN`. If that value is empty, Go uses the `bin` directory under the first entry from `go env GOPATH`. With the default Go setup, that directory is `$HOME/go/bin`. [Go installation reference](https://pkg.go.dev/cmd/go#hdr-Compile_and_install_packages_and_dependencies)

Add the installation directory to your shell's `PATH` only if it is missing. The command below adds the default directory.

```sh
export PATH="$HOME/go/bin:$PATH"
```

Check the Go version and confirm which `replai` your shell finds.

```sh
go version
command -v replai
replai version
```

## Evaluate a snippet

Run these commands from the Go module you want to inspect.

```sh
replai eval '1 + 2'
replai eval ':funcs fmt'
```

The first command exits with code 0 and returns a JSON object with `ok: true` and `value.json: 3`. The second lists the exported functions and methods in `fmt`. See the [AI usage guide](AI_USAGE.md) for input methods, sessions, package resolution, and the JSON response format.

## Use replai with a coding agent

The agent needs shell access to the target Go module. Run the version checks and the evaluation example above in the shell the agent actually uses. For a hosted agent, install Go and replai in its execution environment.

For GitHub Copilot cloud agent on GitHub Actions, install the tools in the `copilot-setup-steps` job in `.github/workflows/copilot-setup-steps.yml` on the repository's default branch. [Copilot environment setup](https://docs.github.com/en/copilot/how-tos/copilot-on-github/customize-copilot/customize-cloud-agent/customize-the-agent-environment)

For a first run, paste the following into the agent's chat. For ongoing use, add it to the project's existing instruction file.

```markdown
When you need to inspect a Go package API or verify a small example at runtime,
use the shell to run replai from the relevant Go module directory.
For example, use `replai eval ':funcs fmt'` to inspect the fmt API and `replai eval '1 + 2'` as a smoke test.
Use one-shot evaluation for an authorized check with side effects.
If replai is unavailable, report that and use the project's usual Go tools.
```

The instructions above are enough to ask the agent to use replai. For a reusable Skill, copy the [replai Skill](AI_USAGE.md#reusable-agent-skill) into your repository and follow the [agent setup checks](AI_USAGE.md#verify-agent-setup).

| Agent | Project instructions | Project Skill |
| --- | --- | --- |
| Codex | `AGENTS.md` | `.agents/skills/replai/SKILL.md`. Select `$replai` in Codex CLI or the IDE extension. [Instructions](https://learn.chatgpt.com/docs/agent-configuration/agents-md) · [Skills](https://learn.chatgpt.com/docs/build-skills) |
| Claude Code | `CLAUDE.md`. To reuse an existing `AGENTS.md`, add `@AGENTS.md` to `CLAUDE.md`. | `.claude/skills/replai/SKILL.md`. Invoke it with `/replai`. [Instructions](https://code.claude.com/docs/en/memory) · [Skills](https://code.claude.com/docs/en/skills) |
| GitHub Copilot | `.github/copilot-instructions.md` | `.github/skills/replai/SKILL.md`. In Copilot CLI, mention `/replai` in your prompt. [Instruction support](https://docs.github.com/en/copilot/reference/custom-instructions-support) · [Copilot CLI Skills](https://docs.github.com/en/copilot/how-tos/copilot-cli/customize-copilot/add-skills) |

For repository development guidelines, see [ai-instructions.md](ai-instructions.md).
