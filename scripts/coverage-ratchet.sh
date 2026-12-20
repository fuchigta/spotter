#!/usr/bin/env bash
# .testcoverage.yml の基準値が実測に追随しているかを確かめる（scripts/coverage.sh から使う）。
# 実測値の整数部が基準値を上回るパッケージと、基準値の無いパッケージがあれば不合格にする。
# 下回る側は go-test-coverage が見るので、ここでは見ない。
#
# 使い方: bash scripts/coverage-ratchet.sh <.testcoverage.yml> <breakdown>
#   breakdown は go-test-coverage --breakdown-file-name が書く「ファイル;文の数;通った文の数」の行
set -eu

if [ $# -ne 2 ]; then
  echo "使い方: bash scripts/coverage-ratchet.sh <.testcoverage.yml> <breakdown>" >&2
  exit 2
fi
config="$1"
breakdown="$2"

if ! grep -q -E '^[[:space:]]*- path: \^[^$]+\$[[:space:]]*$' "$config"; then
  echo "scripts/coverage-ratchet.sh: $config から override の基準値を読み取れません" >&2
  exit 2
fi
if [ ! -s "$breakdown" ]; then
  echo "scripts/coverage-ratchet.sh: $breakdown が空です" >&2
  exit 2
fi

awk -F';' -v config="$config" '
  BEGIN {
    while ((getline line < config) > 0) {
      if (match(line, /^[[:space:]]*- path: \^[^$]+\$[[:space:]]*$/)) {
        sub(/^[[:space:]]*- path: \^/, "", line)
        sub(/\$[[:space:]]*$/, "", line)
        pkg = line
      } else if (pkg != "" && match(line, /^[[:space:]]*threshold: [0-9]+[[:space:]]*$/)) {
        sub(/^[[:space:]]*threshold: /, "", line)
        threshold[pkg] = line + 0
        pkg = ""
      }
    }
  }
  {
    n = split($1, parts, "/")
    dir = parts[1]
    for (i = 2; i < n; i++) dir = dir "/" parts[i]
    total[dir] += $2
    covered[dir] += $3
  }
  END {
    failed = 0
    for (dir in total) {
      if (total[dir] == 0) continue
      actual = int(covered[dir] * 100 / total[dir])
      if (!(dir in threshold)) {
        printf "%s: 基準値がありません（実測 %d%%）。.testcoverage.yml の override に path: ^%s$ / threshold: %d を足してください\n", dir, actual, dir, actual
        failed = 1
      } else if (actual > threshold[dir]) {
        printf "%s: 実測 %d%% が基準値 %d を上回っています。.testcoverage.yml の基準値を %d に引き上げてください\n", dir, actual, threshold[dir], actual
        failed = 1
      }
    }
    exit failed
  }
' "$breakdown" | sort

status=${PIPESTATUS[0]}
if [ "$status" -ne 0 ]; then
  echo "scripts/coverage-ratchet.sh: 基準値が実測に追随していません（引き上げるコミットには Quality-Gate-Config: skip <理由> を書く）" >&2
  exit 1
fi
echo "scripts/coverage-ratchet.sh: 基準値は実測の整数部と一致しています"
