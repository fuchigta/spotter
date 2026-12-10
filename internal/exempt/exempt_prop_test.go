package exempt

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func genTrailerName(t *rapid.T) string {
	return rapid.StringMatching(`[A-Za-z][A-Za-z0-9-]{0,10}`).Draw(t, "trailer")
}

// genProse はトレーラ形式にならない行（コロンを含まず、空白や "#" で始まらない）を生成する。
func genProse(t *rapid.T, label string) string {
	return rapid.StringMatching(`[a-zあ-ん][a-zあ-ん 、。]{0,20}`).Draw(t, label)
}

// genSkip は免除トレーラ 1 行分の材料を生成し、行と期待する Exemption を返す。
// 理由は前後に空白を持たない（Check が前後の空白を落とすため）。
func genSkip(t *rapid.T, trailer string) (string, Exemption) {
	targets := rapid.SliceOfN(rapid.StringMatching(`[a-zA-Z0-9._/*-]{1,15}`), 0, 3).Draw(t, "targets")
	sep := rapid.SampledFrom([]string{",", ", ", " , "}).Draw(t, "sep")
	reason := rapid.StringMatching(`[a-zA-Zあ-ん0-9._\[\]-]([a-zA-Zあ-ん0-9 ._:\[\]-]{0,20}[a-zA-Zあ-ん0-9._\[\]-])?`).Draw(t, "reason")

	line := trailer + ": skip"
	if len(targets) > 0 {
		line += "[" + strings.Join(targets, sep) + "]"
	} else {
		targets = nil
	}
	line += " " + reason
	return line, Exemption{Targets: targets, Reason: reason}
}

// genSquashFooter は GitHub の squash マージが末尾に付けるフッタを生成する。空文字列
// （フッタ無し）、Co-authored-by だけの段落、区切り行に続く Co-authored-by の段落のどれか。
func genSquashFooter(t *rapid.T) string {
	n := rapid.IntRange(1, 3).Draw(t, "co-authors")
	var lines []string
	for i := range n {
		key := rapid.SampledFrom([]string{"Co-authored-by", "Co-Authored-By"}).Draw(t, "co-author-key")
		lines = append(lines, fmt.Sprintf("%s: someone%d <someone%d@example.com>", key, i, i))
	}
	block := strings.Join(lines, "\n")
	switch rapid.SampledFrom([]string{"none", "co-authors", "separator"}).Draw(t, "footer") {
	case "co-authors":
		return "\n\n" + block
	case "separator":
		return "\n\n---------\n\n" + block
	default:
		return ""
	}
}

func TestCheckDisabledProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cfg := Config{Enable: false, Trailer: rapid.String().Draw(t, "trailer")}
		msg := rapid.String().Draw(t, "message")
		got, err := Check(cfg, msg)
		if err != nil || got != nil {
			t.Fatalf("Check(%+v, %q) = %v, %v, want nil, nil", cfg, msg, got, err)
		}
	})
}

func TestCheckRoundTripProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		trailer := genTrailerName(t)
		n := rapid.IntRange(1, 3).Draw(t, "n")

		var lines []string
		var want []Exemption
		for range n {
			if rapid.Bool().Draw(t, "other") {
				lines = append(lines, "Co-Authored-By: someone <someone@example.com>")
			}
			line, e := genSkip(t, trailer)
			lines = append(lines, line)
			want = append(want, e)
		}
		msg := "fix: 何か\n\n" + genProse(t, "body") + "\n\n" + strings.Join(lines, "\n") + genSquashFooter(t)

		got, err := Check(Config{Enable: true, Trailer: trailer}, msg)
		if err != nil {
			t.Fatalf("Check(%q) error: %v", msg, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Check(%q) = %#v, want %#v", msg, got, want)
		}
	})
}

func TestCheckIgnoresNonFinalTrailersProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		trailer := genTrailerName(t)
		line, _ := genSkip(t, trailer)

		var msg string
		switch rapid.SampledFrom([]string{"single-paragraph", "middle-paragraph", "mixed-last-paragraph"}).Draw(t, "shape") {
		case "single-paragraph":
			// subject と地続きのトレーラは 1 段落目（subject）の一部とみなされる
			msg = "fix: 何か\n" + line
		case "middle-paragraph":
			msg = "fix: 何か\n\n" + line + "\n\n" + genProse(t, "last")
		default:
			// 最後の段落でも、トレーラ形式でない行が 1 行でもあればトレーラ段落ではない
			msg = "fix: 何か\n\n" + line + "\n" + genProse(t, "last")
		}
		msg += genSquashFooter(t)

		got, err := Check(Config{Enable: true, Trailer: trailer}, msg)
		if err != nil || got != nil {
			t.Fatalf("Check(%q) = %v, %v, want nil, nil", msg, got, err)
		}
	})
}

func TestCheckRequiresReasonProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		trailer := genTrailerName(t)
		line := trailer + ": skip"
		if targets := rapid.SliceOfN(rapid.StringMatching(`[a-z0-9./]{1,10}`), 0, 3).Draw(t, "targets"); len(targets) > 0 {
			line += "[" + strings.Join(targets, ",") + "]"
		}
		// 全角空白や NBSP は正規表現の \S には当たるが、理由としては空とみなす
		line += rapid.StringMatching(`[ \t]{0,2}`).Draw(t, "trailing") +
			rapid.StringMatching(`[ \t\x{3000}\x{00a0}]{0,3}`).Draw(t, "blank-reason")
		msg := "fix: 何か\n\n" + line

		got, err := Check(Config{Enable: true, Trailer: trailer}, msg)
		if err != nil || got != nil {
			t.Fatalf("Check(%q) = %v, %v, want nil, nil", msg, got, err)
		}
	})
}

func TestCheckRequiresSpaceAfterSkipProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		trailer := genTrailerName(t)
		head := trailer + ": skip"
		var targets []string
		if ts := rapid.SliceOfN(rapid.StringMatching(`[a-z0-9./]{1,10}`), 0, 3).Draw(t, "targets"); len(ts) > 0 {
			targets = ts
			head += "[" + strings.Join(ts, ",") + "]"
		}
		// 先頭が "[" だと対象の角括弧と区別できないため、理由の先頭からは外す
		reason := rapid.StringMatching(`[a-zA-Zあ-ん0-9._-][a-zA-Zあ-ん0-9._-]{0,15}`).Draw(t, "reason")
		cfg := Config{Enable: true, Trailer: trailer}

		// 空白を挟んだ形は免除になり、同じ理由を空白なしで続けた形は免除にならない
		spaced := "fix: 何か\n\n" + head + " " + reason
		got, err := Check(cfg, spaced)
		if err != nil {
			t.Fatalf("Check(%q) error: %v", spaced, err)
		}
		if want := []Exemption{{Targets: targets, Reason: reason}}; !reflect.DeepEqual(got, want) {
			t.Fatalf("Check(%q) = %#v, want %#v", spaced, got, want)
		}

		joined := "fix: 何か\n\n" + head + reason
		got, err = Check(cfg, joined)
		if err != nil || got != nil {
			t.Fatalf("Check(%q) = %#v, %v, want nil, nil", joined, got, err)
		}
	})
}
