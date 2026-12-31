#!/usr/bin/env bash
# 変更したパッケージと、それに依存するパッケージ（逆依存）のテストだけを走らせる。
# 編集の合間に素早く確かめるためのもので、push する前の全件確認（scripts/verify.sh）の
# 代わりにはならない。
#
# 使い方:
#   bash scripts/test-changed.sh                # origin/main から分かれた後の変更すべて
#   bash scripts/test-changed.sh HEAD           # 未コミットの変更だけ
#   bash scripts/test-changed.sh --list [<ref>] # 対象と除外を表示するだけで、テストは走らせない
#
# 比較するのは、比較元と HEAD の merge-base から今の作業ツリーまで（未追跡のファイルを含む）。
# 未コミットの変更だけを既定にすると、コミットした途端に対象から消えて確認が漏れるため、
# PR に載る変更の全体を既定にする。
#
# 変更したファイルは次の順に当てはめる。どれにも当てはまらないファイルは影響を判断できないので、
# 全件を走らせる。狭めすぎてテストを漏らすより、余計に走らせるほうが害が小さい。
# 1. go.mod・go.sum・tools/・.github/: 全件
# 2. go:embed で埋め込むファイル（docs/ と skills/）: 埋め込むパッケージの変更
# 3. パッケージのディレクトリにあるファイル（testdata を含む）: そのパッケージの変更
# 4. それ以外の Markdown と LICENSE: 対象なし
#
# _test.go はほかのパッケージから import できないので、_test.go だけの変更では逆依存を含めない。
set -euo pipefail

usage() {
  echo "使い方: bash scripts/test-changed.sh [--list] [<比較元の ref>]" >&2
  exit 2
}

list_only=false
if [ "${1:-}" = "--list" ]; then
  list_only=true
  shift
