# replai v0.0.5 実装計画

README から replai の用途、インストール方法、Go の対応条件、コーディングエージェントに使わせる設定を確認できるようにする。AI エージェント向けの操作仕様を独立したガイドにまとめ、評価結果の取り違え、セッション状態の不整合、ワークスペース、診断位置、出力の不具合を修正する。`eval` と `session eval` の入力方法をそろえる。

修正の優先度は、誤った成功結果、状態の不整合、診断・導入時の問題の順に置く。Go 1.26.4 をインストール時と評価時の最低要件とし、macOS と Linux を検証する。

## ドキュメント構成の確認

調査時点の [README.md](../../README.md) にはインストール手順と Go の対応条件がなかった。旧 `SPECIFICATIONS.md` は多くの内容が README と重複し、削除済みの `replai repl` や、直接インポートを検査する `--restrict` の範囲を超えた説明も残っていた。[ai-instructions.md](../../ai-instructions.md) はこのリポジトリの開発規約で、`AGENTS.md`、`CLAUDE.md`、`.github/copilot-instructions.md` が同ファイルを参照している。

| 項目 | v0.0.5 の配置 |
| --- | --- |
| 用途、Go プロジェクト内での実行、ローカルの信頼できるコードを評価する前提 | `README.md` |
| インストール、バージョン確認、Go の対応条件、最小の動作例 | `README.md` に英語で追加 |
| 利用側のプロジェクトでエージェントに replai を使わせる方法 | README に短い指示文と配置先を追加し、Skill の完成例と動作確認手順は `AI_USAGE.md` に置く |
| CLI・メタコマンド、入力形式、JSON スキーマと終了コード、表示・省略の規則 | 新規 `AI_USAGE.md` に英語で集約し、README から相対リンク |
| セッションの記録と再実行、型・API 調査、auto-import、ワークスペース、制限フラグ | `AI_USAGE.md` に現行実装と v0.0.5 の修正後の挙動を反映 |
| 出力の機械可読性と決定的な形式 | `AI_USAGE.md` にコマンド別の JSON 契約として記載。比較可能な項目はテストでも固定 |
| 起動時間の目標など、開発者向けの検証事項 | 当計画のリリース確認手順に移す。実測根拠が得られた値を公開文書に記載 |

導入は README、運用と出力契約は AI ガイドにまとめる。AI ガイドに仕様と実行例を併記し、同じ受け入れ確認で検証する。移管と参照整理が済んだ時点で `SPECIFICATIONS.md` を廃止する。

## 不具合と改善候補の調査

現行の作業ツリーを Go 1.26.4、macOS arm64 でビルドして調査した。既存の `go test -race -count=1 ./...` は成功。下記の CLI 確認は別の一時モジュールで行った。

