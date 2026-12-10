package exempt

import (
	"reflect"
	"testing"
)

func TestCheck(t *testing.T) {
	cfg := Config{Enable: true, Trailer: "Doc-Sync"}

	tests := []struct {
		name    string
		message string
		want    []Exemption
	}{
		{
			"理由つきスキップは免除される",
			"fix: 何か\n\nDoc-Sync: skip 内部リファクタリングのみ",
			[]Exemption{{Reason: "内部リファクタリングのみ"}},
		},
		{
			"大文字小文字は無視する",
			"fix: 何か\n\ndoc-sync: SKIP 理由",
			[]Exemption{{Reason: "理由"}},
		},
		{
			"理由が無ければ免除されない",
			"fix: 何か\n\nDoc-Sync: skip",
			nil,
		},
		{
			"理由が空白のみなら免除されない",
			"fix: 何か\n\nDoc-Sync: skip   ",
			nil,
		},
		{
			"トレーラが無ければ免除されない",
			"fix: 何か\n\n本文のみ",
			nil,
		},
		{
			"別のトレーラ名には反応しない",
			"fix: 何か\n\nUnwanted-Files: skip 理由",
			nil,
		},
		{
			"本文途中の skip は効かない（最後の段落ではない）",
			"fix: 何か\n\nDoc-Sync: skip 途中に書いた理由\n\n続きの説明文",
			nil,
		},
		{
			"最後の段落なら効く",
			"fix: 何か\n\n説明\n\nDoc-Sync: skip 最後の段落の理由",
			[]Exemption{{Reason: "最後の段落の理由"}},
		},
		{
			"最後の段落に非トレーラ行が混じると効かない",
			"fix: 何か\n\nDoc-Sync: skip 理由\n通常の説明文（コロンが無い）",
			nil,
		},
		{
			"コメント行に書いた skip は効かない",
			"fix: 何か\n\n# Doc-Sync: skip コメントに書いた理由",
			nil,
		},
		{
			"scissors 行以降に書いた skip は効かない",
			"fix: 何か\n\n本文\n\n# ------------------------ >8 ------------------------\ndiff --git a/x b/x\nDoc-Sync: skip scissors 以降の理由",
			nil,
		},
		{
			"CRLF でも最後の段落を判定できる",
			"fix: 何か\r\n\r\nDoc-Sync: skip CRLF の理由\r\n",
			[]Exemption{{Reason: "CRLF の理由"}},
		},
		{
			"subject しか無いメッセージ（段落が1つ）はトレーラ無し",
			"Doc-Sync: skip 理由",
			nil,
		},
		{
			"角括弧で対象を1つ絞れる",
			"fix: 何か\n\nDoc-Sync: skip[docs/granularity.md] 内部の最適化",
			[]Exemption{{Targets: []string{"docs/granularity.md"}, Reason: "内部の最適化"}},
		},
		{
			"角括弧内の複数対象はカンマ区切りで、前後の空白を無視する",
			"fix: 何か\n\nDoc-Sync: skip[docs/a.md, docs/b.md ,docs/c.md] 複数対象",
			[]Exemption{{Targets: []string{"docs/a.md", "docs/b.md", "docs/c.md"}, Reason: "複数対象"}},
		},
		{
			"角括弧の有無が混在するトレーラは両方とも集める",
			"fix: 何か\n\nDoc-Sync: skip[docs/a.md] 理由A\nDoc-Sync: skip 全体の理由",
			[]Exemption{
				{Targets: []string{"docs/a.md"}, Reason: "理由A"},
				{Reason: "全体の理由"},
			},
		},
		{
			"skip の直後に空白を挟んだ角括弧はスコープ付きとして認識せず理由の一部になる",
			"fix: 何か\n\nDoc-Sync: skip [docs/a.md] 理由",
			[]Exemption{{Reason: "[docs/a.md] 理由"}},
		},
		{
			"トレーラ段落に他のトレーラの継続行（空白始まり）が混じっても同じ段落の skip は効く",
			"fix: 何か\n\nRefs: foo\n  bar\nDoc-Sync: skip 継続行が混在する理由",
			[]Exemption{{Reason: "継続行が混在する理由"}},
		},
		{
			"BREAKING CHANGE（空白区切り）が同じ段落にあっても skip は効く",
			"fix!: 何か\n\nBREAKING CHANGE: 挙動が変わる\nDoc-Sync: skip BREAKING CHANGE と同じ段落の理由",
			[]Exemption{{Reason: "BREAKING CHANGE と同じ段落の理由"}},
		},
		{
			"BREAKING-CHANGE（ハイフン区切り）が同じ段落にあっても skip は効く",
			"fix!: 何か\n\nBREAKING-CHANGE: 挙動が変わる\nDoc-Sync: skip BREAKING-CHANGE と同じ段落の理由",
			[]Exemption{{Reason: "BREAKING-CHANGE と同じ段落の理由"}},
		},
		{
			"BREAKING CHANGE だけの段落は免除トレーラを含まないので効かない",
			"fix!: 何か\n\nBREAKING CHANGE: 挙動が変わる",
			nil,
		},
		{
			"BREAKING CHANGE を含まない通常の本文段落が最後にあると効かない",
			"fix: 何か\n\nDoc-Sync: skip 途中に書いた理由\n\n通常の説明文（コロンが無い）",
			nil,
		},
		{
			"最後の段落に Co-Authored-By と並べたトレーラは引き続き効く",
			"fix: 何か\n\n説明\n\nDoc-Sync: skip 同じ段落の理由\nCo-Authored-By: someone <someone@example.com>",
			[]Exemption{{Reason: "同じ段落の理由"}},
		},
		{
			"大文字小文字の違う Co-Authored-By が複数行あっても末尾の段落として取り除く",
			"fix: 何か\n\nDoc-Sync: skip 複数の共著者\n\nco-authored-by: a <a@example.com>\nCO-AUTHORED-BY: b <b@example.com>",
			[]Exemption{{Reason: "複数の共著者"}},
		},
		{
			"本文の文章中で言及しただけのトレーラは効かない",
			"fix: 何か\n\n前のコミットの Doc-Sync: skip 古い理由 は誤りだった。\n\nCo-authored-by: a <a@example.com>",
			nil,
		},
		{
			"引用符で引用したトレーラは効かない",
			"fix: 何か\n\n前のコミットには次の免除があった:\n\n> Doc-Sync: skip 引用した理由\n\nCo-authored-by: a <a@example.com>",
			nil,
		},
		{
			"インデントで引用したトレーラは効かない",
			"fix: 何か\n\n前のコミットには次の免除があった:\n\n    Doc-Sync: skip 引用した理由\n\nCo-authored-by: a <a@example.com>",
			nil,
		},
		{
			"引用したコミットメッセージの中のトレーラは、後ろに本文が続けば効かない",
			"revert: 何か\n\n次のコミットを取り消す:\n\nfix: 何か\n\nDoc-Sync: skip 取り消すコミットの理由\n\n免除が誤っていたため。\n\n---------\n\nCo-authored-by: a <a@example.com>",
			nil,
		},
		{
			"squash で連結された途中のコミットのトレーラは効かない",
			"build: 何か (PR 番号)\n\n* fix: 1 つ目\n\nDoc-Sync: skip 1 つ目の理由\n\n* fix: 2 つ目\n\n2 つ目の説明\n\n---------\n\nCo-authored-by: a <a@example.com>",
			nil,
		},
		{
			"Co-authored-by の段落が無い区切り行は取り除かない",
			"fix: 何か\n\nDoc-Sync: skip 区切り行の前の理由\n\n---------",
			nil,
		},
		{
			"Co-authored-by の段落の後ろに本文があれば取り除かない",
			"fix: 何か\n\nDoc-Sync: skip 理由\n\nCo-authored-by: a <a@example.com>\n\n通常の説明文",
			nil,
		},
		{
			"Co-authored-by 以外のトレーラだけの段落は取り除かない",
			"fix: 何か\n\nDoc-Sync: skip 前の段落の理由\n\nSigned-off-by: a <a@example.com>",
			nil,
		},
		{
			"Co-authored-by の段落を取り除くと subject だけになるメッセージはトレーラ無し",
			"Doc-Sync: skip 理由\n\nCo-authored-by: a <a@example.com>",
			nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Check(cfg, tt.message)
			if err != nil {
				t.Fatalf("Check() error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Check() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

// TestCheckGitHubSquashMessages は GitHub の squash マージが作ったコミットメッセージを
// そのまま（PR 番号だけ伏せて）与え、各コミットに正しく書かれていた免除トレーラが
// squash 後も効くことを確かめる。
func TestCheckGitHubSquashMessages(t *testing.T) {
	tests := []struct {
		name    string
		trailer string
		message string
		want    []Exemption
	}{
		{
			"1 コミットの squash で Co-authored-by が別段落に付け直された形",
			"Doc-Sync",
			"ci: CI の Node を 20 から 24 に上げる (PR 番号)\n" +
				"\n" +
				"Node 20 は 2026-04 に EOL を迎えた。vitest 5 は Node 20 で動かないため、\n" +
				"ui の vitest 5 への更新の前提として CI と Release の setup-node を 24 にする。\n" +
				"\n" +
				"Doc-Sync: skip[docs/dev/release.md] CI の Node の版を上げるだけでリリース手順は変わらず、release.md は Node の版に触れていないため\n" +
				"\n" +
				"Co-authored-by: Claude Opus 5.5 <noreply@anthropic.com>\n",
			[]Exemption{{
				Targets: []string{"docs/dev/release.md"},
				Reason:  "CI の Node の版を上げるだけでリリース手順は変わらず、release.md は Node の版に触れていないため",
			}},
		},
		{
			"複数コミットの squash で区切り行と Co-authored-by の段落が付いた形",
			"Quality-Gate-Config",
			"build: 標準ライブラリの脆弱性対応で toolchain を go1.27.5 に上げる (PR 番号)\n" +
				"\n" +
				"* build: golangci-lint を v2.15.0 に上げる\n" +
				"\n" +
				"go1.27.2 以降のコンパイラが出力する export data は version 5 で、\n" +
				"golangci-lint v2.13.2 が使う golang.org/x/tools v0.49.0 は version 4 までしか\n" +
				"読めず、全パッケージが typecheck エラーになる。toolchain を上げる前に、\n" +
				"x/tools v0.52.0 を使う v2.15.0 に上げておく。go1.27.1 でも指摘 0 件のまま。\n" +
				"\n" +
				"Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>\n" +
				"\n" +
				"* build: 標準ライブラリの脆弱性対応で toolchain を go1.27.5 に上げる\n" +
				"\n" +
				"govulncheck が go1.27.1 の標準ライブラリに 10 件の脆弱性を検出し、週次の\n" +
				"vulncheck ワークフローが失敗していた。いずれも go1.27.4 までに修正済みのため、\n" +
				"現時点で最新のパッチ版 go1.27.5 に上げる。go ディレクティブは変えない。\n" +
				"\n" +
				"Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>\n" +
				"\n" +
				"* chore: Go 1.27.5 の計数変更に合わせてカバレッジ基準値を下げる\n" +
				"\n" +
				"toolchain を go1.27.5 に上げたことでカバレッジの文の数え方が変わり、テストが届く範囲は\n" +
				"go1.27.1 と同一のまま、12 パッケージの割合が基準値をわずかに下回った。CI の coverage\n" +
				"ジョブで測った go1.27.5 での値の整数部に基準値を合わせる。\n" +
				"\n" +
				"Quality-Gate-Config: skip Go 1.27.5 でカバレッジの文の数え方が変わり、テストの届く範囲は go1.27.1 と同一のまま割合だけ下がったため、command 89→88・diffsize 91→90・docsync 96→95・cli 88→85・config 86→85・configdiff 96→95・exempt 96→95・gitutil 88→87・hooks 87→86・rangespec 77→75・skills 89→88・update 93→92 に基準値を go1.27.5 での実測値の整数部へ下げる\n" +
				"Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>\n" +
				"\n" +
				"---------\n" +
				"\n" +
				"Co-authored-by: Claude Opus 5.5 <noreply@anthropic.com>\n",
			[]Exemption{{
				Reason: "Go 1.27.5 でカバレッジの文の数え方が変わり、テストの届く範囲は go1.27.1 と同一のまま割合だけ下がったため、command 89→88・diffsize 91→90・docsync 96→95・cli 88→85・config 86→85・configdiff 96→95・exempt 96→95・gitutil 88→87・hooks 87→86・rangespec 77→75・skills 89→88・update 93→92 に基準値を go1.27.5 での実測値の整数部へ下げる",
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Check(Config{Enable: true, Trailer: tt.trailer}, tt.message)
			if err != nil {
				t.Fatalf("Check() error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Check() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestCheckDisabled(t *testing.T) {
	cfg := Config{Enable: false, Trailer: "Doc-Sync"}
	got, err := Check(cfg, "Doc-Sync: skip 理由")
	if err != nil {
		t.Fatalf("Check() error: %v", err)
	}
	if got != nil {
		t.Errorf("Enable: false のときは免除されないはず, got %#v", got)
	}
}

func TestCheckEmptyTrailer(t *testing.T) {
	cfg := Config{Enable: true, Trailer: ""}
	if _, err := Check(cfg, "fix: 何か\n\nDoc-Sync: skip 理由"); err == nil {
		t.Fatal("trailer が空なら error になるはず")
	}
}

func TestCheckScopedEmptyTargetList(t *testing.T) {
	cfg := Config{Enable: true, Trailer: "Doc-Sync"}
	if _, err := Check(cfg, "fix: 何か\n\nDoc-Sync: skip[ , ] 理由"); err == nil {
		t.Fatal("角括弧内が空（カンマだけ）なら error になるはず")
	}
}
