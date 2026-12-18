---
title: 教学与 Game Jam
description: 准备一堂课或一场 Game Jam，最后产出可玩的 Web 构建。
group: 快速开始
order: 16
---

课堂或 Game Jam 需要一条能在预先准备的机器上运行、最后产出可玩的 Web 构建的路径。固定模板使用的 Go 和 NSGo 版本，让每位学生使用独立目录，并在本地和 CI 中运行相同的 `go tool nsgo` 命令。

## 准备实验室镜像

安装兼容性表中列出的 Go 版本和当前 NSGo 版本。联网时先创建一个项目，让 Go 把游戏模块和 `game` 工具下载到模块缓存；把 `latest` 换成课程固定的游戏层版本：

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template starter starter-demo
cd starter-demo
go tool nsgo test ./...
```

把模块和构建缓存复制到实验室镜像，或在每台机器上运行相同命令预热缓存。缓存完整后可以关闭代理运行：

```sh
export GOPROXY=off
export GOFLAGS=-mod=mod
go tool nsgo test ./...
```

首次下载、新 Go 工具链、新模板版本和外部服务仍需要网络。不要把个人 API 密钥放进镜像。共享机器上给每位学生独立项目目录以及独立的 `.game` 或 `.nsgo` 缓存。

## 选择范围

单节课从 `starter` 开始。`platformer2d`、`puzzle2d`、`cards2d` 和 `visualnovel` 适合周末完成一次机制和少量美术修改。`rpg2d`、`rts2d`、`shmup2d` 与 3D 模板需要更多内容，适合团队项目。[模板](templates.md) 页面列出每个模板的操作、文件和测试入口。

## 48 小时流程

1. **第一小时**。创建项目、运行测试并启动 `go tool nsgo dev`。修改一个 YAML 数据值和一行 Go，让每位学生都看到编辑-运行循环。
2. **第一天**。保持第一个可玩场景很小。使用占位精灵和声音，每次完成修改就提交，并在添加新机制前运行 `go tool nsgo test ./...`。
3. **第二天**。加入菜单、一个完整关卡和确定性测试。用[测试游戏](testing.md)中的 `nsgotest`、回放和黄金图像检查。
4. **发布**。构建 Web 导出，用本地静态服务器打开导出目录；能正常运行后，把 `nsgo build` 写在发布目录中的 `.zip` 上传到 itch.io：

```sh
go tool nsgo check
go tool nsgo build -target web
python3 -m http.server -d dist/<name>-<version>-web 8000
```

在 `http://localhost:8000` 打开导出页面，并在无痕窗口中试用。Web 游戏需要点击或触摸后才能播放声音。根据活动网络和 itch.io 上传限制控制首场景及下载资源的大小。

## 组织者清单

- 固定 starter 项目中的 Go、NSGo 和游戏层版本。
- 每位学生或团队使用独立项目、可写目录和无共享凭据。
- 预热模块缓存，并在断网测试机上验证 `GOPROXY=off`。
- 活动前安装浏览器、文本编辑器和目标平台工具。
- 准备一个可用的 Web zip 和静态服务器命令，以应对上传失败。
- 要求每个团队提交前运行 `go tool nsgo test ./...` 和 `go tool nsgo check`。
- 收集项目源代码、`game.yaml`、`nsgo.yaml` 和 Web 发布 zip。

第一个项目见[快速开始](getting-started.md)，结构化课程见[教程](tutorial.md)，签名平台发布见[构建与发布](shipping.md)。