| 優先度 | 再現またはコードで確認した事象と原因 | 対応 |
| --- | --- | --- |
| 高 | 同じモジュールで異なる整数式を 8 件同時に評価すると、6 件が別入力の値を終了コード 0 で返し、1 件が生成ディレクトリの削除に失敗した。生成ソースと実行バイナリがプロジェクト単位で共用される。 | タスク 1 |
| 高 | セッション評価中に `session end` が成功した後、完了した評価が状態を再保存し、`session vars` が削除済みの ID を読み出せた。削除処理が評価と同じロックを取らない。 | タスク 1 |
| 高 | `eval --max-output 16 '1 + 2'` は 184 バイトの stdout、`ok: false`、終了コード 0。サイズ不足の `:help` も `ok: false` と終了コード 0 が同居した。出力整形が評価の終了コードと別に失敗へ置き換わる。 | タスク 2 |
| 高 | `session eval --max-output 16` で変数を定義すると、応答が `ok: false` でも `session vars` に変数が残る。ストアには、状態を保存してから履歴追記に失敗すると、状態だけ進んでエラーを返す経路もある。 | タスク 1、2 |
| 中 | `--max-output 500000` で 270,000 文字を返すと、直列化可能な `value.json` が省略され、`truncated: false` だった。子プロセスの 262,144 バイト上限による省略が親に伝わらない。 | タスク 2 |
| 中 | 空白を含むディレクトリに置いた兄弟モジュールを明示インポートすると、生成した `go.work` の `use` が構文エラーになった。パスを引用せずに書き出している。空白のないパスでは同じインポートが成功した。 | タスク 3 |
| 中 | macOS の `/tmp` 経由でモジュールのサブディレクトリに入り、`widget.New("demo")` を評価すると `undefined: widget`。同じ場所へ `/private/tmp` 経由で入るか、`/tmp` 経由でモジュール直下から実行すると成功した。モジュールルートへの移動時に、goimports の作業ディレクトリと生成ファイルのパスでシンボリックリンクの表現が異なる。 | タスク 3 |
| 中 | 生成済みワークスペースが `GOWORK=off`、明示した `GOWORK`、親ディレクトリの `go.work` より優先される。`go.work` だけがあるルートでは `eval '1+2'` が成功し、`:type 1+2` が失敗した。 | タスク 3 |
| 中 | 1 行目に `import "fmt"`、3 行目に空白 2 個で始まる `fmt.NotAFunction()` を渡すと、診断位置が 1 行目・5 列目になる。import 除去と前後の空白除去後の座標で行マップを作っている。 | タスク 4 |
| 中 | 空白を含むプロジェクトパスでは、recover した panic の `error.stack` からユーザーコードのフレームが欠落する。スタックのパスを最初の空白で分割している。 | タスク 4 |
| 中 | タグ `v0.0.4` のソースにも `0.1.0` がハードコードされ、現行 CLI も `version` で同値を返す。作業ツリーの最低 Go は 1.26.4 で、CI の指定は 1.25。Go 1.25.0 を `GOTOOLCHAIN=local` で選ぶと、現行ツリーはビルド開始時に拒否される。 | タスク 5 |
| 中 | 一回評価とセッション評価でファイル指定の可否が異なる。一回評価ではファイルとコード引数を併用するとファイルが優先される。 | タスク 6 |
| 中 | `--restrict` の直接インポート検査が表示用のインポートマップを参照するため、インポートの表記によって検査対象が変わる。 | タスク 7 |

### 別途設計する機能

| 機能 | 設計事項 |
| --- | --- |
| 生成ワークスペースがない状態から兄弟モジュールを auto-import する | 初回にパッケージ名から探索する範囲と、候補が複数ある場合の扱いを設計する。v0.0.5 のガイドでは明示インポートを起点にする。 |
| セッション履歴の部分取得 | 最大件数、並行追記時の読み取り境界、残りの履歴の取得方法を一緒に設計する。v0.0.5 の `session log` は確定済み履歴全体を単一 JSON で返す。 |

## Go の対応条件

