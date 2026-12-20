#!/usr/bin/env bash
# 認知的・循環的複雑度を cccc で測り、cccc.toml の閾値を超える関数があれば不合格にする。
# CI の complexity ジョブ（moznion/cccc-action）と同じ版の cccc を手元で動かすためのもの。
#
# cccc は Go 製ではないため tools/ では固定できない。手元に入っている版で結果が変わらないよう、
# PATH 上の cccc が cccc_version と一致しなければ測らずに失敗する。cccc_version と ci.yml の
# version は .spotter.yml の cccc-version-consistency で突き合わせる。
set -eu

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

cccc_version=v1.8.6

if ! command -v cccc >/dev/null 2>&1; then
  echo "scripts/complexity.sh: cccc が見つかりません。https://github.com/moznion/cccc/releases/tag/$cccc_version から入れて PATH に置いてください" >&2
  exit 2
fi
installed="v$(cccc --version | awk '{ print $2 }')"
if [ "$installed" != "$cccc_version" ]; then
  echo "scripts/complexity.sh: cccc の版が $installed です。CI と同じ $cccc_version を入れてください" >&2
  exit 2
fi

report="$(mktemp)"
trap 'rm -f "$report"' EXIT

if cccc . >"$report"; then
  jq -r '"cccc: 最大値は認知的 \(.summary.cognitive.max)・循環的 \(.summary.cyclomatic.max)"' "$report" 2>/dev/null || true
  exit 0
fi

# cccc の JSON は閾値を超えた関数を示さないので、cccc.toml の閾値で拾い直して見せる
max_cognitive=$(sed -n 's/^max-cognitive = \([0-9]*\)$/\1/p' cccc.toml)
max_cyclomatic=$(sed -n 's/^max-cyclomatic = \([0-9]*\)$/\1/p' cccc.toml)
echo "scripts/complexity.sh: cccc.toml の閾値（認知的 $max_cognitive・循環的 $max_cyclomatic）を超える関数があります:" >&2
jq -r --argjson cog "${max_cognitive:-0}" --argjson cyc "${max_cyclomatic:-0}" '
  .files[] | .path as $p | .functions[]? | .. | objects | select(has("kind"))
  | select(.cognitive > $cog or .cyclomatic > $cyc)
  | "  \($p):\(.line) \(.name) 認知的 \(.cognitive)・循環的 \(.cyclomatic)"
' "$report" >&2 || true
exit 1
