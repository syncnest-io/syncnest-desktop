import type {
  MouseEvent as ReactMouseEvent,
  PointerEvent as ReactPointerEvent,
  ReactNode,
} from 'react'
import {
  ArrowUpDown,
  ChevronRight,
  Cloud,
  CloudDownload,
  CloudUpload,
  Download,
  Eye,
  Folder,
  FolderOpen,
  Laptop,
  Plus,
  RefreshCw,
  Search,
  Settings,
  X,
  type LucideIcon,
  LockKeyhole,
} from 'lucide-react'
import type {
  Folder as SyncedFolder,
} from '../../../bindings/github.com/syncnest-io/syncnest-desktop/internal/wails'

export type ShellView = 'browser' | 'transfers' | 'settings'
export type ShellSettingsSection = 'account' | 'devices' | 'appearance' | 'sync' | 'update'
export type ShellTransferFilter = 'all' | 'upload' | 'download'

export type SettingsNavItem = {
  id: ShellSettingsSection
  group: '账户' | '应用'
  label: string
  summary: string
  keywords: string
  icon: LucideIcon
}

export const settingsNavItems: SettingsNavItem[] = [
  { id: 'account', group: '账户', label: '账号', summary: '个人资料、服务器和登录', keywords: '账号 用户 用户名 密码 服务器 登录 退出 修改密码', icon: Laptop },
  { id: 'devices', group: '账户', label: '设备会话', summary: '查看并管理已登录的设备', keywords: '设备 会话 登录 本机 其他设备 刷新 退出', icon: Laptop },
  { id: 'appearance', group: '应用', label: '浏览与外观', summary: '文件名称显示方式和菜单栏', keywords: '浏览 显示 列表 图标 隐藏文件 后缀 扩展名 紧凑 菜单栏 通用 外观', icon: Eye },
  { id: 'sync', group: '应用', label: '同步与传输', summary: '同步范围、并发和限速', keywords: '同步 隐藏文件 传输 上传 下载 并发 限速 带宽 KB', icon: Cloud },
  { id: 'update', group: '应用', label: '软件更新', summary: '版本信息、检查更新和更新日志', keywords: '更新 版本 升级 日志 GitHub 检查更新', icon: Download },
]

export const transferNavItems: Array<{ id: ShellTransferFilter; label: string; icon: LucideIcon }> = [
  { id: 'all', label: '全部', icon: ArrowUpDown },
  { id: 'upload', label: '上传', icon: CloudUpload },
  { id: 'download', label: '下载', icon: CloudDownload },
]

type AppRailProps = {
  view: ShellView
  transferActive: boolean
  updateAvailable: boolean
  onViewChange: (view: ShellView) => void
}

export function AppRail({ view, transferActive, updateAvailable, onViewChange }: AppRailProps) {
  return (
    <aside className="app-rail" onContextMenu={(event) => event.preventDefault()}>
      <div className="window-drag-region" aria-hidden="true" />
      <button className="rail-brand" type="button" onClick={() => onViewChange('browser')} title="SyncNest" aria-label="回到文件">
        <img src="/brand/syncnest-mark.png" alt="" />
      </button>
      <nav className="rail-nav" aria-label="主导航">
        <button className={`rail-button${view === 'browser' ? ' active' : ''}`} type="button" onClick={() => onViewChange('browser')} title="文件" aria-label="文件" aria-current={view === 'browser' ? 'page' : undefined}>
          <FolderOpen size={17} />
        </button>
        <button className={`rail-button${view === 'transfers' ? ' active' : ''}`} type="button" onClick={() => onViewChange('transfers')} title="传输" aria-label="传输" aria-current={view === 'transfers' ? 'page' : undefined}>
          <span className="rail-transfer-icon"><ArrowUpDown size={12} strokeWidth={2.1} /></span>
          {transferActive && <span className="rail-activity-dot" aria-hidden="true" />}
        </button>
        <button className={`rail-button${view === 'settings' ? ' active' : ''}`} type="button" onClick={() => onViewChange('settings')} title="设置" aria-label="设置" aria-current={view === 'settings' ? 'page' : undefined}>
          <Settings size={17} />
          {updateAvailable && <span className="rail-badge" aria-hidden="true" />}
        </button>
      </nav>
    </aside>
  )
}

