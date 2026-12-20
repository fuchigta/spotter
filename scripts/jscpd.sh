#!/usr/bin/env bash
# コピー＆ペーストによる重複を jscpd で測り、.jscpd.json の threshold でゲートする。
# CI の jscpd ワークフローと手元（scripts/verify.sh）で同じものを実行する。設定の根拠は
# .github/workflows/jscpd.yml の冒頭にある。
#
# threshold はラチェットなので、行の重複率が threshold を超えたとき（jscpd 自身が落とす）
# だけでなく、threshold が実測より max_slack を超えて上にあるとき（重複が減ったのに
# 引き下げ忘れたとき）も不合格にする。threshold は実測に約 0.5 ポイントの余裕を持たせて
# 置くので、許す差を 0.7 にして、コードが増えて重複率が少し薄まっただけでは落ちないようにする。
set -eu

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

max_slack=0.7

if ! command -v npx >/dev/null 2>&1; then
  echo "scripts/jscpd.sh: npx が見つかりません。Node.js を入れてください（jscpd は Go 製ではないため tools/ で固定していない）" >&2
  exit 2
fi

out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT

# --ignore は .jscpd.json の ignore を置き換えるので渡さない
npx --yes jscpd@5.4.3 --no-tips --no-colors --reporters console,json --output "$out" .

threshold=$(jq '.threshold' .jscpd.json)
percentage=$(jq '.statistics.total.percentage' "$out/jscpd-report.json")
# 実測に 0.5 ポイントを足して小数第 1 位に切り上げた値を、引き下げ先として示す
suggested=$(awk -v p="$percentage" 'BEGIN { x = (p + 0.5) * 10; c = int(x); if (c < x) c++; printf "%.1f", c / 10 }')
printf '行の重複率: %.2f%%（threshold %s、許す差 %s）\n' "$percentage" "$threshold" "$max_slack"
if awk -v t="$threshold" -v p="$percentage" -v s="$max_slack" 'BEGIN { exit !(t - p > s) }'; then
  echo "scripts/jscpd.sh: threshold が実測より $max_slack ポイントを超えて上にあります。.jscpd.json の threshold を $suggested に引き下げてください" >&2
  exit 1
fi
