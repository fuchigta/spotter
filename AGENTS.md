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

約束を実現するための現在の設計判断です。理由があれば変えて構いませんが、変えるときは
その理由をコミットメッセージに残してください。

- 検査（`check.Runner`）は git も OS のファイルシステムも直接触らない。差分やファイル一覧は
  `check.Source`、作業ツリーは `check.Context.FS` 越しに受け取り、git とのやりとりは
  `internal/gitutil` に閉じる。staged と range の違いを検査に持ち込まず、テストで fake を渡せるようにするため
- 抽出結果の説明（`config explain`）は `Run` と同じ抽出関数から作る。表示と判定がずれないようにするため
- 検査自体が実行できない（設定不正など）ことは `error`、検査の結果としての失敗は
  `[]Violation`。この 2 つを混ぜず、`Violation` に重大度は持たせない
- 1 つの検査に責務を 1 つだけ持たせ、同じ問題を 2 回報告しない（例: subject が
  Conventional Commits でなければ `commit-intent` は黙り、`commit-subject` に任せる）
- 言語やプロジェクトに依存する知識は組み込み検査の既定値に入れず、利用者が
  明示的に選ぶプリセットか、`command` 型かドキュメントのレシピに逃がす
- 設定は「未指定」と「false」を区別する（例: `exempt.enable` はポインタ）。解決順は
  システム既定 → `types.<type>.default` → `checks.<key>`
- `config lint` は静的な走査にとどめ、「一致しないことが正常」なフィールド
  （`unwanted-files.deny` など）は誤検知しないよう対象から外す
- 直接依存は最小限にし、安易に増やさない。許可しているのは `github.com/spf13/cobra`・
  `gopkg.in/yaml.v3`・`github.com/bmatcuk/doublestar/v4`・`github.com/santhosh-tekuri/jsonschema/v6`、
  テストだけで使うプロパティベーステストの `pgregory.net/rapid` で、
  `go.mod` の直接依存と一致するかを `direct-deps-consistency` が突き合わせる
- 開発用のツール（lint など）は本体の `go.mod` に入れず、`tools/<ツール名>/go.mod` の `tool` ディレクティブで
  固定して `bash scripts/tool.sh <ツール名>` で実行する。手元に入っているかで結果が変わらないよう Go 製に限り、
  1 つの go.mod にまとめると依存の解決がツール間で混ざってビルドできなくなるのでツールごとに分ける
- 実機でしか検証できない分岐は増やさない。`spotter range` の自動検出を GitHub Actions と
  GitLab CI に絞っているのはこのため。それ以外の CI は利用者が範囲を組み立てる
- `update` は GitHub API を使わず、リリースのリダイレクトだけで最新版を解決する
  （レート制限を避けるため）
- 同梱スキル（`skills/`）は場面ごとに役割を分け、設置先の所有権は `SKILL.md` の frontmatter の
  `managed-by: spotter` で判定する。設定キーなどは散文より `spotter checks --json` のような
  機械生成の出力を信じるよう案内し、`spotter doctor` や `--range` での空振り実行で検証してから
  提示させる。履歴の書き換えやシークレットの扱いなど取り返しのつかない操作は、利用者の確認を挟ませる

## 検査とコマンド

[.spotter.yml](.spotter.yml) は spotter を自身に適用したもので、各検査の対象と理由はそこにあります。
`.githooks/` のフックと CI（`.github/workflows/`）が `go run ./cmd/spotter` で手元のソースを検査するので、
落ちたら指摘に従って直してください。よく当たるのは、コミットの件名・本文を日本語の Conventional Commits に
する、issue 番号（`#` と数字）を書かない、コードと対応するドキュメントを同じコミットで直す、の 3 つです。
免除トレーラは、検査の意図に照らして免除が妥当な理由を書けるときだけ使います。

手元で再現するコマンド（閾値・上限の現在値は各設定ファイルが正）:

- `bash scripts/verify.sh`: gofmt・go mod tidy・vet・build・test・golangci-lint・カバレッジ・複雑度・重複を
  まとめて走らせる（pre-push フックも実行する）。出力を `tail` などで切るときは終了コードで成否を判断する。
  race とミューテーションは含まないので、下の個別コマンドで確かめる。複雑度には PATH 上の cccc v1.8.6、
  重複には Node.js（npx）が要る
- 変更に関わるテストだけ: `bash scripts/test-changed.sh`（origin/main から分かれた後の変更と、その逆依存のパッケージ。
  未コミットの変更だけなら `HEAD` を渡し、対象の確認だけなら `--list` を付ける）。編集の合間の確認用で、
  push する前の全件確認は `scripts/verify.sh` で行う
