#!/usr/bin/env bash
# 全パッケージのテスト関数を go test -list で列挙し、名前順に <total> 個へ順番に
# 割り振って、そのうち <index> 番目（1 始まり）だけを go test ./... で走らせる。
# Windows では git を起動するテストが直列に並ぶパッケージの実行時間がジョブ時間を
# 決めるため、CI でテスト単位に分けて複数のジョブで並列に走らせるのに使う。
#
# 列挙した名前は必ずどれか 1 つの分割に入るので、全分割を合わせると go test ./...
# と同じテストが走る。同じ名前のテストが複数のパッケージにあっても、同じ分割で
# まとめて走るだけで漏れはしない。
#
# 使い方: bash scripts/test-shard.sh <index> <total>
set -euo pipefail

if [ $# -ne 2 ]; then
  echo "使い方: bash scripts/test-shard.sh <index> <total>" >&2
  exit 2
fi
index=$1
total=$2
if ! [[ $index =~ ^[1-9][0-9]*$ && $total =~ ^[1-9][0-9]*$ ]] || [ "$index" -gt "$total" ]; then
  echo "scripts/test-shard.sh: index は 1 から total までの整数で指定してください: $index / $total" >&2
  exit 2
fi

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

# ベンチマークは -bench を付けない限り走らないので、-run の対象に入れる必要がない。
listed=$(go test -list '.*' ./...)
names=$(printf '%s\n' "$listed" | grep -E '^(Test|Example|Fuzz)[^[:space:]]*$' | LC_ALL=C sort -u)
if [ -z "$names" ]; then
  echo "scripts/test-shard.sh: テストを列挙できませんでした" >&2
  exit 1
fi

selected=$(printf '%s\n' "$names" | awk -v i="$index" -v n="$total" '(NR - 1) % n == i - 1')
if [ -z "$selected" ]; then
  echo "scripts/test-shard.sh: 分割 $index/$total に割り振られたテストがありません" >&2
  exit 1
fi

echo "分割 $index/$total: $(printf '%s\n' "$selected" | wc -l | tr -d ' ') / $(printf '%s\n' "$names" | wc -l | tr -d ' ') 件のテスト関数"
go test -run "^($(printf '%s\n' "$selected" | paste -sd '|' -))\$" ./...