type SettingsSidebarProps = {
  section: ShellSettingsSection
  query: string
  onQueryChange: (query: string) => void
  onSectionChange: (section: ShellSettingsSection) => void
}

export function SettingsSidebar({ section, query, onQueryChange, onSectionChange }: SettingsSidebarProps) {
  const normalizedQuery = query.trim().toLowerCase()
  const filteredItems = normalizedQuery === ''
    ? settingsNavItems
    : settingsNavItems.filter((item) => `${item.label} ${item.summary} ${item.keywords}`.toLowerCase().includes(normalizedQuery))

  return (
    <aside className="settings-nav" onContextMenu={(event) => event.preventDefault()}>
      <div className="window-drag-region" aria-hidden="true" />
      <header className="settings-nav-header"><h1>设置</h1></header>
      <div className="settings-search">
        <Search size={14} />
        <input value={query} onChange={(event) => onQueryChange(event.currentTarget.value)} placeholder="搜索设置" aria-label="搜索设置" spellCheck={false} />
        {query !== '' && <button type="button" onClick={() => onQueryChange('')} title="清除搜索" aria-label="清除搜索"><X size={12} /></button>}
      </div>
      <nav className="settings-nav-list" aria-label="设置分类">
        {(['账户', '应用'] as const).map((group) => {
          const items = filteredItems.filter((item) => item.group === group)
          if (items.length === 0) return null
          return (
            <div className="settings-nav-group" key={group}>
              <p>{group}</p>
              {items.map((item) => {
                const ItemIcon = item.icon
                return (
                  <button className={`settings-nav-item${section === item.id ? ' active' : ''}`} type="button" key={item.id} onClick={() => onSectionChange(item.id)} aria-current={section === item.id ? 'page' : undefined}>
                    <ItemIcon size={17} /><span>{item.label}</span><ChevronRight size={13} />
                  </button>
                )
              })}
            </div>
          )
        })}
        {filteredItems.length === 0 && <p className="settings-nav-empty">没有找到匹配的设置。</p>}
      </nav>
    </aside>
  )
}

type TransfersSidebarProps = {
  filter: ShellTransferFilter
  onFilterChange: (filter: ShellTransferFilter) => void
}

export function TransfersSidebar({ filter, onFilterChange }: TransfersSidebarProps) {
  return (
    <aside className="sidebar transfers-sidebar" onContextMenu={(event) => event.preventDefault()}>
      <div className="window-drag-region" aria-hidden="true" />
      <header className="sidebar-header"><h1>传输</h1></header>
      <nav className="transfers-nav-list" aria-label="传输分类">
        {transferNavItems.map((item) => {
          const ItemIcon = item.icon
          return <button className={`transfers-nav-item${filter === item.id ? ' active' : ''}`} type="button" key={item.id} onClick={() => onFilterChange(item.id)} aria-current={filter === item.id ? 'page' : undefined}><ItemIcon size={17} /><span>{item.label}</span></button>
        })}
      </nav>
    </aside>
  )
}

type BrowserSidebarProps = {
  folders: SyncedFolder[]
  orderedFolders: SyncedFolder[]
  selectedRoot: string
  loading: boolean
  adding: boolean
  mountingFolderID: string
  draggedFolderKey: string
  folderDropTarget: { key: string; after: boolean } | null
  serverConnection: 'checking' | 'online' | 'offline'
  serverConnectionTitle: string
  serverConnectionContent: ReactNode
  autoSyncError: string
  autoSyncMessage: string
  autoSyncing: boolean
  autoSyncEnabled: boolean
  folderPreferenceKey: (folder: SyncedFolder) => string
  onAddFolder: () => void
  onOpenRoot: (folder: SyncedFolder) => void
  onShowFolderMenu: (event: ReactMouseEvent, folder: SyncedFolder) => void
  onPrepareFolderReorder: (event: ReactPointerEvent, folder: SyncedFolder) => void
  onFolderClickCapture: (event: ReactMouseEvent) => void
  onWakeServer: () => void
  onAutoSyncChange: (enabled: boolean) => void
}

