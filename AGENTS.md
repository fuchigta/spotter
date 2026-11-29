# AGENTS.md

このリポジトリで作業するコーディングエージェント向けの指針です。個々の仕様は
[README.md](README.md) と [docs/](docs/README.md) が正です。用語は
[CONTEXT.md](CONTEXT.md) に揃えてください。

## 守るべき約束

spotter が利用者に約束していることは [docs/principles.md](docs/principles.md) に
まとめています。作業の前に必ず読んでください。

- 約束に反する変更（手元と CI で結果が変わりうる要素を持ち込む、警告レベルを足す、
  理由なしの免除を通す、利用者のフック設定を上書きする、など）は**独断で進めず、
  メンテナーに確認する**
- 合意の上で約束を変える場合は破壊的変更として扱い（`feat!:` / `BREAKING CHANGE`）、
  docs/principles.md も同じコミットで直す
- 新しい機能や検査を設計するときは、まず約束のどれに関わるかを確かめる。例えば新しい
  検査なら「後から直せば通るか」を決めてから起動粒度を選ぶ（[docs/granularity.md](docs/granularity.md)）

## 設計の考え方

以下は約束を実現するための現在の設計判断です。約束と違い、理由があれば変えて構いません
が、変えるときはその理由をコミットメッセージに残してください。

### 検査の構造

- 検査は `check.Runner`（`internal/check/check.go`）を実装し、違反を `[]Violation` で
  返す。`Violation` に重大度は持たせない
- 検査本体は git を直接呼ばない。staged と range の違いは `check.Source` が吸収し、
  検査は差分・ファイル一覧だけを見る。git とのやりとりは `internal/gitutil` に閉じる。
  比較の両端のファイルは `check.EndpointReader` 越しに読む
- 検査本体は OS のファイルシステムも直接開かない。worktree 粒度の検査は
  `check.Context.FS`（`fs.FS`）越しに作業ツリーを読む。テストでは `fstest.MapFS` や
  読み取りに失敗する `fs.FS` を渡す
- 抽出結果の説明（`config explain`）は `check.Explainer` で返し、`Run` と同じ抽出関数から
  作る。表示と判定がずれないようにするため
- 検査自体が実行できない（設定不正など）ことは `error`、検査の結果としての失敗は
  `[]Violation`。この 2 つを混ぜない
- 1 つの検査に責務を 1 つだけ持たせ、同じ問題を 2 回報告しない（例: subject が
  Conventional Commits でなければ `commit-intent` は黙り、`commit-subject` に任せる）
- 言語やプロジェクトに依存する知識は組み込み検査に入れず、`command` 型か
  ドキュメントのレシピに逃がす

### 設定

- 組み込み type は構造体で、`command` 型のオプションだけを `internal/schema`
  （simple / JSON Schema）で検証する
- 「未指定」と「false」を区別する（例: `exempt.enable` はポインタ）。解決順は
  システム既定 → `types.<type>.default` → `checks.<key>`
- `config lint` は静的な走査にとどめ、「一致しないことが正常」なフィールド
  （`unwanted-files.deny` など）は誤検知しないよう対象から外す

### 対応範囲と依存

- 直接依存は最小限にし、安易に増やさない。許可しているのは `github.com/spf13/cobra`・
  `gopkg.in/yaml.v3`・`github.com/bmatcuk/doublestar/v4`・`github.com/santhosh-tekuri/jsonschema/v6`、
  テストだけで使うプロパティベーステストの `pgregory.net/rapid` で、
  `go.mod` の直接依存と一致するかを `direct-deps-consistency` が突き合わせる
- 開発用のツール（lint など）は本体の `go.mod` に入れず、ツールごとの `tools/<ツール名>/go.mod` の
  `tool` ディレクティブでバージョンを固定して `bash scripts/tool.sh <ツール名>` で実行する。手元に
  入っているかで結果が変わらないよう、Go で書かれたツールに限る。1 つの go.mod にまとめると依存の
  解決がツール間で混ざってビルドできなくなるので、ツールごとに分ける
