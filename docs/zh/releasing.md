# 发布

这份检查清单列出发布 `github.com/nsgo-dev/game` 的 `vX.Y.Z`（或预发布版本 `vX.Y.Z-rc.N`）所需的全部步骤。

## 1. 核查稳定性、包移动与 NSGo 升级

在更新版本号之前，先确认本次发布中的所有变更都符合[API 稳定性](stability.md)政策：

- **晋升为稳定包**：更新 `docs/en/stability.md` 和 `docs/zh/stability.md` 中对应行的状态，移除包文档注释开头的 `is experimental:` 说明（`TestStabilityTable` 会同时检查这两项），确认该包已有指南且仅依赖稳定包，并在 `.github/changelog.d/` 片段中记录此次晋升。
- **包路径移动**：实验性包移动必须在 `### Changed` 下写明旧路径和新路径，并在 `internal/repocheck/api-moves.yaml` 中记录；稳定包移动必须将旧导入路径作为以 `Deprecated:` 开头的转发包至少保留一个次版本。
- **NSGo 升级**：如果提高最低 NSGo 版本导致稳定包签名发生变化，在 Go 允许时通过弃用的类型别名或包装器保持兼容，并在 `### Changed` 下列出每一个受影响的包和标识符。同步保持 `README.md`、`.github/readme/README.*.md` 与模板 `go.mod.tmpl` 中的最低 Go 和 NSGo 版本一致。

## 2. 统一更新发布版本引用

在仓库根目录运行：

```sh
go run ./tools/changelog bump X.Y.Z
```

`bump` 会校验 `X.Y.Z`（或 `X.Y.Z-suffix`），并在写入磁盘前先在内存中规划所有改写（任何文件失败都不会留下半成品），统一更新：

- `README.md`（兼容性表格行）
- `.github/readme/README.*.md`（所有本地化 README 的兼容性表格行）
- `apps/editor/nsgo.yaml`（`version:` 字段）
- `apps/launcher/nsgo.yaml`（`version:` 字段）
- 所有 `template/**/go.mod.tmpl` 与 `internal/gamecli/_templates/projects/*/go.mod.tmpl`（`github.com/nsgo-dev/game` 固定版本，将开发期的伪版本替换为 `vX.Y.Z`）

以下两处刻意不写死发布版本号，不由 `bump` 修改：

- `docs/en/index.md` 与 `docs/zh/index.md` 跟随 `main`，不写版本号。
- `apps/website/` 在构建时从仓库最高的 `vX.Y.Z` Git 标签推导 `__RELEASE_VERSION__`（`apps/website/plugins/release.ts`），并在正式版发布后由 `release.yml` 自动重新部署网站。

运行 `bump` 后审查 `git diff`；如果模块版本有变化，按需同步模板的 `go.sum`。

## 3. 合并变更日志片段并校验

1. 确认每项用户可见变更在 `.github/changelog.d/` 下都有合法片段：

   ```sh
   go run ./tools/changelog check
   ```

2. 将全部片段合并到 `CHANGELOG.md` 并切出版本章节：

   ```sh
   go run ./tools/changelog release X.Y.Z
   ```

   （`go run ./tools/changelog collect` 仅把片段合并进 `## Unreleased`，不切分版本。）

3. 审阅 `CHANGELOG.md` 中新生成的章节（核对 `### Changed`、`### Deprecated`、`### Removed`、移动过的实验性包路径，以及受 NSGo 升级影响的稳定包标识符）。
4. 验证发布日志状态完整（`.github/changelog.d/` 中无残留片段、`## Unreleased` 为空，且 `X.Y.Z` 章节非空）：

   ```sh
   go run ./tools/changelog verify-release X.Y.Z
   ```

## 4. 本地运行检查与测试

在仓库根目录运行：

```sh
gofmt -l .
go tool nsgo check -target macos,windows,linux,android,web
go tool nsgo test ./...
```

在安装 Xcode 的 macOS 上再运行 `go tool nsgo check -target ios,ios_simulator`。若改动了文档或网站，再运行 `bun run --cwd apps/website test` 与 `bun run --cwd apps/website build`。

## 5. 合并并推送发布标签

将发布拉取请求合并到 `main`，确认合并后没有新片段进入 `.github/changelog.d/`，然后打标签并推送 `vX.Y.Z`：

```sh
git tag vX.Y.Z
git push origin vX.Y.Z
```

推送 `v*` 标签后会触发 `.github/workflows/release.yml`，自动完成：

1. 运行 `go run ./tools/changelog check` 与 `verify-release`，使用 `tools/changelog notes` 提取发布说明（控制在 GitHub 正文字数限制内），并附上与上一标签对比的 `apidiffcheck` 报告。
2. 在 Linux、macOS、Windows 上运行完整的 `go tool nsgo test ./...` 矩阵，并对所有构建目标（含 iOS）运行 `go tool nsgo check`。
3. 检查每个模板的 `go.mod.tmpl` 都固定为已发布的语义化版本（不含伪版本），且可通过 `proxy.golang.org` 与 `sum.golang.org` 解析。
4. 构建、签名、公证（macOS）并扫描（`internal/pkgscan`）NSGo Game Editor 安装包与带签名的更新 appcast。
5. 发布 GitHub Release，对正式版触发 `main` 上的 `website.yml` 重新部署，并在发布后针对公共 Go 模块代理对所有模板执行 `game new` 冒烟测试。
