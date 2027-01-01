package configdiff_test

import (
	"reflect"
	"testing"

	"github.com/fuchigta/spotter/internal/configdiff"
)

func TestDiffPreset(t *testing.T) {
	const minimalUnwantedFiles = `checks:
  unwanted-files:
    type: unwanted-files
    max_bytes: 1048576
    deny:
      - { paths: '**/*.log' }
      - { paths: '**/.env' }
      - { paths: '**/.env.*' }
      - { paths: '**/*.pem' }
      - { paths: '**/*.key' }
`

	type finding struct {
		path string
		kind configdiff.Kind
	}
	tests := []struct {
		name         string
		base, target string
		want         []finding
	}{
		{"preset の行を消した", "preset: minimal\n", "checks: {}\n", []finding{
			{"checks.doc-links", configdiff.KindCheckRemoved},
			{"checks.unwanted-files", configdiff.KindCheckRemoved},
		}},
		{"preset の値を空にした", "preset: minimal\n", "preset:\n", []finding{
			{"checks.doc-links", configdiff.KindCheckRemoved},
			{"checks.unwanted-files", configdiff.KindCheckRemoved},
		}},
		{"弱いプリセットに替えた", "preset: [minimal, go]\n", "preset: [go, minimal]\n", []finding{
			{"checks.unwanted-files.deny", configdiff.KindRuleRemoved},
			{"checks.unwanted-files.deny", configdiff.KindRuleRemoved},
		}},
		{"プリセット由来の上限を上書きで上げた", "preset: go\n",
			"preset: go\nchecks: {diff-size: {type: diff-size, max_files: 30, max_lines: 5000, exclude: ['**/*.sum']}}\n",
			[]finding{{"checks.diff-size.max_lines", configdiff.KindLimitRaised}}},
		{"プリセット由来の検査を別の type で上書きした", "preset: minimal\n",
			"preset: minimal\nchecks: {doc-links: {type: diff-size, max_lines: 1}}\n",
			[]finding{{"checks.doc-links.type", configdiff.KindTypeChanged}}},
		{"プリセット由来の検査を空の定義で上書きした", "preset: minimal\n",
			"preset: minimal\nchecks: {doc-links: }\n",
			[]finding{{"checks.doc-links", configdiff.KindCheckRemoved}}},
		{"厳しい上書きを消してプリセットの定義に戻した",
			"preset: go\nchecks: {diff-size: {type: diff-size, max_files: 30, max_lines: 10, exclude: ['**/*.sum']}}\n",
			"preset: go\n",
			[]finding{{"checks.diff-size.max_lines", configdiff.KindLimitRaised}}},
		{"未知のプリセットを消した", "preset: [minimal, future]\n", "preset: minimal\n",
			[]finding{{"preset", configdiff.KindChanged}}},
		{"preset の形が壊れている", "preset: {name: go}\n", "checks: {}\n",
			[]finding{{"preset", configdiff.KindChanged}}},
		{"checks が壊れていて展開できない", "preset: minimal\nchecks: 1\n", "checks: 1\n",
			[]finding{{"preset", configdiff.KindChanged}}},

		{"preset を足した", "checks: {}\n", "preset: minimal\n", nil},
		{"プリセットを足しても元のプリセットが残る", "preset: minimal\n", "preset: [minimal, go]\n", nil},
		{"単体指定をリストに書き換えた", "preset: minimal\n", "preset: [minimal]\n", nil},
		{"未知のプリセットが変わらない", "preset: future\n", "preset: [future]\n", nil},
		{"同じ内容を checks に書き下ろした", "preset: minimal\n",
			minimalUnwantedFiles + "  doc-links: {type: doc-links}\n", nil},
		{"手で写した検査をプリセットに置き換えた", minimalUnwantedFiles, "preset: minimal\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []finding
			for _, l := range configdiff.Diff([]byte(tt.base), []byte(tt.target)) {
				got = append(got, finding{l.Path, l.Kind})
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Diff() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestExemptTargetsIncludePresetChecks は、プリセットごと消した検査もスコープ付き免除の
// 対象に指定できることを確かめる。
func TestExemptTargetsIncludePresetChecks(t *testing.T) {
	base, err := configdiff.Parse([]byte("preset: minimal\n"))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	got := configdiff.ExemptTargets(base, nil, ".spotter.yml")
	want := []string{".spotter.yml", "checks.doc-links", "checks.unwanted-files", "required_version"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ExemptTargets() = %v, want %v", got, want)
	}
}
