# Pica

[English](README.md)

Pica 是基于 [Magpie](https://github.com/yetone/magpie) 的独立维护 fork，目前主要供项目作者自用。Pica 保留 Magpie 插件生态，并继续兼容 Magpie 插件。

[`UPSTREAM.md`](UPSTREAM.md) 只记录 Pica 相对 Magpie 有意移除或迁出核心的功能。当前行为和兼容契约以 [`docs/`](docs/) 下对应的子系统说明为准。

## 基本信息

- CLI 命令：`pica`
- 配置目录：`~/.config/pica`
- 缓存目录：`~/.cache/pica`
- 网关端口：`4425`
- Web 管理端口：`4430`
- 插件生态：[magpie-community/plugins](https://github.com/magpie-community/plugins)

当前行为和兼容契约参见 [`docs/`](docs/) 下的子系统说明；[`UPSTREAM.md`](UPSTREAM.md) 只列有意移除的功能。

## 上游同步

Pica 不会自动同步 Magpie 源码。维护者会定期审阅上游改动，并按 [`UPSTREAM.md`](UPSTREAM.md) 中的策略选择性合入。

## 开发

本地 Mac 只用于编辑和审阅。测试、构建、vet、格式检查和浏览器套件都在远端按已审阅的确切提交运行，入口与命令见 [`docs/testing.md`](docs/testing.md)。Makefile 保留发布环境的打包与发布目标；它们不是本地验证入口。

## 许可证

[MIT](LICENSE)

Pica 基于 [Magpie](https://github.com/yetone/magpie)，保留其上游来源说明。Pica 与 [Apache Magpie](https://magpie.apache.org) 及 [Apache 软件基金会](https://apache.org)没有隶属关系。