- 実機でしか検証できない分岐は増やさない。`spotter range` の自動検出を GitHub Actions と
  GitLab CI に絞っているのはこのため。それ以外の CI は利用者が範囲を組み立てる
- `update` は GitHub API を使わず、リリースのリダイレクトだけで最新版を解決する
  （レート制限を避けるため）

### エージェント向けの同梱スキル

- 同梱スキル（`skills/`）は場面ごとに役割を分ける（一覧は `spotter skills list`）
- 設置先の所有権は `SKILL.md` の frontmatter の `managed-by: spotter` で判定する
- 設定キーなどは、散文より `spotter checks --json` のような実装から機械生成された出力を
  信じるよう案内する
- 「生成して終わり」にせず、`spotter doctor` や `--range` での空振り実行で検証してから
  提示させる。履歴の書き換えやシークレットの扱いなど取り返しのつかない操作は、
  利用者の確認を挟ませる

## このリポジトリで作業するときの決まり

このリポジトリの [.spotter.yml](.spotter.yml) は spotter を自身に適用したものです
（`.githooks/commit-msg` と `.githooks/pre-push` は `go run ./cmd/spotter` で手元の
ソースを検査します。`pre-push` は push する前に CI と同じ range 検査を走らせます）。

### 検査が見ている決まり

以下は commit-msg フック・pre-push フックと CI の `spotter check` が止めるので、落ちたら指摘に従って直してください。
免除トレーラは、検査の意図に照らして免除が妥当な理由を書けるときだけ使います。

- コードを変えたら対応するドキュメントも同じコミットで直す（`doc-sync`。対応表は `pairs`）
- `internal/check/*/` の各 `.go` には `_test.go` を併設し、`feat:`/`fix:` はテストを伴う
  （`companion-files` / `commit-intent`）
- コミットは Conventional Commits で、件名・本文は日本語（`commit-subject` / `commit-lang`）。
  type は `allowed_types` と `cliff.toml` で揃え（`commit-types-consistency`）、`docs:` は
  ドキュメントだけを変える（`commit-intent`）
- issue 番号への参照（`#` と数字）を書かない（`check-issue-refs`）
- ドキュメントのパスとリンクは実在させる（`doc-paths` / `doc-links`）。`docs/` のページを
  増減したら目次も揃える（`docs-index-consistency`）
- 検査 type の一覧は README.md・docs/README.md・`skills/spotter-docs/SKILL.md` で揃える
  （`check-types-consistency`）。検査やスキルの個数はドキュメントに書かず、一覧は表や
  `spotter checks` / `spotter skills list` に任せる（`diff-content`）
- 1 コミットは小さく保つ（`diff-size`）
- 抑制コメント（`nolint`）やテストの skip・削除で検査を黙らせない（`diff-content`）
- `internal/check` のテストでは実 git や実ファイルを使わず、fake の `Source` や `fstest.MapFS` を
  渡す（`diff-content`）
- シークレットをコミットしない（`gitleaks`）。ワークフローは `actionlint` が、`scripts/*.sh` の
  シェルスクリプトの整形は `.editorconfig` に沿って `shfmt` が見る（直すときは
  `bash scripts/tool.sh shfmt -w scripts`）
- 外部から入れた `.claude/skills/` のスキルは `skills-lock.json` と一緒に変える（`doc-sync`）。
  spotter が設置する `spotter-*` のスキルは `.gitignore` で除外済み
- Go のコードは golangci-lint（`.golangci.yml`）の指摘 0 件を保つ。commit-msg フックではなく
  CI の `golangci-lint` ジョブが止める。手元では `bash scripts/tool.sh golangci-lint run ./...`
  で同じものを再現できる
- パッケージごとのカバレッジを `.testcoverage.yml` の基準値より下げない（CI の `coverage`
  ジョブ）。手元では `bash scripts/coverage.sh`（文の数え方が Go のバージョンで変わるため、
  go.mod の toolchain の版の Go で測る）。カバレッジが上がったら、同じコミットで基準値を今の値の整数部まで
  引き上げる