export function BrowserSidebar({
  folders, orderedFolders, selectedRoot, loading, adding, mountingFolderID, draggedFolderKey, folderDropTarget,
  serverConnection, serverConnectionTitle, serverConnectionContent, autoSyncError, autoSyncMessage, autoSyncing,
  autoSyncEnabled, folderPreferenceKey, onAddFolder, onOpenRoot, onShowFolderMenu, onPrepareFolderReorder,
  onWakeServer, onAutoSyncChange, onFolderClickCapture,
}: BrowserSidebarProps) {
  return (
    <aside className="sidebar" onContextMenu={(event) => event.preventDefault()}>
      <div className="window-drag-region" aria-hidden="true" />
      <header className="sidebar-header"><h1>文件</h1></header>
      <div className="source-heading"><span>同步文件夹</span><button className="icon-button subtle" type="button" onClick={onAddFolder} disabled={adding} title="添加同步文件夹" aria-label="添加同步文件夹">{adding ? <RefreshCw className="spin" size={14} /> : <Plus size={15} />}</button></div>
      <nav className="source-list" aria-label="同步文件夹列表">
        {orderedFolders.map((folder) => {
          const key = folderPreferenceKey(folder)
          return (
            <div className={`source-row${draggedFolderKey === key ? ' dragging' : ''}${folderDropTarget?.key === key ? folderDropTarget.after ? ' drop-after' : ' drop-before' : ''}`} key={key} data-folder-key={key} onPointerDown={(event) => onPrepareFolderReorder(event, folder)} onClickCapture={onFolderClickCapture}>
              <button className={`source-item${folder.mounted && folder.available ? '' : ' unmounted'}${folder.mounted && folder.available && folder.path === selectedRoot ? ' active' : ''}`} type="button" onClick={() => onOpenRoot(folder)} onContextMenu={(event) => onShowFolderMenu(event, folder)} title={folder.mounted && folder.available ? folder.path : folder.mounted ? '本地目录不可用，点击重新关联' : '未关联本地目录，点击选择目录'}>
                {folder.encrypted ? <LockKeyhole size={16} aria-label={folder.locked ? '已锁定' : '端到端加密'} /> : folder.mounted && folder.available ? <Folder size={17} fill="currentColor" strokeWidth={1.7} /> : mountingFolderID === folder.remoteFolderId ? <RefreshCw className="spin" size={16} /> : <CloudDownload size={17} strokeWidth={1.8} />}
                <span>{folder.name}{folder.mounted && !folder.available ? '（本地目录不可用）' : ''}</span>
              </button>
            </div>
          )
        })}
        {!loading && folders.length === 0 && <p className="source-empty">还没有同步文件夹</p>}
      </nav>
      <div className="sidebar-footer">
        {serverConnection === 'offline' ? <button className="connection-status offline" type="button" onClick={onWakeServer} title={`${serverConnectionTitle}，点击唤醒`} aria-label="服务器离线，点击唤醒">{serverConnectionContent}</button> : <div className={`connection-status ${serverConnection}`} title={serverConnectionTitle}>{serverConnectionContent}</div>}
        <div className="auto-sync-control" title={autoSyncError || autoSyncMessage}>
          <div className="auto-sync-copy">{autoSyncing ? <RefreshCw className="spin" size={16} /> : <Cloud size={16} />}<div><strong>自动同步</strong><span>{autoSyncMessage}</span></div></div>
          <button className={`toggle${autoSyncEnabled ? ' active' : ''}`} type="button" role="switch" aria-checked={autoSyncEnabled} aria-label="自动同步" onClick={() => onAutoSyncChange(!autoSyncEnabled)}><span /></button>
        </div>
      </div>
    </aside>
  )
}
