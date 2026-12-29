# 官网与开发文档

[在线预览](https://awuqing.github.io/YiSurKit/) · [文档目录](../docs/README.md) · [贡献指南](../CONTRIBUTING.md)

站点直接读取仓库的中英文 README、`docs/` 和社区指南。修正文档时只改原始 Markdown。

## 本地预览

在本目录使用 Node.js 22.12 或更高版本，按锁文件安装依赖。

```sh
npm ci
npm run preview
```

打开 [本机预览](http://127.0.0.1:4173/YiSurKit/)。可用 `PORT` 指定其他端口。预览读取启动时的构建结果，修改后重新运行命令。

## 添加一篇指南

1. 在 `docs/` 新建 Markdown，用一个一级标题命名，二三级标题划分可搜索的章节。
2. 在 [catalog.mjs](catalog.mjs) 的对应分组登记路径和菜单名，给[文档目录](../docs/README.md)补上入口。引用仓库内文件时使用相对链接。
3. 如需随系统模板导出，将文件路径加入[模板清单](../server/internal/project/sources.txt)。
4. 运行 `npm run pages` 检查页面、发布清单、站内链接、搜索和站点地图。这个命令只在本地检查。

## 维护者发布

GitHub Pages 从 `gh-pages` 分支根目录提供静态文件。先将源文件合入 `main`，再从与远程一致的干净工作区执行以下命令。需要 Git、POSIX Shell 和仓库写入权限。

```sh
npm run pages -- --push
```

[发布脚本](pages.sh)使用临时索引，仅提交检查通过的静态文件。内容未变时跳过推送。若其他人先发布，先核对远程分支再重试。可在 [Actions](https://github.com/Awuqing/YiSurKit/actions) 查看部署结果。
