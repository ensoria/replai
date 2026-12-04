# replai v0.0.5 実装計画

README から replai の用途、インストール方法、Go の対応条件、コーディングエージェントに使わせる設定を確認できるようにする。AI エージェント向けの操作仕様を独立したガイドにまとめ、調査で再現した評価結果の取り違え、セッション状態の不整合、診断や出力の不具合を修正候補にする。

この計画はレビュー用の提案。修正案の優先度は、誤った成功結果、状態の不整合、診断・導入時の問題の順に置く。

## ドキュメント構成の確認

[README.md](../README.md) は冒頭から AI エージェント向けで、インストール手順と Go の対応条件がない。[SPECIFICATIONS.md](../SPECIFICATIONS.md) は多くの内容が README と重複し、削除済みの `replai repl` や、直接インポートを検査する `--restrict` の範囲を超えた説明も残っている。[ai-instructions.md](../ai-instructions.md) はこのリポジトリの開発規約で、`AGENTS.md`、`CLAUDE.md`、`.github/copilot-instructions.md` が同ファイルを参照している。

| 項目 | v0.0.5 の配置案 |
| --- | --- |
| 用途、Go プロジェクト内での実行、ローカルの信頼できるコードを評価する前提 | `README.md` |
| インストール、バージョン確認、Go の対応条件、最小の動作例 | `README.md` に英語で追加 |
| 利用側のプロジェクトでエージェントに replai を使わせる方法 | README に短い指示文と配置先を追加し、Skill の完成例と動作確認手順は `AI_USAGE.md` に置く |
| CLI・メタコマンド、入力形式、JSON スキーマと終了コード、表示・省略の規則 | 新規 `AI_USAGE.md` に英語で集約し、README から相対リンク |
| セッションの記録と再実行、型・API 調査、auto-import、ワークスペース、制限フラグ | `AI_USAGE.md` に現行実装と v0.0.5 の修正後の挙動を反映 |
| 出力の機械可読性と決定的な形式 | `AI_USAGE.md` にコマンド別の JSON 契約として記載。比較可能な項目はテストでも固定 |
| 起動時間の目標など、開発者向けの検証事項 | 当計画のリリース確認手順に移す。実測根拠が得られた値を公開文書に記載 |

文書は、導入と運用を分ける二文書構成を推奨する。独立した仕様書を維持する構成は、外部クライアントが参照する規範文書を版管理する必要が出た場合に有効。今回の CLI では、出力契約を利用例と同じガイドで読める方が、例と仕様のずれを抑えやすい。移管と参照整理が済んだ時点で `SPECIFICATIONS.md` を廃止する。

## 不具合と改善候補の調査

現行の作業ツリーを Go 1.26.4、macOS arm64 でビルドして調査した。既存の `go test -race -count=1 ./...` は成功。下記の CLI 確認は別の一時モジュールで行った。

| 優先度 | 再現した事象と原因 | 対応 |
| --- | --- | --- |
| 高 | 同じモジュールで異なる整数式を 8 件同時に評価すると、6 件が別入力の値を終了コード 0 で返し、1 件が生成ディレクトリの削除に失敗した。生成ソースと実行バイナリがプロジェクト単位で共用される。 | タスク 1 |
| 高 | セッション評価中に `session end` が成功した後、完了した評価が状態を再保存し、`session vars` が削除済みの ID を読み出せた。削除処理が評価と同じロックを取らない。 | タスク 1 |
| 高 | `eval --max-output 16 '1 + 2'` は 184 バイトの stdout、`ok: false`、終了コード 0。サイズ不足の `:help` も `ok: false` と終了コード 0 が同居した。出力整形が評価の終了コードと別に失敗へ置き換わる。 | タスク 2 |
| 中 | `--max-output 500000` で 270,000 文字を返すと、直列化可能な `value.json` が省略され、`truncated: false` だった。子プロセスの 262,144 バイト上限による省略が親に伝わらない。 | タスク 2 |
| 中 | 空白を含むディレクトリに置いた兄弟モジュールを明示インポートすると、生成した `go.work` の `use` が構文エラーになった。パスを引用せずに書き出している。空白のないパスでは同じインポートが成功した。 | タスク 3 |
| 中 | macOS の `/tmp` 経由でモジュールのサブディレクトリに入り、`widget.New("demo")` を評価すると `undefined: widget`。同じ場所へ `/private/tmp` 経由で入るか、`/tmp` 経由でモジュール直下から実行すると成功した。モジュールルートへの移動時に、goimports の作業ディレクトリと生成ファイルのパスでシンボリックリンクの表現が異なる。 | タスク 3 |
| 中 | 1 行目に `import "fmt"`、3 行目に空白 2 個で始まる `fmt.NotAFunction()` を渡すと、診断位置が 1 行目・5 列目になる。import 除去と前後の空白除去後の座標で行マップを作っている。 | タスク 4 |
| 中 | タグ `v0.0.4` のソースにも `0.1.0` がハードコードされ、現行 CLI も `version` で同値を返す。作業ツリーの最低 Go は 1.26.4 で、CI の指定は 1.25。Go 1.25.0 を `GOTOOLCHAIN=local` で選ぶと、現行ツリーはビルド開始時に拒否される。 | タスク 5 |

