# Pica 的 Magpie 同步记录

Pica 独立维护，`origin` 指向 [roiding/Pica](https://github.com/roiding/Pica)。
上游是 [yetone/magpie](https://github.com/yetone/magpie) 的 `main`，不经个人 fork，不合并上游历史。

## 同步记录

每次审阅完一批改动后，在下方末尾追加一行：日期、上游完整提交哈希、采纳及跳过的内容。
最后一行是**已审阅到的位置**，不代表 Pica 包含此前的所有改动。暂缓的改动记下原比较区间和路径，方便补取。

```text
2026-12-15 cff339b9907eee3372338f26242f569a695db7c4 首次完整导入，保留 LICENSE 和 THIRD_PARTY_NOTICES。
```

首次导入的 14,423 个文件对应 Git 树 `92f33744c650c5776469db11a15c7d10344082bf`（不含本文件）。

## 选择性同步

在 Pica 根目录、工作区干净时执行。临时仓库只取两个端点，查看具体差异时才下载文件内容。

```sh
base=$(awk '/^[0-9]{4}-[0-9]{2}-[0-9]{2} / {sha=$2} END {print sha}' UPSTREAM.md)
tmp=$(mktemp -d)
git init -q --bare "$tmp"
git -C "$tmp" remote add magpie https://github.com/yetone/magpie.git
git -C "$tmp" fetch --depth=1 --no-tags --filter=blob:none magpie \
  "${base}:refs/pica/base" refs/heads/main:refs/pica/tip
git -C "$tmp" rev-parse refs/pica/tip
git -C "$tmp" diff --no-renames --name-status refs/pica/base refs/pica/tip
```

若有更新，先看清单，再把下例的 `internal/gateway/` 换成要采用的具体文件或目录。检查跨目录依赖，避免恢复 Pica 已删的功能。

```sh
git -C "$tmp" diff --binary refs/pica/base refs/pica/tip -- internal/gateway/ > "$tmp/selected.patch"
git apply --check "$tmp/selected.patch"
less "$tmp/selected.patch"
```

检查通过且确认需要时，执行 `git apply "$tmp/selected.patch"`。有冲突则手工移植，不整目录覆盖。
核对 `git diff` 和新增文件，验证受影响的功能；全部审阅完再用上面输出的 `tip` 哈希追加记录。
最后删除本次创建的临时目录。不要直接对 Magpie 执行 `git pull`。
