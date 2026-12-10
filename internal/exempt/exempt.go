// Package exempt はコミットメッセージ本文のトレーラによる検査の免除判定を扱う。
//
// 環境変数ではなくコミットメッセージにしているのは、ローカルで通した判断が CI でも
// そのまま通る必要があるため。
package exempt

import (
	"fmt"
	"regexp"
	"strings"
)

// Config は 1 つの検査インスタンスの免除設定。
type Config struct {
	// Enable が false なら、メッセージの内容に関わらず免除されない。
	Enable bool
	// Trailer はトレーラ名（例: "Doc-Sync"）。
	Trailer string
}

// Exemption は 1 件のスキップトレーラを表す。
type Exemption struct {
	// Targets は "skip[a,b] 理由" の角括弧内をカンマ区切りで分けたもの。角括弧の無い
	// "skip 理由" の場合は空（nil）で、これは検査全体の免除を意味する。
	Targets []string
	// Reason は skip の後に書かれた理由。空文字列にはならない（Check が弾く）。
	Reason string
}

// skipPattern を組み立てる。角括弧は "skip" の直後（空白を挟まない）にだけ許す。これは
// 角括弧の無い "skip <理由>" の理由の先頭語を対象（Targets）と誤読しないようにするため。
func skipPattern(trailer string) (*regexp.Regexp, error) {
	re, err := regexp.Compile(`(?i)^` + regexp.QuoteMeta(trailer) + `:\s*skip(?:\[([^\]]*)\])?\s+(\S.*)$`)
	if err != nil {
		return nil, fmt.Errorf("exempt: トレーラ名 %q の正規表現コンパイルに失敗しました: %w", trailer, err)
	}
	return re, nil
}

// Check は message の**トレーラ段落**から cfg.Trailer のスキップトレーラを全て集めて
// 返す（どの段落をトレーラ段落とみなすかは trailerBlock を参照）。理由が空のスキップは
// 免除として認めない（免除には理由を添えて書く運用を前提にしている）。
func Check(cfg Config, message string) ([]Exemption, error) {
	if !cfg.Enable {
		return nil, nil
	}
	if cfg.Trailer == "" {
		return nil, fmt.Errorf("exempt: trailer が空です")
	}

	re, err := skipPattern(cfg.Trailer)
	if err != nil {
		return nil, err
	}

	block := trailerBlock(message)
	if block == "" {
		return nil, nil
	}

	var exemptions []Exemption
	for _, line := range strings.Split(block, "\n") {
		m := re.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		reason := strings.TrimSpace(m[2])
		if reason == "" {
			continue
		}

		var targets []string
		if m[1] != "" {
			for _, t := range strings.Split(m[1], ",") {
				t = strings.TrimSpace(t)
				if t != "" {
					targets = append(targets, t)
				}
			}
			if len(targets) == 0 {
				return nil, fmt.Errorf("exempt: %s: skip[...] の対象が空です（例: %s: skip[docs/foo.md] 理由）", cfg.Trailer, cfg.Trailer)
			}
		}

		exemptions = append(exemptions, Exemption{Targets: targets, Reason: reason})
	}
	return exemptions, nil
}

// scissorsLineRe は `git commit -v` がテンプレートに挿入する区切り行
// （"# ------------------------ >8 ------------------------"）に当てる。
// コメント文字の後に空白、"-" の並び、"8" が続く前に ">" が挟まる、という形を
// 緩めに受け止める（正確な "-" の個数までは要求しない）。
var scissorsLineRe = regexp.MustCompile(`^#\s*-+\s*>8\s*-+`)