### 機能改善の提案

| 提案 | 利点と設計上の判断 | 優先度案 |
| --- | --- | --- |
| `session eval <id> -f FILE` を追加 | 一度保存した複数行のスニペットを一回評価とセッションの両方で使える。現行のセッションは標準入力 `-` に対応し、`-f` は未知のフラグになる。各コマンドのフラグは独立して保持し、引数・標準入力・ファイルが競合する指定は終了コード 2 とする。JSON ヘルプからも発見できるようにする。 | v0.0.5 の追加候補 |
| 生成ワークスペースがない状態から兄弟モジュールの auto-import を可能にする | 兄弟の公開 API を確認する最初の入力からパッケージ名だけで書ける。現行の空白なしの構成で `lib.Answer` は未定義、明示インポートでワークスペースが生成された後は同じ式が成功した。候補が複数ある場合の扱いと、ユーザー管理の `go.work` や `GOWORK=off` の優先順位を決める必要がある。 | 別途設計する候補。v0.0.5 のガイドでは明示インポートを起点にする |
| セッション履歴の部分取得 | 長い履歴から直近の試行だけを取り出せる。現行は JSONL 全体を読み、単一 JSON で返す。最大件数、並行追記時の読み取り境界、取り残した履歴の再取得方法を一緒に設計する。 | 別途設計する候補 |

## Go 対応方針のレビュー

