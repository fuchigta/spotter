package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/fuchigta/spotter"
)

// presetFiles はプリセットの名前から、中身を持つファイルを引く。spotter-setup スキルが
// 配るテンプレートをそのまま使うのは、写して使う人とプリセットで使う人に別の検査を
// 勧めないため。
var presetFiles = map[string]string{
	"go":      "skills/spotter-setup/assets/spotter.go.yml",
	"minimal": "skills/spotter-setup/assets/spotter.minimal.yml",
}

// Preset はプリセット 1 つの中身。T は検査 1 件の表現。
type Preset[T any] struct {
	Checks map[string]T `yaml:"checks"`
}

// PresetNames は同梱しているプリセットの名前をソート済みで返す。
func PresetNames() []string {
	return slices.Sorted(maps.Keys(presetFiles))
}

// PresetExpansion は ExpandPresets の結果。
type PresetExpansion[T any] struct {
	Checks map[string]T
	// Origin はプリセット由来の検査のキーから、その定義を採ったプリセットの名前を引く。
	Origin map[string]string
	// Unknown は同梱していない名前を、指定された順に並べたもの。
	Unknown []string
}

// ExpandPresets は names のプリセットを順に重ね（同じキーは後ろが勝つ）、その上に利用者の
// checks を重ねる。同じキーの検査は丸ごと置き換え、フィールド単位では混ぜない。
//
// Load は CheckConfig、config-guard の比較は検証を通らない設定も扱える any で検査を持つ。
// 展開の規則が両者で食い違うと緩和を見逃すため、型だけを変えて同じ関数を使う。
func ExpandPresets[T any](names []string, checks map[string]T) (PresetExpansion[T], error) {
	out := PresetExpansion[T]{Checks: map[string]T{}, Origin: map[string]string{}}
	for _, name := range names {
		file, ok := presetFiles[name]
		if !ok {
			out.Unknown = append(out.Unknown, name)
			continue
		}
		preset, err := readPreset[T](file)
		if err != nil {
			return PresetExpansion[T]{}, err
		}
		for key, c := range preset.Checks {
			out.Checks[key] = c
			out.Origin[key] = name
		}
	}
	maps.Copy(out.Checks, checks)
	for key := range checks {
		delete(out.Origin, key)
	}
	return out, nil
}

func readPreset[T any](file string) (Preset[T], error) {
	var p Preset[T]
	data, err := spotter.SkillsFS.ReadFile(file)
	if err != nil {
		return p, fmt.Errorf("config: プリセット（%s）の読み込みに失敗しました: %w", file, err)
	}
	if err := yaml.Unmarshal(data, &p); err != nil {
		return p, fmt.Errorf("config: プリセット（%s）の解析に失敗しました: %w", file, err)
	}
	return p, nil
}

func (cfg *Config) applyPresets() error {
	if len(cfg.Preset) == 0 {
		return nil
	}
	expanded, err := ExpandPresets(cfg.Preset, cfg.Checks)
	if err != nil {
		return err
	}
	if len(expanded.Unknown) > 0 {
		return fmt.Errorf("config: preset %q は未対応です（使えるプリセット: %s）",
			expanded.Unknown, strings.Join(PresetNames(), ", "))
	}
	cfg.Checks = expanded.Checks
	cfg.presetOrigin = expanded.Origin
	return nil
}

// PresetOf は checks.<key> の定義を採ったプリセットの名前を返す。利用者が自分で書いた
// 検査なら空文字列を返す。
func (cfg *Config) PresetOf(key string) string {
	return cfg.presetOrigin[key]
}
