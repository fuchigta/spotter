package configdiff

import (
	"fmt"
	"reflect"

	"github.com/fuchigta/spotter/internal/config"
)

// expandPresets は root の preset を checks に展開する。展開できたプリセットは root から
// 取り除き、未知の名前や形の壊れた値だけを root["preset"] に残す。残さないと、比較元の
// プリセットをこのバイナリが知らないときに、それを消す変更を見逃すため。
func expandPresets(root map[string]any) error {
	value, ok := root["preset"]
	if !ok {
		return nil
	}
	delete(root, "preset")
	if value == nil {
		return nil
	}

	names, unresolved := presetNames(value)
	user, isMap := root["checks"].(map[string]any)
	if !isMap && root["checks"] != nil {
		// checks が壊れていて重ねられない。preset を残して変更として見えるようにする。
		root["preset"] = value
		return nil
	}

	expanded, err := config.ExpandPresets(names, user)
	if err != nil {
		return fmt.Errorf("configdiff: %w", err)
	}
	root["checks"] = normalizeValue(expanded.Checks)

	for _, name := range expanded.Unknown {
		unresolved = append(unresolved, name)
	}
	if len(unresolved) > 0 {
		root["preset"] = unresolved
	}
	return nil
}

// presetNames は preset の値（文字列か配列）から名前を取り出す。文字列でない要素は
// malformed として返す。
func presetNames(value any) (names []string, malformed []any) {
	list, ok := value.([]any)
	if !ok {
		list = []any{value}
	}
	for _, e := range list {
		if name, ok := e.(string); ok {
			names = append(names, name)
		} else {
			malformed = append(malformed, e)
		}
	}
	return names, malformed
}

// diffUnresolvedPresets は展開できなかったプリセットの変更を見る。中身が分からず緩和か
// どうかを判定できないため、違っていれば変更として報告する。
func diffUnresolvedPresets(base, target *Snapshot) []Loosening {
	b, t := base.root["preset"], target.root["preset"]
	if reflect.DeepEqual(b, t) {
		return nil
	}
	return []Loosening{chg(KindChanged, "preset", render(b), render(t))}
}
