# SyncNest Desktop

SyncNest 是一个基于 Wails v3、Go 和 React 的桌面文件夹同步客户端。目前实现的是第一阶段的本地文件夹管理：

- 使用系统原生目录选择器添加文件夹
- 显示已添加文件夹的名称、路径和状态
- 使用 SQLite 保存已添加文件夹和文件元数据，重启应用后仍然保留
- 实时监听新增、修改、重命名和删除，并增量更新本地索引
- 避免重复添加同一路径
- 按名称或路径搜索
- 使用 Wails v3 内置更新器自动检查、下载、校验并安装更新

添加文件夹时会调用 SyncNest Server 的 `DesktopService/AddFolder` 接口，并在远端创建成功后建立本地索引。文件上传和持续远端同步尚未实现，界面仍会明确显示为“本地模式”。软件更新来自本仓库的 GitHub Releases，每 6 小时自动检查一次，也可以从侧边栏手动检查。

## 开发

需要 Go 1.26+、Node.js 20+ 和 Wails v3 CLI。

```bash
git submodule update --init --recursive
cd frontend
npm install
cd ..
wails3 dev
```

`proto/` 属于当前项目，公共 Protobuf 定义来自 `proto/syncnest/` 下的
`syncnest-proto` submodule；桌面端协议位于
`proto/syncnest/desktop/v1/<module>/`。更新 submodule 后运行 `buf generate`
重新生成 `pkg/proto/` 中的 Go/ConnectRPC 代码。

## 验证

```bash
cd frontend && npm run build
cd .. && go test ./...
```

生产环境的本地索引保存在系统用户配置目录下的 `SyncNest/syncnest.db`。通过 `task dev`
启动时，调试数据保存在仓库内的 `testdata/dev/syncnest.db`，可使用 `task dev:reset` 清空。
也可以通过 `SYNCNEST_DATA_DIR` 自定义数据目录。首次启动会自动导入同一目录内的旧版
`folders.json`，原文件会保留作为迁移备份。

连接 SyncNest Server 时默认使用 `http://127.0.0.1:8081`。应用启动后可使用
SyncNest Server 的用户名和密码登录；访问令牌只保存在内存中，刷新令牌保存在
操作系统安全存储（macOS 钥匙串、Windows 凭据管理器或 Linux Secret Service）中。
开发环境仍可通过 `SYNCNEST_SERVER_URL` 覆盖服务器地址，并通过
`SYNCNEST_ACCESS_TOKEN` 提供 Bearer access token 以跳过登录界面。

## 发布更新

构建时通过 `APP_VERSION` 设置版本号，版本号需要与 GitHub Release 标签一致：

```bash
wails3 build APP_VERSION=0.2.0
```

Release 标签可以使用 `v0.2.0` 或 `0.2.0`。上传的资产名必须同时包含平台和架构，例如：

- `syncnest-darwin-arm64.zip`
- `syncnest-windows-amd64.exe`
- `syncnest-linux-amd64.tar.gz`

同一个 Release 必须包含 `SHA256SUMS`，每行使用标准的 `sha256  filename` 格式。Wails 更新器会在替换程序前校验下载文件；macOS 资产应把签名后的 `.app` 打包到 zip 中。