fi
if [ $# -gt 1 ] || [[ ${1:-} == -* ]]; then
  usage
fi
base="${1:-origin/main}"

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

if ! merge_base=$(git merge-base "$base" HEAD); then
  echo "scripts/test-changed.sh: $base と HEAD の merge-base を求められません" >&2
  exit 2
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# 移動元のパッケージも変更として扱うため、rename の検出は切る。
git diff --name-only --no-renames -z "$merge_base" -- >"$work/files"
git ls-files --others --exclude-standard -z >>"$work/files"

# パッケージ・埋め込みのパターン・依存を 1 回の go list でまとめて取る。-test を付けると、テスト
# だけが import するパッケージも <パッケージ>.test の Deps に入る。Deps は推移的な依存をすべて
# 含むので、逆依存を辿り直す必要はない。
module=$(go list -m)
go list -test -f '{{$p := .ImportPath}}package{{"\t"}}{{$p}}
{{range .EmbedPatterns}}embed{{"\t"}}{{$p}}{{"\t"}}{{.}}
{{end}}{{range .TestEmbedPatterns}}embed{{"\t"}}{{$p}}{{"\t"}}{{.}}
{{end}}{{range .XTestEmbedPatterns}}embed{{"\t"}}{{$p}}{{"\t"}}{{.}}
{{end}}{{range .Deps}}dep{{"\t"}}{{$p}}{{"\t"}}{{.}}
{{end}}' ./... >"$work/graph"
# テスト用に組み直したパッケージは "<パッケージ> [<テスト対象>.test]"、テストの実行ファイルは
# "<テスト対象>.test" と表示される。
awk -F'\t' '$1 == "package" && $2 !~ / \[|\.test$/ { print $2 }' "$work/graph" >"$work/packages"
awk -F'\t' '$1 == "embed" && $2 !~ / \[|\.test$/ { print $2 " " $3 }' "$work/graph" >"$work/embeds"

package_in_dir() {
  local path="$module"
  if [ "$1" != "." ]; then
    path="$module/$1"
  fi
  if grep -qxF -- "$path" "$work/packages"; then
    echo "$path"
  fi
}

embedding_packages() {
  local pkg pattern dir
  while read -r pkg pattern; do
    dir="${pkg#"$module"}"
    dir="${dir#/}"
    pattern="${dir:+$dir/}${pattern#all:}"
    # shellcheck disable=SC2053 # go:embed のパターンをグロブとして照合する
    if [[ $1 == $pattern || $1 == $pattern/* ]]; then
      echo "$pkg"
    fi
  done <"$work/embeds"
}

# ルートのパッケージまで遡ると無関係なファイルがすべてルートの変更になるので、手前で止める。
owning_package() {
  local dir pkg
  dir="$(dirname "$1")"
  pkg=$(package_in_dir "$dir")
  if [[ -z $pkg && ($1 != *.go || $1 == */testdata/*) ]]; then
    while [[ -z $pkg && $dir == */* ]]; do
      dir="${dir%/*}"
      pkg=$(package_in_dir "$dir")
    done
  fi
  if [[ $dir != . || $1 == *.go ]]; then
    echo "$pkg"
  fi
}

: >"$work/changed"
: >"$work/fallback"
file_count=0
while IFS= read -r -d '' file; do
  file_count=$((file_count + 1))
  case "$file" in
    go.mod | go.sum | tools/* | .github/*)
      echo "$file" >>"$work/fallback"
      continue
      ;;
  esac
  scope=dependents
  pkgs=$(embedding_packages "$file")
  if [ -z "$pkgs" ]; then
    pkgs=$(owning_package "$file")
    if [[ $file == *_test.go && $file != */testdata/* ]]; then
      scope=self
    fi
  fi
  if [ -n "$pkgs" ]; then
    printf '%s\n' "$pkgs" | sed "s|^|$scope |" >>"$work/changed"
  elif [[ $file != *.md && $file != LICENSE ]]; then
    echo "$file" >>"$work/fallback"
  fi
done <"$work/files"

total=$(wc -l <"$work/packages" | tr -d ' ')
echo "比較元: $base（merge-base $(git rev-parse --short "$merge_base")）、変更ファイル: $file_count 件"

if [ -s "$work/fallback" ]; then
  echo "全体に効く、または影響を判断できない変更があるため、全件を走らせます:"
  sed 's/^/  /' "$work/fallback"
  echo "対象: $total / $total パッケージ、除外: 0 件"
  if ! $list_only; then
    go test ./...
  fi
  exit 0
fi

awk -F'\t' '
  FILENAME == ARGV[1] {
    split($0, c, " ")
    changed[c[2]] = 1
    if (c[1] == "dependents") spreads[c[2]] = 1
    next
  }
  FILENAME == ARGV[2] {
    if ($1 != "dep") next
    sub(/ \[.*/, "", $2)
    sub(/\.test$/, "", $2)
    sub(/ \[.*/, "", $3)
    if ($3 in spreads) dependent[$2] = 1
    next
  }
  { print ($0 in changed ? "変更" : $0 in dependent ? "逆依存" : "除外") "\t" $0 }
' "$work/changed" "$work/graph" "$work/packages" >"$work/result"

selected=$(awk -F'\t' '$1 != "除外" { print $2 }' "$work/result")
excluded_count=$(grep -c '^除外' "$work/result" || true)

echo "対象: $((total - excluded_count)) / $total パッケージ"
awk -F'\t' '$1 != "除外" { print "  " $2 "（" $1 "）" }' "$work/result"
echo "除外: $excluded_count 件（変更が無く、変更したパッケージにも依存しない）"
if $list_only; then
  awk -F'\t' '$1 == "除外" { print "  " $2 }' "$work/result"
fi

if [ -z "$selected" ]; then
  echo "テストに影響する変更が無いため、走らせるテストはありません"
  exit 0
fi
if ! $list_only; then
  # shellcheck disable=SC2086 # import パスは空白を含まないので、引数に分けて渡す
  go test $selected
fi