// trailerLineRe は 1 行がトレーラの形（"<キー>: <値>"）をしているかを判定する。
// git のトレーラ表記に合わせ、キーは英数字とハイフンのみ、コロンの直後に空白を要求する。
var trailerLineRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*:\s`)

// breakingChangeLineRe は Conventional Commits のフッタ "BREAKING CHANGE: <説明>" に当てる。
// この仕様はキーに空白を含む "BREAKING CHANGE" を "BREAKING-CHANGE" と同義の
// トークンとして明示的に許しているため、キーをハイフンのみに限る trailerLineRe とは
// 別に判定する。ここで認識してもこの行自体が免除トレーラとして解釈されるわけではなく、
// 同じ段落にある免除トレーラの行がトレーラ段落の判定で無視されないようにするだけ。
var breakingChangeLineRe = regexp.MustCompile(`^BREAKING CHANGE:\s`)

// coAuthoredByLineRe と squashSeparatorRe は GitHub の squash マージが末尾に付ける
// フッタ（"---------" の区切り行と Co-authored-by の段落）を見分ける。
var (
	coAuthoredByLineRe = regexp.MustCompile(`(?i)^Co-authored-by:\s`)
	squashSeparatorRe  = regexp.MustCompile(`^-{3,}$`)
)

// normalize はコミットメッセージ本文を、commit-msg フックが受け取る生のファイル内容
// （エディタのコメントや `git commit -v` の差分プレビューを含みうる）から、トレーラ判定に
// 使える形に正規化する: 改行を LF に統一し、scissors 行（差分プレビューの区切り）以降と
// "#" コメント行を捨て、末尾の空行を落とす。core.commentChar のカスタム設定は考慮しない
// （既定値 "#" 以外を使う利用者は稀と判断）。
func normalize(message string) string {
	message = strings.ReplaceAll(message, "\r\n", "\n")
	message = strings.ReplaceAll(message, "\r", "\n")

	lines := strings.Split(message, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if scissorsLineRe.MatchString(line) {
			break
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		kept = append(kept, line)
	}

	for len(kept) > 0 && kept[len(kept)-1] == "" {
		kept = kept[:len(kept)-1]
	}

	return strings.Join(kept, "\n")
}

// splitParagraphs は正規化済みメッセージを、空行で区切られた段落の列に分ける。
func splitParagraphs(message string) []string {
	var paragraphs []string
	var current []string
	for _, line := range strings.Split(message, "\n") {
		if line == "" {
			if len(current) > 0 {
				paragraphs = append(paragraphs, strings.Join(current, "\n"))
				current = nil
			}
			continue
		}
		current = append(current, line)
	}
	if len(current) > 0 {
		paragraphs = append(paragraphs, strings.Join(current, "\n"))
	}
	return paragraphs
}

// isTrailerLine は line がトレーラ行（"<キー>: <値>"、"BREAKING CHANGE: <値>" を含む）か、
// トレーラの値が複数行にまたがる場合の継続行（空白で始まる行）かを判定する。
func isTrailerLine(line string) bool {
	if line == "" {
		return false
	}
	if line[0] == ' ' || line[0] == '\t' {
		return true
	}
	return trailerLineRe.MatchString(line) || breakingChangeLineRe.MatchString(line)
}

// isCoAuthoredByParagraph は paragraph の全ての行が Co-authored-by トレーラかを判定する。
func isCoAuthoredByParagraph(paragraph string) bool {
	for _, line := range strings.Split(paragraph, "\n") {
		if !coAuthoredByLineRe.MatchString(line) {
			return false
		}
	}
	return true
}

// stripSquashFooter は段落の列の末尾から、GitHub の squash マージが付けるフッタ
// （Co-authored-by だけの段落と、その直前にあれば "---------" の区切り行だけの段落）を
// 取り除く。squash マージはトレーラ段落の後ろにこのフッタを足し、利用者が正しく書いた
// トレーラ段落を最後の段落でなくしてしまうため。区切り行は Co-authored-by の段落が
// 後ろに続く場合だけ取り除く。
func stripSquashFooter(paragraphs []string) []string {
	end := len(paragraphs)
	for end > 0 && isCoAuthoredByParagraph(paragraphs[end-1]) {
		end--
	}
	if end < len(paragraphs) && end > 0 && squashSeparatorRe.MatchString(paragraphs[end-1]) {
		end--
	}
	return paragraphs[:end]
}

// trailerBlock は正規化済みメッセージから squash マージのフッタ（stripSquashFooter）を
// 除いた**最後の段落**を取り出し、その段落の全ての行がトレーラ形式（isTrailerLine）で
// ある場合だけそれを返す。1 行でもトレーラ形式でない行があれば ""（トレーラ無し）を
// 返す。段落が 1 つしかないメッセージ（subject しか無い、または本文が subject と地続きで
// 空行が無い）も、その 1 段落を subject とみなしトレーラ無しとする（git
// interpret-trailers と同じ扱い）。
//
// それより前の段落は、全ての行がトレーラ形式でも対象にしない。本文中に引用した
// コミットメッセージのトレーラや、squash で連結された途中のコミットのトレーラを、
// 書き手が今のコミットの免除として書いたものと区別できないため。
func trailerBlock(message string) string {
	paragraphs := stripSquashFooter(splitParagraphs(normalize(message)))
	if len(paragraphs) < 2 {
		return ""
	}

	last := paragraphs[len(paragraphs)-1]
	for _, line := range strings.Split(last, "\n") {
		if !isTrailerLine(line) {
			return ""
		}
	}
	return last
}