- 関数の認知的複雑度・循環的複雑度を `cccc.toml` の閾値より上げない（CI の `complexity` ジョブ）。
  手元では cccc v1.8.6 を入れてリポジトリのルートで `cccc .` を実行する（Go 製ではないため
  `tools/` では固定しない）
- `scripts/mutation.sh` の対象パッケージでは、変更した行のミュータントの生き残り（LIVED と
  NOT COVERED）を上限より増やさない（CI の `mutation` ワークフロー）。手元では
  `bash scripts/mutation.sh origin/main` で同じ差分実行を再現できる。超えたら上限を上げずに
  テストを足し、テストを足して生き残りが減ったら同じコミットで上限を引き下げる
- `.golangci.yml` と `.testcoverage.yml` を変えるコミットには、何をなぜ変えたかを
  `Quality-Gate-Config: skip <理由>` で書く（`quality-gate-config`）。基準を上げる変更も
  緩める変更と区別できないため、上げるときも書く
- `.spotter.yml` を緩める変更には `Config-Guard: skip[対象] <理由>` を書く
  （対象を絞らない `skip <理由>` は免除にならない。`config-guard`）
- `pre-push` フックは push の前に `scripts/verify.sh`（CI と同じ検査）を走らせる。手で
  確かめるときは `bash scripts/verify.sh`。出力を `tail` などで切るときは、画面に流れた
  内容ではなく終了コードで成否を判断する

### 検査では見きれない決まり

- push したら `gh run watch <run-id> --exit-status` で CI の全ジョブの成功を確かめる。
  失敗していたら、次の push やタグより先に直す
- タグを打つ前に、そのコミットの CI が成功していることを確かめる（リリースのワークフローも
  CI を通すが、失敗してから気づくより早い）
- テストはテーブル駆動で、決定論的に書く
- 新しい識別子には [CONTEXT.md](CONTEXT.md) の用語に対応する英語を使い、用語を新しく
  作ったら CONTEXT.md に括弧で識別子を添える。添えた識別子がコードで宣言されているかは
  `context-identifiers` が見る。`_Avoid_` のうち
  別の意味で使われない表記は `diff-content` が禁止語として止めるので、足したら `.spotter.yml` にも足す
- エラーは `fmt.Errorf("<パッケージ名など>: <文脈>: %w", err)` のように、どこで何が起きたかを
  前に付けて日本語でラップする。外部パッケージ（標準ライブラリ・`go.mod` の直接依存）が
  返すエラーをそのまま返している箇所は golangci-lint の wrapcheck が見つけるが、
  接頭辞の書式そのもの（パッケージ名を選ぶか・文言を日本語にするか）や、呼び出し側が
  さらに接頭辞を付けてまとめる内側のエラー・利用者にそのまま見せる文言をラップしなくてよい
  判断は検査では見きれない
- コメント（`.spotter.yml` を含む）には、今のコードや設定を読んでも分からない「なぜ」だけを
  書く。変更の経緯や作業中のやりとり（レビュー指摘・検討した代案）はコミットメッセージに
  残す。典型的な言い回しは `diff-content` が止めるが、言い回しを変えれば済むわけではない
- 公開した識別子でも、名前やシグネチャの言い換えにしかならない doc コメントは書かない。
  同じ説明はパッケージの doc・型や関数の doc・docs/ のどれか 1 か所に置き、ほかで繰り返さない。
  「まだ〜は無い」「今のところ」のように今の状態を前提にした書き方は、コードが変わると
  黙って古くなるので避ける（典型的な言い回しは `diff-content` が止める）
- 同梱スキルの動作確認は `go run ./cmd/spotter skills install <target> --dir <一時ディレクトリ>` で外に出すか、
  `go run ./cmd/spotter skills show <name>` で内容だけ見る
