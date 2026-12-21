# Pica

[简体中文](README.zh-CN.md)

Pica is an independently maintained fork of [Magpie](https://github.com/yetone/magpie), currently maintained for the author's own use. It preserves the Magpie plugin ecosystem and remains compatible with Magpie plugins.

[`UPSTREAM.md`](UPSTREAM.md) records functionality intentionally removed from Pica's Magpie base. Current behavior and compatibility contracts are documented in the relevant subsystem references under [`docs/`](docs/).

## Facts

- CLI command: `pica`
- Configuration directory: `~/.config/pica`
- Cache directory: `~/.cache/pica`
- Gateway port: `4425`
- Web admin port: `4430`
- Plugin ecosystem: [magpie-community/plugins](https://github.com/magpie-community/plugins)

For current behavior and compatibility contracts, see the documents under [`docs/`](docs/); [`UPSTREAM.md`](UPSTREAM.md) lists intentional removals.

## Upstream sync

Pica does not automatically sync Magpie source code. Maintainers periodically review upstream changes and selectively merge them according to [`UPSTREAM.md`](UPSTREAM.md).

## Development

The local Mac is for editing and review only. Tests, builds, vet, formatting checks, and browser suites run remotely at exact reviewed commits; see [`docs/testing.md`](docs/testing.md) for the runners and commands. The Makefile keeps packaging and release targets for release environments; they are not local validation paths.

## License

[MIT](LICENSE)

Pica is based on [Magpie](https://github.com/yetone/magpie) and keeps its upstream attribution. Pica is not affiliated with [Apache Magpie](https://magpie.apache.org) or the [Apache Software Foundation](https://apache.org).
