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
4. 在 `site/` 运行 `npm run build` 和 `npm run check`，核对页面、文件清单、站内链接、搜索和站点地图。

## 自动发布

[CI 工作流](../.github/workflows/ci.yml)在面向 `main` 的 Pull Request 上构建和检查文档。提交合入 `main` 后，全部检查通过才会把 `site/dist/` 发布到 [GitHub Pages](https://awuqing.github.io/YiSurKit/)。

无需推送构建产物。若检查失败，线上保留上一次成功的版本。在 [Actions](https://github.com/Awuqing/YiSurKit/actions/workflows/ci.yml) 查看失败步骤。
