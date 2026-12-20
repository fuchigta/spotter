#!/usr/bin/env bash
# リリースのタグ（refs/tags/v*）を push する前に、タグが指すコミットで main への push の
# ワークフローがすべて成功していることを確かめる（.githooks/pre-push から使う）。
# release ワークフローも入口で CI を通すが、そこで落ちるとタグが公開されたまま残るため、
# タグを外に出す前に止める。
#
# 標準入力は pre-push フックと同じ「<local ref> <local sha> <remote ref> <remote sha>」の行。
# タグ以外の ref とタグの削除は見ない。
#
# 合否に使うワークフローは、push と pull_request で動くもの（vulncheck は脆弱性データベースの
# 更新で結果が変わるため含めない）。名前は各ワークフローの name と一致させる。
set -eu

required=(CI jscpd mutation)

zero=0000000000000000000000000000000000000000
tags=()
while read -r local_ref local_sha _remote_ref _remote_sha; do
  case "$local_ref" in
    refs/tags/v*) ;;
    *) continue ;;
  esac
  if [ "$local_sha" = "$zero" ]; then
    continue
  fi
  tags+=("$local_ref $local_sha")
done

if [ ${#tags[@]} -eq 0 ]; then
  exit 0
fi

if ! command -v gh >/dev/null 2>&1; then
  echo "scripts/check-tag-ci.sh: タグの CI を確かめるのに gh が要ります。gh を入れて gh auth login してから push し直してください" >&2
  exit 1
fi

failed=0
for entry in "${tags[@]}"; do
  ref="${entry% *}"
  sha="${entry#* }"
  commit=$(git rev-parse "$sha^{commit}")
  if ! runs=$(gh run list --commit "$commit" --event push --limit 100 \
    --json workflowName,status,conclusion,createdAt); then
    echo "scripts/check-tag-ci.sh: $ref（$commit）のワークフローの結果を取得できませんでした" >&2
    failed=1
    continue
  fi
  for name in "${required[@]}"; do
    # 同じワークフローが複数回動いていれば最新のものを見る
    state=$(jq -r --arg name "$name" '
      [.[] | select(.workflowName == $name)] | sort_by(.createdAt) | last
      | if . == null then "見つからない" elif .status != "completed" then "実行中（\(.status)）"
        else .conclusion end
    ' <<<"$runs")
    if [ "$state" != "success" ]; then
      echo "scripts/check-tag-ci.sh: $ref（$commit）の $name が成功していません: $state" >&2
      failed=1
    fi
  done
done

if [ "$failed" -ne 0 ]; then
  echo "scripts/check-tag-ci.sh: CI が成功したコミットにだけタグを打ってください。直してから main に push し、CI の成功を確かめてからタグを打ち直す" >&2
  exit 1
fi
echo "scripts/check-tag-ci.sh: タグのコミットで ${required[*]} が成功しています"
