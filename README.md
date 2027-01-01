# tiled

Go 语言并发 HTTP 下载库。支持多连接分块下载、断点续传、任务暂停/恢复/删除，以及下载状态持久化。

## 特性

- **多连接分块下载**：单个任务默认使用 4 个并发连接，按 4MB block / 512KB piece 切分下载；服务器不支持 `Range` 时自动回退单流
- **并发任务调度**：`ConcurrentTasks` 控制同时下载的任务数，超出部分排队等待
- **暂停 / 恢复 / 删除**：运行中的任务可随时暂停；恢复时从未完成的 piece 续传
- **状态持久化与重启续传**：下载进度落盘到 `<SaveDir>/.tiled/<urlhash>.json`，进程重启后对同一 URL 再次 `AddTask` 即自动续传
- **文件冲突策略**：重命名 / 覆盖 / 跳过 / 同尺寸跳过
- **重试**：失败自动重试（可配置次数，`0` 表示无限重试，带退避）
- **代理**：支持 HTTP/HTTPS/SOCKS5 代理与 `NO_PROXY` 排除规则
- **任务分组**：按组配置保存目录、请求头等，支持按组等待

## 安装

```bash
go get github.com/icefed/tiled
```

要求 Go 1.22+。

## 快速开始

```go
package main

import (
	"log"

	"github.com/icefed/tools/pkg/tiled"
)

func main() {
	tm := tiled.NewTiled()
	defer tm.Stop()

	if err := tm.AddTask("https://example.com/big-file.zip"); err != nil {
		log.Fatal(err)
	}
	tm.WaitAll()
}
```

默认行为：保存到当前目录，同时下载任务数 = CPU 核数 × 2，单任务 4 连接，同名文件自动重命名（如 `test.txt` → `test(1).txt`）。

## 自定义配置

```go
tm := tiled.NewTiledWithConfig(&tiled.Config{
	ConcurrentTasks:    8,                            // 同时下载的任务数
	ConnectionsPerTask: 8,                            // 单任务并发连接数（需服务器支持 Range）
	SaveDir:            "/data/downloads",            // 保存目录
	FileConflictAction: tiled.ActionSkipSameSize,     // 同名同尺寸跳过，否则覆盖
	ErrorRetryTimes:    3,                            // 失败重试次数，0 为无限重试
	ProgressBar:        &showBar,                     // 是否打印进度条
})
```

### 文件冲突策略

| 值 | 行为 |
|---|---|
| `ActionRenewName` | 重命名，`test.txt` → `test(1).txt`（默认） |
| `ActionOverwrite` | 覆盖已有文件 |
| `ActionSkip` | 跳过任务 |
| `ActionSkipSameSize` | 同名且尺寸相同则跳过，否则覆盖 |

## 任务管理

每个任务由 URL 的 SHA256 标识，可通过 `tiled.TaskID(url)` 获取。

```go
id, _ := tm.AddTask("https://example.com/file.zip") // AddTask 返回 error，用 TaskID(url) 取 id

// 查询任务快照
for _, s := range tm.Tasks() {
	log.Printf("%s %s %d%% %d B/s", s.ID, s.Status, s.Progress, s.Speed)
}

tm.PauseTask(id)              // 暂停（等待中或下载中均可）
tm.ResumeTask(id)             // 恢复，从未完成的 piece 续传
tm.DeleteTask(id, true)       // 删除任务；removeFile=true 时连带删除本地文件和状态文件
```

任务状态：

```
None / Waiting / Running / Paused / Error / Stopping / Stopped / Finished
```

### 断点续传（跨进程重启）

下载状态持久化在 `<SaveDir>/.tiled/<urlhash>.json`，每个 block（4MB）完成即落盘一次，下载成功后自动删除状态文件。进程重启后对同一 URL 再次调用 `AddTask`，会自动检测状态文件、校验本地文件完整性并续传：

```go
// 上次进程退出时 file.zip 下载到 60%，本次直接续传剩余部分
tm.AddTask("https://example.com/file.zip")
tm.WaitAll()
```

说明：

- 本地文件尺寸校验失败（被改动/截断）时自动全量重下
- 不支持 `Range` 的下载不做持久化（无法续传）
- 暂停中的任务不参与 `WaitAll` 等待

## 任务选项

```go
tm.AddTask("https://example.com/file.zip",
	tiled.WithFilename("custom-name.zip"),                  // 指定保存文件名
	tiled.WithGroup("mirrors"),                             // 归入任务分组
	tiled.WithRequestOptions(&tiled.RequestOptions{         // 自定义请求头等
		Headers: map[string]string{"Referer": "https://example.com"},
	}),
)
```

## 任务分组

```go
tm.AddGroup("mirrors", &tiled.GroupConfig{
	SaveDir:        "/data/mirrors",
	RequestOptions: &tiled.RequestOptions{Headers: map[string]string{"Authorization": "Bearer xxx"}},
})

tm.AddTask(url, tiled.WithGroup("mirrors"))
tm.WaitGroup("mirrors", tiled.DefaultIdleTimeout) // 只等待该组任务
```

## 代理

默认读取环境变量（`HTTP_PROXY` / `HTTPS_PROXY` / `ALL_PROXY` / `NO_PROXY`）。也可显式配置：

```go
tm := tiled.NewTiledWithConfig(&tiled.Config{
	HTTPConfig: tiled.HTTPConfig{
		Proxy: &tiled.ProxyConfig{
			Scheme:  "http",
			Address: "127.0.0.1:8080",
			Auth:    &tiled.Auth{Username: "u", Password: "p"}, // 可选
		},
	},
})
```

`NO_PROXY` 排除规则通过环境变量设置（`httpproxy` 语义），显式配置 `ProxyConfig` 时优先于环境变量。

## 等待与停止

```go
tm.WaitAll()                                    // 等待全部完成
tm.WaitAllWithIdleTimeout(5 * time.Second)      // 空闲超过 5s 即返回
tm.WaitGroup("mirrors", tiled.DefaultIdleTimeout)

tm.Stop() // 停止调度器并丢弃队列中的任务，建议 defer 调用
```

## 项目结构

```
tiled.go        调度器：任务队列、并发槽位、暂停/恢复/删除、等待
task.go         单任务生命周期：分块分配、多连接下载 worker、状态持久化
pool.go         内置 worker pool（condvar 事件驱动，无忙轮询）
http.go         HTTP 层：预检（HEAD/GET）、Range 请求、Content-Disposition、gzip
proxy.go        代理配置与环境变量解析
config.go       Config / GroupConfig / 文件冲突策略
pkg/bitset      piece 位图（并发安全，支持序列化）
pkg/path        文件存在性检查与重命名策略
```

## License

MIT