- **1.26.4 を最低要件にする案を暫定採用。** 作業ツリーの `go.mod` に合わせ、CI のツールチェーンを明示的にそろえる。インストール環境に 1.26.4 以上が必要になる。自動切り替えを有効にした Go コマンドが別のツールチェーンを選ぶ場合は、手元で固定したツールチェーンでの対応確認と区別する。[Go Toolchains](https://go.dev/doc/toolchain)
- **1.25.0 を最低要件にする案。** `v0.0.4` の `go` 行および確認した主要依存の最低要件と同じ水準で導入できる。一時コピーの `go` 行を 1.25.0 にした環境では、Go 1.25.0 で CLI をビルドし、物理パスから `go test -count=1 ./...` を通過した。`/tmp` 経由の auto-import の失敗は Go 1.26.4 でビルドした CLI でも再現した。採用する場合は、1.25.0 と 1.26.4 の両方で修正後のビルドと race test を通し、CI でも両方を検証する。
- **評価対象プロジェクトの条件。** インストール時に使う Go と、実行時に replai が `PATH` から呼ぶ Go を区別する。Go 1.26.4 でビルドした replai は、`go 1.24.2` の一時モジュールで、Go 1.24.2 を使った式評価と `:type` が成功した。対応下限はインポート、セッション、メタコマンドを含む検証範囲で決める。対象の `go.mod` や `go.work`、依存が要求するツールチェーンも条件になる。

## 実装タスク

回帰ケースは Ginkgo を使い、対象ソースに対応するテストファイルに置く。パッケージごとの `*_suite_test.go` は 1 つにする。修正採否の確認が必要な既知の不具合を先にテストとして残す場合は、正しい期待値で Skip にし、`FIXME: consider fixing the implementation` を添える。

### 1. 評価の分離とセッション終了の直列化

対象は `internal/project/project.go`、`internal/codegen/codegen.go`、`internal/engine/engine.go`、`internal/meta/typecheck.go`、`internal/session/store.go` と対応するテスト。

- [ ] 同じモジュールに対する独立した CLI プロセスで、一回評価、別々のセッション、`:type` を並行実行する。各呼び出しが自分の値または型を返すこと、同じセッションの評価は既存どおり直列になることを検証する。
- [ ] 評価リクエストごとに `.replai/` 配下の一時ディレクトリを取得し、生成コード、ビルド出力、型検査の入力をその評価に閉じる。void 呼び出しの再試行は同じリクエストに属する。完了・失敗後にディレクトリを削除し、Go のビルドキャッシュは利用する。
- [ ] `session end` と評価を同じセッションロックで順序付ける。待機中の操作が別のロックを取得することを防ぐため、セッション終了処理ではロックファイルを保持する。評価開始後に終了が要求された場合と、終了確定後に評価した場合をテストし、終了後の ID が復活しないことを確認する。

### 2. JSON 出力上限と終了コード

対象は `cmd/root.go`、`internal/envelope/envelope.go`、`internal/engine/engine.go`、`internal/evalrt/rt_capture.go`、`internal/evalrt/rt_envelope.go` と対応するテスト。

- [ ] 正常値、正常なメタ結果、コンパイルエラー、タイムアウトで、出力制限後の JSON と終了コードを検証する。小さすぎる上限、境界付近の上限、UTF-8 と JSON エスケープを含む出力、子プロセス側での `value.json` 省略も含める。
- [ ] 評価・メタコマンドの上限を JSON 本体のバイト数として定義する。提案は 0 で上限解除、有効な正の値は 256 以上、負数と 1〜255 は入力エラーとして終了コード 2。入力エラーは設定を適用する前に単一 JSON で返す。最小上限でも収まる診断形式をテストで固定する。
- [ ] 正常な結果を省略マーカー付きで返せる場合は `ok: true` と終了コード 0 を保つ。結果全体をエラーへ置き換える場合は 0 を返さない。元が評価エラー・タイムアウトの場合は、それぞれの種類と終了コードを保持する。
- [ ] 直列化不能とサイズ上限による JSON 省略を区別し、後者は `truncated` と `truncated_fields` に反映する。子プロセスの上限と `--max-output` の関係をガイドの出力契約に記載する。

### 3. ワークスペースの生成とモジュールパスの解決

対象は `internal/project/gowork.go`、`internal/project/project.go`、`internal/codegen/codegen.go` と対応するテスト、`internal/engine/engine_test.go`。

- [ ] 空白を含む絶対パスの兄弟モジュールを用意し、生成された `go.work` を Go が読み取れ、明示インポートで公開シンボルを評価できることを回帰テストにする。
- [ ] `golang.org/x/mod/modfile` のパス引用・整形処理を使って `use` を生成する。ファイル全体を同ディレクトリの一時ファイルから置き換え、同じプロジェクトの並行評価が途中の内容を読まないようにする。ユーザーの `go.work` がある構成でも既存の動作を確認する。
- [ ] シンボリックリンクを通るサブディレクトリから、モジュール本体のパッケージを auto-import できることを CLI テストにする。プロジェクト検出、goimports へ渡すファイルパス、ビルドの作業ディレクトリで同じ正規化済みパスを使う。

### 4. 入力ソース上の診断位置

対象は `internal/parse/parse.go`、`internal/codegen/codegen.go`、`internal/errmap/errmap.go`、`internal/evalrt/rt_main.go`、必要に応じて `internal/session/session.go` と対応するテスト。

- [ ] 先頭の import、空行・インデント、同一行にある末尾式、void 呼び出しの再試行、セッション履歴を含め、元の入力の行・列とパニックフレームを確認する。上記の例の未定義セレクターは 3 行目・7 列目になる。
- [ ] パース時点で、切り出した宣言・文・式の元入力内の開始位置を保持する。行マップ、コンパイル診断、パニック位置で同じ情報を使用する。セッション履歴に保存する場合は既存 JSON に座標がない場合の読み取りもテストする。

### 5. CLI バージョンと Go の対応条件

対象は `cmd/version.go`、`cmd/version_test.go`、`.github/workflows/test.yml`、採用する最低要件に応じて `go.mod`。

- [ ] インストールした module バージョンは `runtime/debug.ReadBuildInfo` の `Main.Version` を使う。タグ・疑似バージョンをそのまま表示し、バージョン情報のない開発ビルドには `(devel)` を使う。通常の JSON 応答と各ビルド情報の分岐を検証する。[runtime/debug.ReadBuildInfo](https://pkg.go.dev/runtime/debug#ReadBuildInfo)
- [ ] 最低 Go を決め、CI に同じ最低バージョンを明示して `GOTOOLCHAIN=local` でビルドと race test を実行する。macOS と Linux で評価が動くことを確認し、README の対応環境は検証結果に合わせる。
- [ ] 最低 Go でのインストールと、ビルド済み CLI から古い Go を呼ぶ評価を別々に検証する。リリース用のバージョン付きインストールでは、`replai version` の値が配布するタグ `v0.0.5` に一致することを確認する。

### 6. 公開ドキュメントを更新

対象は `README.md`、新規 `AI_USAGE.md`、`SPECIFICATIONS.md` と、同文書の節番号を参照するコードコメント。

- [ ] README に replai の概要、`go install github.com/ensoria/replai@latest` とバージョン固定の例、`GOBIN` または既定の `GOPATH/bin` への PATH 設定、Go 対応条件、`replai version`、Go モジュール内での `replai eval '1 + 2'`、AI ガイドへのリンクを置く。
- [ ] README のインストールと動作例の後に、下記の `Use replai with a coding agent` を追加する。AI ガイドの導入節から、再利用できる `SKILL.md` の全文とエージェント別の動作確認手順を参照できるようにする。
- [ ] AI ガイドに起点となる手順、CLI/メタコマンド一覧、フラグ既定値、コマンド別の JSON と終了コード、エラーからの復旧を記載する。通常の値と戻り値の `error`、stdout/stderr、セッションの履歴再実行と副作用、auto-import の初回の挙動、モジュールと internal パッケージの解決範囲に実行例を付ける。
- [ ] `--timeout` の評価実行と別枠のビルド時間、`--max-mem` の `GOMEMLIMIT`、`--restrict` の静的な直接インポート検査をガイドに記載する。ログとワークスペースの保存先、評価時の作業ディレクトリ、ローカルで信頼できるコードを扱う前提も記載する。
- [ ] `SPECIFICATIONS.md` の必要な記述を移管し、コード内の `spec §...` などの参照を自己完結した英語コメントに更新してから、旧文書を削除する。開発規約の参照先は `ai-instructions.md` を使う。

#### README の追加節 `Use replai with a coding agent`

1. **エージェントが実際に使うシェルで準備する。** その環境の `PATH` で `go version` と `replai version` が実行できることを確かめる。対象の Go モジュール内から `replai eval '1 + 2'` を実行し、`ok: true` と `value.json: 3` を確認する。ホスト型エージェントでは、実行環境のセットアップに Go と replai のインストールを含める。たとえば GitHub Copilot cloud agent ではリポジトリの `.github/workflows/copilot-setup-steps.yml` で依存ツールを準備できる。[GitHub Copilot の実行環境設定](https://docs.github.com/en/copilot/how-tos/copilot-on-github/customize-copilot/customize-cloud-agent/customize-the-agent-environment)
2. **継続して使わせるには、利用側のリポジトリに指示を書く。** エージェントが読み込む既存の指示ファイルに次の短い英文を追記する。初回だけ試す場合は同じ指示をチャットに貼り、エージェントにシェルから実行してもらう。

   ```markdown
   When you need to inspect a Go package API or verify a small example at runtime,
   use the shell to run replai from the relevant Go module directory.
   Use `replai eval ':funcs fmt'` to inspect an API and `replai eval '1 + 2'` as a smoke test.
   Use one-shot evaluation for an authorized check with side effects.
   If replai is unavailable, report that and use the project's usual Go tools.
   ```

3. **繰り返し使う手順には Agent Skill を選べる。** スニペットの入力・出力の読み方と、セッションを選ぶ条件をまとめた `SKILL.md` の例を AI ガイドに載せる。フロントマターの `name: replai` と `description` に、Go パッケージ API の調査や短い実行時確認で使うことを明記し、本文に shell コマンドと結果の判定方法を置く。指示ファイルは当該リポジトリでの継続的な利用方針に向き、Skill は関連タスク向けの手順を共有する場合に向く。自動選択はタスクと説明文の一致に依存するため、確実に使ってほしい場面ではプロンプトから明示的に指定する。[Codex の Skills](https://learn.chatgpt.com/docs/build-skills)・[Claude Code の Skills](https://code.claude.com/docs/en/skills)・[GitHub Copilot の Skills](https://docs.github.com/en/copilot/how-tos/copilot-on-github/customize-copilot/customize-cloud-agent/add-skills)

| エージェント | 利用側リポジトリの指示ファイル | リポジトリ内の Skill の配置例 |
| --- | --- | --- |
| Codex | `AGENTS.md`。対象ディレクトリの指示を読み込むには、そのディレクトリを作業場所として新しいセッションを開始する。[Codex の AGENTS.md](https://learn.chatgpt.com/docs/agent-configuration/agents-md) | `.agents/skills/replai/SKILL.md`。CLI・IDE では `$replai` で選択できる。[Codex の Skills](https://learn.chatgpt.com/docs/build-skills) |
| Claude Code | `CLAUDE.md`。共有の `AGENTS.md` を使用する構成では、`CLAUDE.md` に `@AGENTS.md` を書いて読み込ませる方法も使える。[Claude Code のプロジェクト指示](https://code.claude.com/docs/en/memory) | `.claude/skills/replai/SKILL.md`。`/replai` で起動できる。[Claude Code の Skills](https://code.claude.com/docs/en/skills) |
| GitHub Copilot | `.github/copilot-instructions.md`。サポート状況は利用するクライアントと機能に合わせて確認する。[GitHub Copilot の指示ファイル対応表](https://docs.github.com/en/copilot/reference/custom-instructions-support) | `.github/skills/replai/SKILL.md`。対応する機能で利用し、必要な場面ではプロンプトで Skill を指定する。[GitHub Copilot の Skills](https://docs.github.com/en/copilot/how-tos/copilot-on-github/customize-copilot/customize-cloud-agent/add-skills) |

README では実行環境、短い指示文、配置先、AI ガイドへのリンクをまとめる。AI ガイドでは、指示が読み込まれたか、Skill が見つかったか、シェルから CLI を実行できたかを順番に確認できるようにする。replai はエージェントが既存のシェル実行機能で呼び出す CLI として案内し、シェルの実行権限は各クライアントの設定に従う。

## 受け入れ確認

- [ ] `go build ./...`、`go test -race -count=1 ./...`、`go vet ./...` を実行する。並行 CLI テストは別プロセスで繰り返し、別入力の値との混線や削除済みセッションの復活が起きないことを確認する。
- [ ] Go の要件、インストール後のバージョン、対象プロジェクトで実際に使うツールチェーンをそれぞれ記録する。最小モジュールと兄弟モジュールの例をガイドのコマンドで確認する。
- [ ] README と AI ガイドのコマンド例を修正後のバイナリで実行し、`--help --json`、`:help`、期待する JSON フィールド・終了コードと照合する。相対リンクと旧文書への参照を確認する。
- [ ] エージェント設定は利用側を模した一時 Go プロジェクトで確認する。新規セッションで、指示ファイルの読み込み、Skill の発見・明示指定、実際のシェル呼び出しと返却 JSON を確認する。指示ファイルだけを置いた構成と Skill を置いた構成を個別に試す。ツール名を入れない Go の振る舞い確認でも試し、自動選択の有無はクライアントとバージョンを添えて記録する。
- [ ] キャッシュが温まった状態で代表的な一回評価を複数回計測し、ワークディレクトリの分離による起動時間の変化を確認する。