- **インストールと評価の最低要件は Go 1.26.4。** インストールに使う Go と、実行時に replai が `PATH` から呼ぶ Go をそれぞれ確認する。評価時は対象の `go.mod`、有効な `go.work`、依存モジュールがより新しい Go を要求する場合がある。最低要件の検証では `GOTOOLCHAIN=local` を使い、自動切り替えによる成功は別に記録する。[Go Toolchains](https://go.dev/doc/toolchain)
- **旧版での調査結果。** 一時コピーで `go` 行を 1.25.0 にすると、macOS arm64 の物理パス上で Go 1.25.0 のビルドと `go test -count=1 ./...` が成功した。Go 1.26.4 でビルドした CLI から Go 1.24.2 を呼んだ場合は、式評価と `:type` の成功を確認した。これらは旧版での限定的な調査結果として扱う。

## 実装タスク

タスク 1 で評価とセッション保存の境界を確定し、タスク 2〜4 で最終応答、ワークスペース、診断を更新する。公開ドキュメントはタスク 1〜7 の動作確認後に仕上げる。

回帰ケースは Ginkgo を使い、対象ソースに対応するテストファイルに置く。パッケージごとの `*_suite_test.go` は 1 つにする。この計画で修正を決めたケースは、修正前に期待値との差を確認し、修正後に有効なテストとして通す。新たに見つかった採否未決の不具合をテストとして残す場合は、正しい期待値で Skip にし、`FIXME: consider fixing the implementation` を添える。

### 1. 評価の分離とセッションの整合性

対象は `internal/project/project.go`、`internal/codegen/codegen.go`、`internal/engine/engine.go`、`internal/meta/typecheck.go`、`internal/session/store.go`、`cmd/session.go` と対応するテスト。

- [x] 同じモジュールに対する独立した CLI プロセスで、一回評価、別々のセッション、`:type` を並行実行する。各呼び出しが自分の値または型を返すこと、同じセッションの評価は既存どおり直列になることを検証する。
- [x] `eval`、`session eval`、`:type` のうち生成コードを使うリクエストごとに、`.replai/run/` 配下の一時ディレクトリへ生成ソースと実行バイナリを置く。void 呼び出しとワークスペース切り替えの再試行は同じリクエストに属する。完了・失敗後に自身のディレクトリを削除し、Go のビルドキャッシュを使う。
- [x] 同じセッションの評価・終了・`vars`・`log` を同じロックで順序付ける。ロック取得後に状態の存在を確認する。終了時は状態と履歴を削除し、待機中の操作が同じロックを取得できるようロックファイルを保持する。状態の削除で終了を確定し、その後の履歴削除に失敗した場合は、終了済みであることと残存ファイルを診断に含める。CLI テストはスニペットの開始通知を待って終了を要求し、評価完了後に終了が確定すること、その ID での `eval`・`vars`・`log` が終了コード 2 になることを検証する。
- [x] セッション状態の保存ファイルに JSONL 履歴の確定済みバイト位置を記録する。ロックの下で未確定の末尾を除去し、今回の応答を追記・同期してから、一時ファイルに同期した状態と新しい位置をリネームで確定する。読み取りは確定位置までとする。新規セッションの初期位置は 0 とする。位置がない既存セッションでは、既存の JSONL を検証し、初回の追記より前に従来の状態と履歴の末尾位置を確定する。破損した履歴は診断で通知する。
- [x] 評価・メタコマンドの成功時は、状態の変更と履歴に記録した応答を一緒に確定する。評価の失敗も履歴に記録し、再実行対象の状態は評価前の内容を保つ。追記失敗と、追記後から状態置き換え前までのプロセス中断を新規・既存セッションで検証する。別プロセスから前回の確定済み状態・履歴が読めること、後続の評価が未確定の末尾を除去して記録できることを確認する。

### 2. JSON 出力上限と終了コード

対象は `cmd/root.go`、`cmd/eval.go`、`cmd/session.go`、`internal/envelope/envelope.go`、`internal/engine/engine.go`、`internal/evalrt/rt_capture.go`、`internal/evalrt/rt_envelope.go` と対応するテスト。タスク 1 のセッション確定処理と組み合わせて検証する。

- [x] `--max-output` は `eval`、`session eval`、`session vars` の応答に適用する。前二者に渡すメタコマンドも対象に含める。既定値は 16,384 バイト、上限は末尾改行を除く JSON 本体のバイト数とする。`0` は親の上限を解除し、正の値は 256 以上を許可する。負数と 1〜255 は入力読取・評価・セッション変更より前に終了コード 2 と単一 JSON で拒否する。他のコマンドに指定した場合は未知のフラグとして扱う。CLI ヘルプは通常どおり完全な JSON を返す。
- [x] 評価・メタコマンドの成否と終了コードは出力の省略後も保持する。省略後も通常のスキーマに収まる場合はその形式を使う。応答全体を縮約する場合は `ok`、`truncated: true`、`truncated_fields` を返し、通常の評価応答は `envelope`、メタ応答は `meta` で省略を示す。失敗時はもとの `error.kind` と短い `error.message` も返す。最小上限で成功、コンパイルエラー、panic、使用エラー、タイムアウトの応答を固定する。
- [x] 子の 262,144 バイト上限を超えた JSON 値の省略を親に伝え、`truncated` と `truncated_fields` に反映する。単一の値は `value.json`、複数値は `values[].json` で示す。直列化不能の場合も `json` フィールドを省略するが、サイズ切り詰めとしては数えない。子の上限は `--max-output=0` でも適用する。
- [x] CLI では 255、256、出力サイズと等しい値、その 1 バイト下、`0`、負数を試す。UTF-8 の文字境界、JSON エスケープ後のバイト数、上限超過時の省略項目、短縮後のエラー種別を確認する。セッションでは無効な上限が状態・履歴を変更せず、省略された成功応答は変数とともに確定し、ログには CLI が返した JSON が残ることを検証する。

### 3. ワークスペースの生成とモジュールパスの解決

対象は `internal/project/gowork.go`、`internal/project/project.go`、`internal/codegen/codegen.go`、`internal/engine/engine.go`、`internal/meta/inspect.go`、`internal/suggest/suggest.go` と対応するテスト。`go.mod` では既存の `golang.org/x/mod` を直接依存にする。

- [x] 対象モジュール内から `eval` とプロジェクトを使うセッションコマンドを実行する。最も近い `go.mod` のディレクトリを、生成ソース・セッション保存・評価実行の基準にする。`go.work` だけがあるルートでは、対象メンバーのディレクトリへ移動するよう JSON で案内し、終了コード 2 を返す。メンバーのルートとサブディレクトリの両方で評価と `:type` を検証する。
- [x] ワークスペースの優先順位は、明示した `GOWORK` または `off`、対象モジュールのディレクトリから親方向に Go が検出する `go.work`、replai の生成ワークスペースとする。選択したワークスペースは goimports、ビルド、メタコマンド、提案生成で共有する。明示した設定や既存 `go.work` がある場合は、生成済みファイルがあってもそちらを優先し、設定に起因するエラーも表示する。
- [x] 自動生成が許される構成では、明示した兄弟モジュールのインポートを解決できなかったときに、`golang.org/x/mod/modfile` で `use` を引用・整形して生成し、再試行する。生成ファイル全体を同ディレクトリの一時ファイルから置き換える。旧版の不正な生成ファイルは候補から外し、次の明示インポートで再生成する。空白を含むパスで明示インポートが通ること、同じプロジェクトの並行 CLI が途中の内容を読まないこと、`GOWORK=off`、明示パス、親の `go.work` のいずれでも生成済みファイルを選ばないことを検証する。
- [x] シンボリックリンクを通るサブディレクトリから、モジュール本体のパッケージを auto-import できることを CLI テストにする。プロジェクト検出、goimports へ渡すファイルパス、ビルドの作業ディレクトリで同じ正規化済みパスを使う。

### 4. 入力ソース上の診断位置

対象は `internal/parse/parse.go`、`internal/codegen/codegen.go`、`internal/engine/engine.go`、`internal/meta/typecheck.go`、`internal/errmap/errmap.go`、`internal/evalrt/rt_main.go`、`internal/session/session.go` と対応するテスト。

- [x] 構文診断とコンパイル診断で元入力の位置を特定できる場合は、`error.position` に 1 始まりの行とバイト単位の列を返す。`:type` では `:type` を含む入力全体を基準とする。セッションの過去エントリを指す場合は、診断に 0 始まりのエントリ番号とその元入力上の位置を示す。panic のスタックは行を示す。
- [x] パース時点で、切り出した宣言・文・式の元入力内の開始位置を保持し、生成ソースの対応表と診断で共有する。void 呼び出しの再試行は元入力の位置を引き継ぐ。既存セッションの座標未記録エントリは保存されたソース上の位置を使う。
- [x] 先頭の import、空行・インデント、タブとマルチバイト文字、同一行にある末尾式、void 呼び出しの再試行、セッションの過去エントリをテストする。上記の未定義セレクターは 3 行目・7 列目とする。空白を含むパスで、recover した panic と別 goroutine の未回復 panic のフレームが元入力の行を示すことも確認する。

### 5. CLI バージョンと Go の対応条件

対象は `cmd/version.go`、`cmd/version_test.go`、`.github/workflows/test.yml`、`internal/evalrt` の標準入出力処理と対応するテスト。

- [x] `replai version` は `runtime/debug.ReadBuildInfo` の `Main.Version` をそのまま JSON で返す。リリースタグ、疑似バージョン、`+dirty` を含む値、`(devel)`、空文字列とビルド情報なしをテストする。後二者は `(devel)` とする。[runtime/debug.ReadBuildInfo](https://pkg.go.dev/runtime/debug#ReadBuildInfo)・[Go 1.24 のビルド情報](https://go.dev/doc/go1.24)
- [x] macOS と Linux の CI で Go 1.26.4 と `GOTOOLCHAIN=local` を指定する。`go version` を記録し、`go build ./...`、`go test -race -count=1 ./...`、`go vet ./...`、CLI の評価・インポート・セッション・メタコマンドを検証する。
- [x] タグ公開前は一時 `GOBIN` に `go install .` でインストールし、`go version -m` の module バージョンと `replai version` の JSON が一致することを確認する。評価時は Go 1.26.4 が `PATH` から選ばれることを別に確認する。タグ公開後のインストール確認はリリース確認手順に従う。

- [x] Linux arm64 を v0.0.5 の対応対象に含める。標準入出力の切り替えを Linux とその他の OS で分け、生成ランナーには対象 OS の実装を渡す。CI に `ubuntu-24.04-arm` を追加する。標準出力・標準エラーに再実行時の出力が混ざらないことと、panic の診断を検証する。

### 6. CLI の入力方法

対象は `cmd/eval.go`、`cmd/session.go`、`cmd/helpjson_test.go` と対応するテスト。

- [x] `eval [code]` と `session eval <id> [code]` は、位置引数のコード、位置引数 `-` での標準入力、`-f FILE` または `--file FILE` のいずれか一つを受け付ける。各コマンドで独立したフラグを持ち、入力元の解決処理を共有する。
- [x] ファイル・標準入力・コード引数それぞれで同じ複数行の入力を評価できることを確認する。入力元の未指定、複数指定、空のファイル名、読み取れないファイルは終了コード 2 と単一 JSON を返す。両コマンドの JSON ヘルプで `--file` と短縮形 `-f` を発見できることを検証する。

### 7. 直接インポート検査

対象は `internal/engine/engine.go`、`internal/codegen/codegen.go` と対応するテスト。

- [x] `--restrict` の確認は、エンジンが生成コードで直接使うインポートパスを対象にする。明示・自動・セッション継承のインポートについて、通常名、別名、ブランク、ドットでのインポート表記でも同じパスの規則が適用されることを検証する。ブロック対象が複数ある場合は、インポートパスを辞書順で比較して先頭のパスを診断に出す。

### 8. 公開ドキュメントを更新

対象は `README.md`、新規 `AI_USAGE.md`、`SPECIFICATIONS.md` と、同文書の節番号を参照するコードコメント。

- [x] README に replai の概要、`go install github.com/ensoria/replai@latest` とバージョン固定の例、`GOBIN` または既定の `GOPATH/bin` への PATH 設定、Go 対応条件、`replai version`、Go モジュール内での `replai eval '1 + 2'`、AI ガイドへのリンクを置く。
- [x] README のインストールと動作例の後に、下記の `Use replai with a coding agent` を追加する。AI ガイドの導入節から、再利用できる `SKILL.md` の全文とエージェント別の動作確認手順を参照できるようにする。
- [x] AI ガイドに起点となる手順、CLI/メタコマンド一覧、フラグ既定値、コマンド別の JSON と終了コード、エラーからの復旧を記載する。JSON の対象を `eval`、`session start|eval|vars|log|end`、`version`、CLI ヘルプとエラーとし、シェルの `completion` は生成スクリプトの出力として記載する。時刻・評価時間などは実行ごとに変わる値として扱う。
- [x] 入力元の選び方、通常の値と戻り値の `error`、stdout/stderr、サイズによる省略を説明する。セッションでは過去入力の再実行とその副作用、状態と履歴の確定、`session log` が戻す内容と保存先を記載する。ワークスペースの優先順位、兄弟モジュールの初回の明示インポート、モジュールと internal パッケージの解決範囲に実行例を付ける。セッション保存に失敗した場合でも、実行済みスニペットの外部副作用は発生し得ることを説明する。
- [x] `--timeout` の評価実行と別枠のビルド時間、`--max-mem` の `GOMEMLIMIT`、`--restrict` の静的な直接インポート検査をガイドに記載する。ワークスペースの保存先、評価時の作業ディレクトリ、ローカルで信頼できるコードを扱う前提も記載する。
- [x] `SPECIFICATIONS.md` の必要な記述を移管し、コード内の `spec §...` などの参照を自己完結した英語コメントに更新してから、旧文書を削除する。開発規約の参照先は `ai-instructions.md` を使う。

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

#### Phase 8 の確認結果

- macOS arm64 で Go 1.26.4 と `GOTOOLCHAIN=local` を使い、ローカルインストールしたバイナリのビルド情報と `replai version` が一致することを確認した。最小モジュールと兄弟モジュールで実行例を動かし、JSON の値、終了コード、相対リンクを照合した。
- Codex CLI 0.171.0-alpha.13.2 では、プロジェクト指示を読み込み、`$replai` の明示指定で `value.json: 3` を確認した。ツール名を指定せず `fmt.Sprint` のシグネチャを尋ねると、Skill を選択して `:funcs fmt` を実行した。追加で試した `:type fmt.Sprint` はエージェント側の Go ビルドキャッシュで失敗し、同じモジュールの検証用シェルでは成功した。
- Claude Code 2.1.331 では、プロジェクト指示と `/replai` の明示指定から実行した評価の JSON に `value.json: 3` を確認した。ツール名を指定せず `fmt.Sprint` のシグネチャを尋ねた場合は、replai を選んだが、許可対象外の事前確認コマンドで止まった。
- GitHub Copilot の実セッションは、この環境に CLI がなく、GitHub Actions 上でも未実施。配置と確認手順は GitHub の公式資料と照合した。

### 9. リリース文書を作成

対象は新規 `CHANGELOG.md` と GitHub Release notes の文案。実装とタグ公開前の受け入れ確認を終えてから、確定した変更を記載する。

- [x] リポジトリのルートに `CHANGELOG.md` を作成し、v0.0.4 から v0.0.5 までの変更を利用者向けにまとめる。Go の最低要件や CLI の使い方・出力に関わる変更が分かるようにする。
- [x] GitHub Release に貼り付けられる v0.0.5 の Markdown 文案を用意する。主な変更、必要な Go バージョン、バージョンを固定したインストール方法と動作確認手順を含め、最終報告またはこの計画書に記載する。

#### GitHub Release notes 文案

リリースタイトルは `replai v0.0.5`。

````markdown
## Highlights

- Use a code argument, stdin with `-`, or `--file` and `-f` with both `eval` and `session eval`.
- Concurrent CLI evaluations use separate build directories. Session replay state and history are committed together. Waiting evaluations fail for a session ID after it has ended.
- Diagnostics point to the original Go snippet, including `:type` and session replay failures. JSON size limits report truncation while preserving the evaluation outcome and exit code.
- replai respects the active Go workspace and can resolve an adjacent module after its first explicit import. `--restrict` checks the direct import paths in generated code.
- Linux arm64 is supported. The [AI usage guide](https://github.com/ensoria/replai/blob/v0.0.5/AI_USAGE.md) includes coding-agent setup and a reusable Skill.

Each evaluation uses a fresh build directory. Repeating the same input can rebuild the generated runner. Go can still reuse cached dependencies.

## Install and verify

Use **Go 1.26.4 or newer** to install replai and evaluate snippets. The Go project you evaluate may require a newer toolchain.

```sh
go install github.com/ensoria/replai@v0.0.5
replai version
```

Check that `replai version` reports `v0.0.5`. From the Go module you want to inspect, run the smoke test below. It should exit with code 0 and report `ok: true` and `value.json: 3`.

```sh
replai eval '1 + 2'
```

[Full changelog](https://github.com/ensoria/replai/compare/v0.0.4...v0.0.5)
````

## 受け入れ確認

- [x] macOS と Linux で Go 1.26.4 を固定し、`go build ./...`、`go test -race -count=1 ./...`、`go vet ./...` を実行する。並行 CLI テストは別プロセスで繰り返し、値や型の混線、終了済みセッションの復活、状態と履歴の片方だけの確定が起きないことを確認する。
- [x] タグ公開前にインストール用と評価用の Go、`GOOS/GOARCH`、ローカルインストール後のバージョンを記録する。最小モジュールと兄弟モジュールに対する README と AI ガイドの CLI 例を自動実行し、`--help --json`、`:help`、期待する JSON フィールド・終了コードと照合する。相対リンクと旧文書への参照を確認する。
- [x] 利用可能なエージェントでは、一時 Go プロジェクトと新規セッションで、指示ファイルの読み込み、Skill の明示指定、シェル呼び出しと返却 JSON を確認して記録する。ツール名を含まないプロンプトでの自動選択は、クライアント名・バージョンとともに観測結果として記録する。GitHub Actions を使う Copilot cloud agent で試す場合は、検証用リポジトリのデフォルトブランチにセットアップ設定を置く。リリースの判定には CLI とガイド例の自動検証を使う。
- [x] 同じ環境・入力でキャッシュを温め、修正前後の一回評価を複数回計測する。中央値を記録し、生成ソースに埋め込まれる一時ディレクトリのパスが同一入力のビルドキャッシュに与える影響を確かめる。公開文書の性能の説明は実測に合わせる。
- [ ] タグ公開後は Go 1.26.4 の一時 `GOBIN` に `go install github.com/ensoria/replai@v0.0.5` でインストールし、`replai version` が `v0.0.5` を返すことを確認する。対象の Go モジュール内で `replai eval '1 + 2'` も実行し、`ok: true`、値 `3`、終了コード 0 を確認する。

### タグ公開前の確認結果

- Go 1.26.4 と `GOTOOLCHAIN=local` を使い、macOS arm64 と Docker 上の Linux arm64・amd64 でビルド、全 race テスト、`go vet` が通過した。各環境で並行 CLI テストは別プロセスで計 3 回以上成功した。macOS ではログ追記失敗と状態確定前のプロセス中断のテストも別プロセスで 3 回確認した。
- 一時 `GOBIN` への `go install .` 後、macOS arm64 の作業ツリーでは `replai version` とビルド情報が `v0.0.5-0.20261208053559-00e0ce8613b0` で一致した。Linux arm64・amd64 のソースコピーでは両方とも `(devel)` だった。評価ランナーが各環境で Go 1.26.4 でビルドされることを `runtime.Version()` で確認した。
- 最小モジュールと兄弟モジュールで README・AI ガイドのコマンドを実行し、期待する JSON と終了コードを照合した。CLI ヘルプ、メタコマンド、出力上限、相対リンク、旧仕様書への公開文書とコードからの参照削除も確認した。エージェントごとの観測結果は [Phase 8 の確認結果](#phase-8-の確認結果) に記録済み。
- macOS arm64、Go 1.26.4、同一の最小モジュールで `replai eval '1 + 2'` を測定した。各バージョンで 4 回のウォームアップ後、実行順を交互にして計測した 20 回ずつの中央値は、v0.0.4 が 129.1 ms、v0.0.5 候補が 510.9 ms。測定範囲はそれぞれ 104.2〜135.6 ms、498.3〜529.8 ms だった。
- `GODEBUG=gocachehash=1` で同じ入力の連続 2 回を確認した。v0.0.4 では生成ソースに埋め込まれたパスと生成パッケージのビルドキーが一致した。候補版では一時パスと `main.go` のハッシュが変わり、生成パッケージのビルドキーも変わった。埋め込みパスをそろえると 2 回の `main.go` は一致し、標準ライブラリの `fmt` のビルドキーは両バージョンで再実行時も一致した。