- golangci-lint（`.golangci.yml`）: `bash scripts/tool.sh golangci-lint run ./...`
- カバレッジ（`.testcoverage.yml`）: `bash scripts/coverage.sh`（文の数え方が Go の版で変わるため、go.mod の toolchain の版で測る）
- 複雑度（`cccc.toml`）: `bash scripts/complexity.sh`（cccc は Go 製ではないため `tools/` では固定せず、
  PATH 上の cccc の版が CI と違えば測らずに失敗する）
- 重複（`.jscpd.json`）: `bash scripts/jscpd.sh`（jscpd を直接走らせるなら `--ignore` は設定の `ignore` を置き換えるので渡さない）
- ミューテーション（`scripts/mutation.sh` の対象パッケージ）: `bash scripts/mutation.sh origin/main`
- シェルスクリプトの整形: `bash scripts/tool.sh shfmt -w scripts`

基準の動かし方:

- カバレッジが上がったら、同じコミットで `.testcoverage.yml` の基準値を今の値の整数部まで引き上げる。
  実測の整数部が基準値を上回るパッケージと基準値の無いパッケージは `scripts/coverage.sh` が落とす
- ミューテーションの生き残りが上限を超えたら上限を上げずにテストを足し、生き残りが減ったら
  同じコミットで上限を引き下げる。引き下げ忘れは `bash scripts/mutation.sh --all` が落とすが、
  CI は差分実行だけなので、対象のテストを足したら `--all` で測り直す
- 重複率が下がったら `.jscpd.json` の threshold も引き下げる。threshold が実測より 0.7 ポイントを
  超えて上にあると `scripts/jscpd.sh` が落とす
- `.golangci.yml` と `.testcoverage.yml` を変えるコミットには `Quality-Gate-Config: skip <理由>` で
  何をなぜ変えたかを書く。基準を上げる変更も緩める変更と区別できないため、上げるときも書く
- `.spotter.yml` を緩める変更には `Config-Guard: skip[対象] <理由>` を書く（対象を絞らない
  `skip <理由>` は免除にならない）
- `vulncheck.yml` は脆弱性データベースの更新で結果が変わるため、push や PR の合否には使わない

## 検査では見きれない決まり

- push したら `gh run watch <run-id> --exit-status` で CI の全ジョブの成功を確かめる。
  失敗していたら、次の push やタグより先に直す。リリースのタグ（`v*`）の push は、指すコミットで
  CI・jscpd・mutation が成功していなければ pre-push フック（`scripts/check-tag-ci.sh`）が止める
- テストはテーブル駆動で、決定論的に書く
- 新しい識別子には [CONTEXT.md](CONTEXT.md) の用語に対応する英語を使い、用語を新しく
  作ったら CONTEXT.md に括弧で識別子を添える。添えた識別子がコードで宣言されているかは
  `context-identifiers` が見る。`_Avoid_` のうち別の意味で使われない表記は `diff-content` が
  禁止語として止めるので、足したら `.spotter.yml` にも足す
- エラーは `fmt.Errorf("<パッケージ名など>: <文脈>: %w", err)` のように、どこで何が起きたかを
  前に付けて日本語でラップする。外部パッケージ（標準ライブラリ・`go.mod` の直接依存）が
  返すエラーをそのまま返している箇所は golangci-lint の wrapcheck が見つけるが、
  接頭辞の書式そのもの（パッケージ名を選ぶか・文言を日本語にするか）や、呼び出し側が
  さらに接頭辞を付けてまとめる内側のエラー・利用者にそのまま見せる文言をラップしなくてよい判断は検査では見きれない
- コメント（`.spotter.yml` を含む）には、今のコードや設定を読んでも分からない「なぜ」だけを
  書く。変更の経緯や作業中のやりとり（レビュー指摘・検討した代案）はコミットメッセージに
  残す。典型的な言い回しは `diff-content` が止めるが、言い回しを変えれば済むわけではない
- 公開した識別子でも、名前やシグネチャの言い換えにしかならない doc コメントは書かない。
  同じ説明はパッケージの doc・型や関数の doc・docs/ のどれか 1 か所に置き、ほかで繰り返さない。
  「まだ〜は無い」「今のところ」のように今の状態を前提にした書き方は、コードが変わると
  黙って古くなるので避ける
- 同梱スキルの動作確認は `go run ./cmd/spotter skills install <target> --dir <一時ディレクトリ>` で外に出すか、
  `go run ./cmd/spotter skills show <name>` で内容だけ見る
