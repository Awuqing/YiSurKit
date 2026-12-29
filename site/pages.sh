#!/bin/sh
# 仅发布通过检查的站点文件，不切换当前分支或改动工作区索引。
set -eu
cd "$(dirname "$0")"
case "$#:${1:-}" in
  0:|1:--push) ;;
  *) echo '用法：npm run pages [-- --push]' >&2; exit 2 ;;
esac

npm run build
npm run check
if [ "$#" -eq 0 ]; then
  echo '预检通过，尚未发布。'
  exit 0
fi

fail() { echo "$1" >&2; exit 1; }
[ "$(git branch --show-current)" = main ] || fail '请从 main 分支发布。'
[ -z "$(git status --porcelain --untracked-files=normal)" ] || fail '请先提交改动，确认工作区干净。'
for url in "$(git remote get-url origin)" "$(git remote get-url --push origin)"; do
  case "${url%.git}" in
    https://github.com/Awuqing/YiSurKit|git@github.com:Awuqing/YiSurKit) ;;
    *) fail '仅支持从 Awuqing/YiSurKit 发布官网。' ;;
  esac
done

source_id=$(git rev-parse HEAD)
remote=$(git ls-remote origin refs/heads/main refs/heads/gh-pages)
[ "$(echo "$remote" | awk '$2=="refs/heads/main"{print $1}')" = "$source_id" ] ||
  fail '本地 HEAD 与远程 main 不同，请先同步。'
parent=$(echo "$remote" | awk '$2=="refs/heads/gh-pages"{print $1}')
set --
if [ -n "$parent" ]; then
  git fetch --no-tags origin refs/heads/gh-pages
  git cat-file -e "$parent:.nojekyll" || fail '远端分支不是预期的站点，请人工检查。'
  set -- -p "$parent"
fi

# 空索引保证旧页面移除后不会残留。文件名由检查器的精确清单提供。
tmp=$(mktemp -d "${TMPDIR:-$PWD/node_modules}/kit-pages.XXXXXXXX")
trap 'rm -f "$tmp/index" "$tmp/paths"; rmdir "$tmp"' EXIT
node check.mjs --paths > "$tmp/paths"
gitdir=$(git rev-parse --absolute-git-dir)
tree=$(
  cd dist
  export GIT_DIR="$gitdir" GIT_WORK_TREE="$PWD" GIT_INDEX_FILE="$tmp/index"
  git read-tree --empty
  git update-index --add --stdin < "$tmp/paths"
  git write-tree
)
if [ -n "$parent" ] && [ "$tree" = "$(git rev-parse "$parent^{tree}")" ]; then
  echo '官网已是最新内容。'
  exit 0
fi
commit=$(git commit-tree "$tree" "$@" -m "docs(pages): 发布官网和开发文档" -m "Source: $source_id")
git push origin "$commit:refs/heads/gh-pages"
