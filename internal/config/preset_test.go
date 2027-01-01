package config

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fuchigta/spotter"
)

func mustLoad(t *testing.T, content string) *Config {
	t.Helper()
	cfg, err := Load(writeConfig(t, content))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	return cfg
}

func readPresetSource(t *testing.T, name string) string {
	t.Helper()
	data, err := spotter.SkillsFS.ReadFile(presetFiles[name])
	if err != nil {
		t.Fatalf("プリセット %s を読めません: %v", name, err)
	}
	return string(data)
}

func TestLoadPreset(t *testing.T) {
	minimal := mustLoad(t, readPresetSource(t, "minimal")).Checks
	golang := mustLoad(t, readPresetSource(t, "go")).Checks

	with := func(base map[string]CheckConfig, over map[string]CheckConfig) map[string]CheckConfig {
		out := maps.Clone(base)
		maps.Copy(out, over)
		return out
	}

	tests := []struct {
		name       string
		yaml       string
		want       map[string]CheckConfig
		wantOrigin map[string]string
	}{
		{
			name:       "単体指定",
			yaml:       "preset: minimal\n",
			want:       minimal,
			wantOrigin: map[string]string{"unwanted-files": "minimal", "doc-links": "minimal"},
		},
		{
			name:       "1 要素のリストは単体指定と同じ",
			yaml:       "preset: [minimal]\n",
			want:       minimal,
			wantOrigin: map[string]string{"unwanted-files": "minimal"},
		},
		{
			name:       "重なったキーは後ろのプリセットが勝つ",
			yaml:       "preset: [minimal, go]\n",
			want:       with(minimal, golang),
			wantOrigin: map[string]string{"unwanted-files": "go", "diff-size": "go"},
		},
		{
			name:       "順序を入れ替えると minimal の定義が勝つ",
			yaml:       "preset: [go, minimal]\n",
			want:       with(golang, minimal),
			wantOrigin: map[string]string{"unwanted-files": "minimal", "diff-size": "go"},
		},
		{
			name: "利用者の定義は丸ごと置き換え、プリセットのフィールドを残さない",
			yaml: "preset: go\nchecks: {diff-size: {type: diff-size, max_files: 5}}\n",
			want: with(golang, map[string]CheckConfig{
				"diff-size": {Type: TypeDiffSize, MaxFiles: 5},
			}),
			wantOrigin: map[string]string{"diff-size": "", "doc-links": "go"},
		},
		{
			name: "別のキーの検査は足される",
			yaml: "preset: minimal\nchecks: {doc-paths: {type: doc-paths, path_prefixes: [src]}}\n",
			want: with(minimal, map[string]CheckConfig{
				"doc-paths": {Type: TypeDocPaths, PathPrefixes: []string{"src"}},
			}),
			wantOrigin: map[string]string{"doc-paths": "", "doc-links": "minimal"},
		},
		{
			name:       "preset が無ければ checks はそのまま",
			yaml:       "checks: {doc-links: {type: doc-links}}\n",
			want:       map[string]CheckConfig{"doc-links": {Type: TypeDocLinks}},
			wantOrigin: map[string]string{"doc-links": ""},
		},
		{
			name: "preset が空のリストなら何も足さない",
			yaml: "preset: []\n",
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := mustLoad(t, tt.yaml)
			if !reflect.DeepEqual(cfg.Checks, tt.want) {
				t.Errorf("Checks = %+v\nwant %+v", cfg.Checks, tt.want)
			}
			for key, want := range tt.wantOrigin {
				if got := cfg.PresetOf(key); got != want {
					t.Errorf("PresetOf(%q) = %q, want %q", key, got, want)
				}
			}
		})
	}
}

func TestLoadPresetErrors(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want []string
	}{
		{"未知の名前は使える名前を添えてエラー", "preset: minimul\n", []string{"minimul", "go, minimal"}},
		{"リストの一部だけが未知でもエラー", "preset: [minimal, rust]\n", []string{"rust", "go, minimal"}},
		{"空文字もエラー", "preset: ''\n", []string{"go, minimal"}},
		{"パスは受け付けない", "preset: ../assets/spotter.go\n", []string{"../assets/spotter.go", "go, minimal"}},
		{"マッピングはエラー", "preset: {name: go}\n", []string{"文字列の配列"}},
		{"中身の無い上書きはプリセットに戻さずエラー", "preset: minimal\nchecks: {doc-links: }\n", []string{"checks.doc-links に type がありません"}},
		{"上書きした検査のキーも検証する", "preset: minimal\nchecks: {doc-links: {type: doc-links, pairs: []}}\n", []string{"pairs は使えません"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, tt.yaml))
			if err == nil {
				t.Fatal("Load() がエラーになりませんでした")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("エラーに %q がありません: %v", want, err)
				}
			}
		})
	}
}

// TestPresetsAreUsableAsIs は、テンプレートを兼ねるプリセットに、置き換え前提の検査や
// checks 以外の設定が紛れ込まないようにする。checks 以外はプリセットとして使うと
// 黙って捨てられる。
func TestPresetsAreUsableAsIs(t *testing.T) {
	want := map[string][]string{
		"minimal": {"doc-links", "unwanted-files"},
		"go": {
			"commit-subject", "companion-files", "diff-content", "diff-size",
			"doc-links", "doc-paths", "unwanted-files",
		},
	}
	if got, names := PresetNames(), slices.Sorted(maps.Keys(want)); !slices.Equal(got, names) {
		t.Fatalf("PresetNames() = %v, want %v", got, names)
	}
	for name, keys := range want {
		t.Run(name, func(t *testing.T) {
			cfg := mustLoad(t, readPresetSource(t, name))
			if got := slices.Sorted(maps.Keys(cfg.Checks)); !slices.Equal(got, keys) {
				t.Errorf("検査 = %v, want %v", got, keys)
			}
			if rest := (Config{Checks: cfg.Checks}); !reflect.DeepEqual(*cfg, rest) {
				t.Errorf("checks 以外の設定があります: %+v", *cfg)
			}
		})
	}
}
