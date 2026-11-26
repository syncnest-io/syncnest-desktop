import { type MouseEvent as ReactMouseEvent, useEffect, useMemo, useRef, useState } from 'react'
import {
  ArrowLeft,
  CheckCircle2,
  ChevronRight,
  Cloud,
  Eye,
  File,
  FileArchive,
  FileCode2,
  FileImage,
  FileText,
  Folder,
  FolderOpen,
  Grid2X2,
  Info,
  List,
  Pencil,
  Plus,
  RefreshCw,
  Rows3,
  Search,
  Settings,
  Trash2,
  X,
} from 'lucide-react'
import { FolderService, UpdateService } from '../bindings/github.com/syncnest-io/syncnest-desktop/internal/services'
import type {
  DirectoryEntry,
  FileDetails,
  Folder as SyncedFolder,
  UpdateStatus,
} from '../bindings/github.com/syncnest-io/syncnest-desktop/internal/services/models'

type ViewMode = 'list' | 'grid'
type AppView = 'browser' | 'settings'
type EntryContextMenu = { entry: DirectoryEntry; x: number; y: number }
type FolderContextMenu = { folder: SyncedFolder; x: number; y: number }

const preferences = {
  viewMode: 'syncnest.viewMode',
  showHiddenFiles: 'syncnest.showHiddenFiles',
  compactList: 'syncnest.compactList',
} as const

function storedBoolean(key: string, fallback: boolean) {
  const value = window.localStorage.getItem(key)
  return value === null ? fallback : value === 'true'
}

function compactPath(path: string) {
  const homeMatch = path.match(/^\/Users\/[^/]+/)
  return homeMatch ? path.replace(homeMatch[0], '~') : path
}

function formatSize(size: number) {
  if (size < 1024) return `${size} B`
  if (size < 1024 ** 2) return `${(size / 1024).toFixed(size < 10 * 1024 ? 1 : 0)} KB`
  if (size < 1024 ** 3) return `${(size / 1024 ** 2).toFixed(size < 10 * 1024 ** 2 ? 1 : 0)} MB`
  return `${(size / 1024 ** 3).toFixed(1)} GB`
}

function formatDate(value: string) {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '—'
  return new Intl.DateTimeFormat('zh-CN', {
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  }).format(date)
}

function formatFullDate(value: string) {
  if (!value) return '不可用'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '不可用'
  return new Intl.DateTimeFormat('zh-CN', {
    dateStyle: 'medium',
    timeStyle: 'medium',
  }).format(date)
}

function syncStatusLabel(status: string) {
  const labels: Record<string, string> = {
    pending: '待同步',
    synced: '已同步',
    syncing: '同步中',
    deleted: '已删除',
    error: '同步失败',
  }
  return labels[status] ?? status
}

function fileExtension(name: string) {
  const dot = name.lastIndexOf('.')
  return dot > 0 ? name.slice(dot + 1).toLocaleLowerCase() : ''
}

function fileKind(entry: DirectoryEntry) {
  if (entry.isDirectory) return '文件夹'
  const extension = fileExtension(entry.name)
  return extension ? `${extension.toLocaleUpperCase()} 文件` : '文件'
}

function EntryIcon({ entry, size }: { entry: DirectoryEntry; size: number }) {
  if (entry.isDirectory) return <Folder size={size} fill="currentColor" strokeWidth={1.6} />

  const extension = fileExtension(entry.name)
  if (['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'heic'].includes(extension)) {
    return <FileImage size={size} strokeWidth={1.55} />
  }
  if (['zip', 'rar', '7z', 'tar', 'gz'].includes(extension)) {
    return <FileArchive size={size} strokeWidth={1.55} />
  }
  if (['go', 'ts', 'tsx', 'js', 'jsx', 'json', 'html', 'css', 'sh', 'py'].includes(extension)) {
    return <FileCode2 size={size} strokeWidth={1.55} />
  }
  if (['md', 'txt', 'pdf', 'doc', 'docx', 'rtf'].includes(extension)) {
    return <FileText size={size} strokeWidth={1.55} />
  }
  return <File size={size} strokeWidth={1.55} />
}

function createBreadcrumbs(root: SyncedFolder | undefined, currentPath: string) {
  if (!root) return []
  const separator = root.path.includes('\\') ? '\\' : '/'
  const cleanRoot = root.path.replace(/[\\/]+$/, '')
  const cleanCurrent = currentPath.replace(/[\\/]+$/, '')
  const crumbs = [{ name: root.name, path: root.path }]

  if (cleanCurrent === cleanRoot || !cleanCurrent.startsWith(`${cleanRoot}${separator}`)) {
    return crumbs
  }

  let nextPath = cleanRoot
  const relativeSegments = cleanCurrent.slice(cleanRoot.length + 1).split(/[\\/]/).filter(Boolean)
  for (const segment of relativeSegments) {
    nextPath += `${separator}${segment}`
    crumbs.push({ name: segment, path: nextPath })
  }
  return crumbs
}

function App() {
  const detailsRequest = useRef(0)
  const [appView, setAppView] = useState<AppView>('browser')
  const [folders, setFolders] = useState<SyncedFolder[]>([])
  const [selectedRoot, setSelectedRoot] = useState('')
  const [currentPath, setCurrentPath] = useState('')
  const [entries, setEntries] = useState<DirectoryEntry[]>([])
  const [selectedEntryPath, setSelectedEntryPath] = useState('')
  const [query, setQuery] = useState('')
  const [viewMode, setViewMode] = useState<ViewMode>(() => (
    window.localStorage.getItem(preferences.viewMode) === 'grid' ? 'grid' : 'list'
  ))
  const [showHiddenFiles, setShowHiddenFiles] = useState(() => (
    storedBoolean(preferences.showHiddenFiles, false)
  ))
  const [compactList, setCompactList] = useState(() => (
    storedBoolean(preferences.compactList, false)
  ))
  const [loading, setLoading] = useState(true)
  const [browserLoading, setBrowserLoading] = useState(false)
  const [adding, setAdding] = useState(false)
  const [folderPendingRemoval, setFolderPendingRemoval] = useState<SyncedFolder | null>(null)
  const [folderContextMenu, setFolderContextMenu] = useState<FolderContextMenu | null>(null)
  const [folderPendingRename, setFolderPendingRename] = useState<SyncedFolder | null>(null)
  const [folderAlias, setFolderAlias] = useState('')
  const [renamingFolder, setRenamingFolder] = useState(false)
  const [renameError, setRenameError] = useState('')
  const [removing, setRemoving] = useState(false)
  const [removeError, setRemoveError] = useState('')
  const [error, setError] = useState('')
  const [browserError, setBrowserError] = useState('')
  const [reloadKey, setReloadKey] = useState(0)
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null)
  const [checkingUpdate, setCheckingUpdate] = useState(false)
  const [updateError, setUpdateError] = useState('')
  const [entryContextMenu, setEntryContextMenu] = useState<EntryContextMenu | null>(null)
  const [detailsTarget, setDetailsTarget] = useState<DirectoryEntry | null>(null)
  const [fileDetails, setFileDetails] = useState<FileDetails | null>(null)
  const [detailsLoading, setDetailsLoading] = useState(false)
  const [detailsError, setDetailsError] = useState('')
  const [entryPendingDeletion, setEntryPendingDeletion] = useState<DirectoryEntry | null>(null)
  const [deletingEntry, setDeletingEntry] = useState(false)
  const [deleteEntryError, setDeleteEntryError] = useState('')

  const loadFolders = async () => {
    try {
      setError('')
      const result = (await FolderService.ListFolders()) ?? []
      setFolders(result)
      const selection = result.find((folder) => folder.path === selectedRoot) ?? result[0]
      if (selection && selection.path !== selectedRoot) {
        setSelectedRoot(selection.path)
        setCurrentPath(selection.path)
      }
      if (!selection) {
        setSelectedRoot('')
        setCurrentPath('')
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '无法读取文件夹列表')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    void loadFolders()
    void UpdateService.GetStatus().then(setUpdateStatus).catch(() => undefined)
  }, [])

  useEffect(() => {
    window.localStorage.setItem(preferences.viewMode, viewMode)
  }, [viewMode])

  useEffect(() => {
    window.localStorage.setItem(preferences.showHiddenFiles, String(showHiddenFiles))
  }, [showHiddenFiles])

  useEffect(() => {
    window.localStorage.setItem(preferences.compactList, String(compactList))
  }, [compactList])

  useEffect(() => {
    if (!folderPendingRemoval && !folderPendingRename) return
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      if (folderPendingRemoval && !removing) setFolderPendingRemoval(null)
      if (folderPendingRename && !renamingFolder) setFolderPendingRename(null)
    }
    window.addEventListener('keydown', closeOnEscape)
    return () => window.removeEventListener('keydown', closeOnEscape)
  }, [folderPendingRemoval, folderPendingRename, removing, renamingFolder])

  useEffect(() => {
    if (!entryContextMenu && !folderContextMenu) return
    const closeMenu = () => {
      setEntryContextMenu(null)
      setFolderContextMenu(null)
    }
    const closeMenuOnEscape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') closeMenu()
    }
    window.addEventListener('mousedown', closeMenu)
    window.addEventListener('resize', closeMenu)
    window.addEventListener('blur', closeMenu)
    window.addEventListener('scroll', closeMenu, true)
    window.addEventListener('keydown', closeMenuOnEscape)
    return () => {
      window.removeEventListener('mousedown', closeMenu)
      window.removeEventListener('resize', closeMenu)
      window.removeEventListener('blur', closeMenu)
      window.removeEventListener('scroll', closeMenu, true)
      window.removeEventListener('keydown', closeMenuOnEscape)
    }
  }, [entryContextMenu, folderContextMenu])

  useEffect(() => {
    if (!detailsTarget && !entryPendingDeletion) return
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      if (detailsTarget) setDetailsTarget(null)
      if (entryPendingDeletion && !deletingEntry) setEntryPendingDeletion(null)
    }
    window.addEventListener('keydown', closeOnEscape)
    return () => window.removeEventListener('keydown', closeOnEscape)
  }, [detailsTarget, entryPendingDeletion, deletingEntry])

  useEffect(() => {
    if (!selectedRoot || !currentPath) {
      setEntries([])
      return
    }

    let cancelled = false
    setBrowserLoading(true)
    setBrowserError('')
    setSelectedEntryPath('')
    void FolderService.ListDirectory(selectedRoot, currentPath)
      .then((listing) => {
        if (!cancelled) setEntries(listing?.entries ?? [])
      })
      .catch((reason) => {
        if (!cancelled) {
          setEntries([])
          setBrowserError(reason instanceof Error ? reason.message : '无法读取目录内容')
        }
      })
      .finally(() => {
        if (!cancelled) setBrowserLoading(false)
      })

    return () => {
      cancelled = true
    }
  }, [selectedRoot, currentPath, reloadKey])

  const checkForUpdates = async () => {
    setCheckingUpdate(true)
    setUpdateError('')
    try {
      await UpdateService.CheckForUpdates()
      setUpdateStatus(await UpdateService.GetStatus())
    } catch (reason) {
      setUpdateError(reason instanceof Error ? reason.message : '检查更新失败')
    } finally {
      setCheckingUpdate(false)
    }
  }

  const openRoot = (folder: SyncedFolder) => {
    setAppView('browser')
    setSelectedRoot(folder.path)
    setCurrentPath(folder.path)
    setQuery('')
  }

  const addFolder = async () => {
    setAdding(true)
    setError('')
    try {
      const folder = await FolderService.AddFolder()
      if (folder) {
        setFolders((current) => [folder, ...current.filter((item) => item.path !== folder.path)])
        openRoot(folder)
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '添加文件夹失败')
    } finally {
      setAdding(false)
    }
  }

  const requestFolderRemoval = (folder: SyncedFolder) => {
    setFolderContextMenu(null)
    setRemoveError('')
    setFolderPendingRemoval(folder)
  }

  const showFolderMenu = (event: ReactMouseEvent, folder: SyncedFolder) => {
    event.preventDefault()
    setEntryContextMenu(null)
    setFolderContextMenu({
      folder,
      x: Math.max(8, Math.min(event.clientX, window.innerWidth - 174)),
      y: Math.max(8, Math.min(event.clientY, window.innerHeight - 88)),
    })
  }

  const requestFolderRename = (folder: SyncedFolder) => {
    setFolderContextMenu(null)
    setRenameError('')
    setFolderAlias(folder.name)
    setFolderPendingRename(folder)
  }

  const renameFolder = async () => {
    if (!folderPendingRename) return
    const alias = folderAlias.trim()
    if (!alias) {
      setRenameError('文件夹名称不能为空')
      return
    }
    setRenamingFolder(true)
    setRenameError('')
    try {
      const renamed = await FolderService.RenameFolder(folderPendingRename.path, alias)
      if (renamed) {
        setFolders((current) => current.map((folder) => (
          folder.path === renamed.path ? renamed : folder
        )))
      }
      setFolderPendingRename(null)
    } catch (reason) {
      setRenameError(reason instanceof Error ? reason.message : '修改名称失败')
    } finally {
      setRenamingFolder(false)
    }
  }

  const removeFolder = async () => {
    if (!folderPendingRemoval) return
    setRemoving(true)
    setRemoveError('')
    try {
      await FolderService.RemoveFolder(folderPendingRemoval.path)
      const remaining = folders.filter((folder) => folder.path !== folderPendingRemoval.path)
      setFolders(remaining)
      if (selectedRoot === folderPendingRemoval.path) {
        const nextFolder = remaining[0]
        setSelectedRoot(nextFolder?.path ?? '')
        setCurrentPath(nextFolder?.path ?? '')
        setEntries([])
        setQuery('')
      }
      setFolderPendingRemoval(null)
    } catch (reason) {
      setRemoveError(reason instanceof Error ? reason.message : '移除文件夹失败')
    } finally {
      setRemoving(false)
    }
  }

  const showEntryMenu = (event: ReactMouseEvent, entry: DirectoryEntry) => {
    event.preventDefault()
    setSelectedEntryPath(entry.path)
    setEntryContextMenu({
      entry,
      x: Math.max(8, Math.min(event.clientX, window.innerWidth - 174)),
      y: Math.max(8, Math.min(event.clientY, window.innerHeight - 88)),
    })
  }

  const showFileDetails = async (entry: DirectoryEntry) => {
    const request = ++detailsRequest.current
    setEntryContextMenu(null)
    setDetailsTarget(entry)
    setFileDetails(null)
    setDetailsError('')
    setDetailsLoading(true)
    try {
      const details = await FolderService.GetFileDetails(selectedRoot, entry.path)
      if (detailsRequest.current === request) setFileDetails(details)
    } catch (reason) {
      if (detailsRequest.current === request) {
        setDetailsError(reason instanceof Error ? reason.message : '无法读取文件详情')
      }
    } finally {
      if (detailsRequest.current === request) setDetailsLoading(false)
    }
  }

  const requestEntryDeletion = (entry: DirectoryEntry) => {
    setEntryContextMenu(null)
    setDeleteEntryError('')
    setEntryPendingDeletion(entry)
  }

  const deleteEntry = async () => {
    if (!entryPendingDeletion) return
    setDeletingEntry(true)
    setDeleteEntryError('')
    try {
      await FolderService.DeleteEntry(selectedRoot, entryPendingDeletion.path)
      setEntries((current) => current.filter((entry) => entry.path !== entryPendingDeletion.path))
      if (selectedEntryPath === entryPendingDeletion.path) setSelectedEntryPath('')
      setEntryPendingDeletion(null)
      setReloadKey((key) => key + 1)
    } catch (reason) {
      setDeleteEntryError(reason instanceof Error ? reason.message : '删除文件失败')
    } finally {
      setDeletingEntry(false)
    }
  }

  const selectedFolder = folders.find((folder) => folder.path === selectedRoot)
  const breadcrumbs = useMemo(
    () => createBreadcrumbs(selectedFolder, currentPath),
    [selectedFolder, currentPath],
  )
  const visibleEntries = useMemo(() => {
    const keyword = query.trim().toLocaleLowerCase()
    return entries.filter((entry) => {
      if (!showHiddenFiles && entry.name.startsWith('.')) return false
      return !keyword || entry.name.toLocaleLowerCase().includes(keyword)
    })
  }, [entries, query, showHiddenFiles])
  const selectedEntry = visibleEntries.find((entry) => entry.path === selectedEntryPath)
  const hasFilteredEntries = visibleEntries.length !== entries.length
  const canGoUp = breadcrumbs.length > 1

  const openEntry = (entry: DirectoryEntry) => {
    if (entry.isDirectory) {
      setCurrentPath(entry.path)
      setQuery('')
    }
  }

  const goUp = () => {
    if (canGoUp) {
      setCurrentPath(breadcrumbs[breadcrumbs.length - 2].path)
      setQuery('')
    }
  }

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <div className="window-drag-region" aria-hidden="true" />
        <div className="brand-row">
          <div className="brand-mark"><Cloud size={17} strokeWidth={2.4} /></div>
          <span>SyncNest</span>
        </div>

        <div className="source-heading">
          <span>文件夹</span>
          <button
            className="icon-button subtle"
            type="button"
            onClick={() => void addFolder()}
            disabled={adding}
            title="添加文件夹"
            aria-label="添加文件夹"
          >
            {adding ? <RefreshCw className="spin" size={14} /> : <Plus size={15} />}
          </button>
        </div>

        <nav className="source-list" aria-label="已添加的文件夹">
          {folders.map((folder) => (
            <div className="source-row" key={folder.path}>
              <button
                className={`source-item${appView === 'browser' && folder.path === selectedRoot ? ' active' : ''}`}
                type="button"
                onClick={() => openRoot(folder)}
                onContextMenu={(event) => showFolderMenu(event, folder)}
                title={folder.path}
              >
                <Folder size={17} fill="currentColor" strokeWidth={1.7} />
                <span>{folder.name}</span>
              </button>
            </div>
          ))}
          {!loading && folders.length === 0 && <p className="source-empty">还没有文件夹</p>}
        </nav>

        <div className="sidebar-footer">
          <div className="connection-status">
            <div className="connection-dot" />
            <div>
              <strong>本地模式</strong>
              <span>远端服务尚未连接</span>
            </div>
          </div>
          <button
            className={`settings-menu-item${appView === 'settings' ? ' active' : ''}`}
            type="button"
            onClick={() => setAppView('settings')}
            aria-current={appView === 'settings' ? 'page' : undefined}
          >
            <Settings size={17} />
            <span>设置</span>
            <ChevronRight size={14} />
          </button>
        </div>
      </aside>

      <main className="content">
        {appView === 'settings' ? (
          <section className="settings-page" aria-labelledby="settings-title">
            <header className="settings-toolbar">
              <h1 id="settings-title">设置</h1>
            </header>

            <div className="settings-scroll">
              <div className="settings-content">
                <section className="settings-section" aria-labelledby="browser-settings-title">
                  <div className="settings-section-heading">
                    <h2 id="browser-settings-title">浏览</h2>
                    <p>调整文件在 SyncNest 中的显示方式。</p>
                  </div>

                  <div className="settings-group">
                    <div className="settings-row">
                      <div className="settings-label">
                        <List size={17} />
                        <div>
                          <strong>文件显示方式</strong>
                          <span>打开文件夹时使用的默认布局</span>
                        </div>
                      </div>
                      <div className="preference-segment" role="group" aria-label="文件显示方式">
                        <button
                          className={viewMode === 'list' ? 'active' : ''}
                          type="button"
                          onClick={() => setViewMode('list')}
                          aria-pressed={viewMode === 'list'}
                        >
                          <List size={14} />
                          列表
                        </button>
                        <button
                          className={viewMode === 'grid' ? 'active' : ''}
                          type="button"
                          onClick={() => setViewMode('grid')}
                          aria-pressed={viewMode === 'grid'}
                        >
                          <Grid2X2 size={14} />
                          图标
                        </button>
                      </div>
                    </div>

                    <div className="settings-row">
                      <div className="settings-label">
                        <Eye size={17} />
                        <div>
                          <strong>显示隐藏文件</strong>
                          <span>显示名称以“.”开头的文件和文件夹</span>
                        </div>
                      </div>
                      <button
                        className={`toggle${showHiddenFiles ? ' active' : ''}`}
                        type="button"
                        role="switch"
                        aria-checked={showHiddenFiles}
                        aria-label="显示隐藏文件"
                        onClick={() => setShowHiddenFiles((value) => !value)}
                      >
                        <span />
                      </button>
                    </div>

                    <div className="settings-row">
                      <div className="settings-label">
                        <Rows3 size={17} />
                        <div>
                          <strong>紧凑列表</strong>
                          <span>减小列表行距，在屏幕中显示更多项目</span>
                        </div>
                      </div>
                      <button
                        className={`toggle${compactList ? ' active' : ''}`}
                        type="button"
                        role="switch"
                        aria-checked={compactList}
                        aria-label="紧凑列表"
                        onClick={() => setCompactList((value) => !value)}
                      >
                        <span />
                      </button>
                    </div>
                  </div>
                </section>

                <section className="settings-section" aria-labelledby="update-settings-title">
                  <div className="settings-section-heading">
                    <h2 id="update-settings-title">软件更新</h2>
                    <p>获取功能改进和安全更新。</p>
                  </div>

                  <div className="update-panel">
                    <div className="update-app-mark"><Cloud size={22} strokeWidth={2.3} /></div>
                    <div className="update-details">
                      <div className="update-title-line">
                        <strong>SyncNest</strong>
                        <span className="version-badge">
                          {updateStatus ? `v${updateStatus.currentVersion}` : '读取中'}
                        </span>
                      </div>
                      <span>
                        {updateError || (updateStatus?.automatic ? '已开启自动检查更新' : '当前版本')}
                      </span>
                    </div>
                    <button
                      className="secondary-button update-action"
                      type="button"
                      onClick={() => void checkForUpdates()}
                      disabled={checkingUpdate}
                    >
                      <RefreshCw className={checkingUpdate ? 'spin' : ''} size={15} />
                      {checkingUpdate ? '正在检查' : '检查并更新'}
                    </button>
                  </div>
                </section>
              </div>
            </div>
          </section>
        ) : (
          <>
        <header className="browser-toolbar">
          <button
            className="icon-button"
            type="button"
            onClick={goUp}
            disabled={!canGoUp}
            title="返回上一级"
            aria-label="返回上一级"
          >
            <ArrowLeft size={17} />
          </button>

          <div className="breadcrumb" aria-label="当前位置">
            {breadcrumbs.map((crumb, index) => (
              <span className="breadcrumb-part" key={crumb.path}>
                {index > 0 && <ChevronRight size={14} />}
                <button
                  type="button"
                  onClick={() => {
                    setCurrentPath(crumb.path)
                    setQuery('')
                  }}
                  title={crumb.path}
                >
                  {crumb.name}
                </button>
              </span>
            ))}
          </div>

          {selectedFolder && (
            <label className="search-field">
              <Search size={15} />
              <input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder="搜索当前文件夹"
                aria-label="搜索当前文件夹"
              />
            </label>
          )}

          <div className="view-switch" role="group" aria-label="显示方式">
            <button
              className={viewMode === 'list' ? 'active' : ''}
              type="button"
              onClick={() => setViewMode('list')}
              title="列表视图"
              aria-label="列表视图"
              aria-pressed={viewMode === 'list'}
            >
              <List size={16} />
            </button>
            <button
              className={viewMode === 'grid' ? 'active' : ''}
              type="button"
              onClick={() => setViewMode('grid')}
              title="图标视图"
              aria-label="图标视图"
              aria-pressed={viewMode === 'grid'}
            >
              <Grid2X2 size={15} />
            </button>
          </div>
        </header>

        {error && (
          <div className="error-banner" role="alert">
            <span>{error}</span>
            <button type="button" onClick={() => void loadFolders()}>重试</button>
          </div>
        )}

        {loading ? (
          <div className="loading-state"><RefreshCw className="spin" size={20} /> 正在读取...</div>
        ) : folders.length === 0 ? (
          <div className="empty-state">
            <div className="empty-folder"><Folder size={52} strokeWidth={1.35} /></div>
            <h1>添加第一个文件夹</h1>
            <p>添加后，文件夹会固定在左侧，目录内容显示在这里。</p>
            <button className="primary-button" type="button" onClick={() => void addFolder()} disabled={adding}>
              {adding ? <RefreshCw className="spin" size={16} /> : <Plus size={16} />}
              添加文件夹
            </button>
          </div>
        ) : (
          <section className="file-browser" aria-label="目录内容">
            <div className="directory-heading">
              <div>
                <h1>{breadcrumbs[breadcrumbs.length - 1]?.name ?? selectedFolder?.name}</h1>
                <p title={currentPath}>{compactPath(currentPath)}</p>
              </div>
              <span>{visibleEntries.length} 个项目</span>
            </div>

            {browserError ? (
              <div className="browser-message error-message">
                <FolderOpen size={28} />
                <span>{browserError}</span>
                <button type="button" onClick={() => setReloadKey((key) => key + 1)}>重新读取</button>
              </div>
            ) : browserLoading ? (
              <div className="loading-state"><RefreshCw className="spin" size={20} /> 正在读取目录...</div>
            ) : visibleEntries.length === 0 ? (
              <div className="browser-message">
                <FolderOpen size={32} />
                <span>{query ? `没有匹配“${query}”的项目` : '这个文件夹是空的'}</span>
              </div>
            ) : viewMode === 'list' ? (
              <div className={`file-table${compactList ? ' compact' : ''}`}>
                <div className="file-table-header" role="row">
                  <span>名称</span>
                  <span>种类</span>
                  <span>大小</span>
                  <span>修改日期</span>
                </div>
                <div className="file-table-body">
                  {visibleEntries.map((entry) => (
                    <button
                      className={`file-row${entry.path === selectedEntryPath ? ' selected' : ''}`}
                      type="button"
                      role="row"
                      key={entry.path}
                      onClick={() => setSelectedEntryPath(entry.path)}
                      onDoubleClick={() => openEntry(entry)}
                      onContextMenu={(event) => showEntryMenu(event, entry)}
                      title={entry.isDirectory ? `打开 ${entry.name}` : entry.name}
                    >
                      <span className={`entry-name ${entry.isDirectory ? 'directory' : ''}`}>
                        <EntryIcon entry={entry} size={21} />
                        <span>{entry.name}</span>
                      </span>
                      <span>{fileKind(entry)}</span>
                      <span>{entry.isDirectory ? '—' : formatSize(entry.size)}</span>
                      <span>{formatDate(entry.modifiedAt)}</span>
                    </button>
                  ))}
                </div>
              </div>
            ) : (
              <div className="file-grid">
                {visibleEntries.map((entry) => (
                  <button
                    className={`file-tile${entry.path === selectedEntryPath ? ' selected' : ''}`}
                    type="button"
                    key={entry.path}
                    onClick={() => setSelectedEntryPath(entry.path)}
                    onDoubleClick={() => openEntry(entry)}
                    onContextMenu={(event) => showEntryMenu(event, entry)}
                    title={entry.isDirectory ? `打开 ${entry.name}` : entry.name}
                  >
                    <span className={`tile-icon ${entry.isDirectory ? 'directory' : ''}`}>
                      <EntryIcon entry={entry} size={44} />
                    </span>
                    <span className="tile-name">{entry.name}</span>
                    <span className="tile-kind">{fileKind(entry)}</span>
                  </button>
                ))}
              </div>
            )}

            <footer className="status-bar">
              <span>{visibleEntries.length} 个项目{hasFilteredEntries ? `（共 ${entries.length} 个）` : ''}</span>
              {selectedEntry && (
                <span className="selection-info">
                  <CheckCircle2 size={13} />
                  {selectedEntry.name}{selectedEntry.isDirectory ? '' : ` · ${formatSize(selectedEntry.size)}`}
                </span>
              )}
            </footer>
          </section>
        )}
          </>
        )}
      </main>

      {folderContextMenu && (
        <div
          className="entry-context-menu"
          role="menu"
          aria-label={`${folderContextMenu.folder.name} 操作`}
          style={{ left: folderContextMenu.x, top: folderContextMenu.y }}
          onMouseDown={(event) => event.stopPropagation()}
        >
          <button type="button" role="menuitem" onClick={() => requestFolderRename(folderContextMenu.folder)}>
            <Pencil size={15} />
            修改名称
          </button>
          <div className="context-separator" />
          <button
            className="danger"
            type="button"
            role="menuitem"
            onClick={() => requestFolderRemoval(folderContextMenu.folder)}
          >
            <Trash2 size={15} />
            移除文件夹
          </button>
        </div>
      )}

      {entryContextMenu && (
        <div
          className="entry-context-menu"
          role="menu"
          aria-label={`${entryContextMenu.entry.name} 操作`}
          style={{ left: entryContextMenu.x, top: entryContextMenu.y }}
          onMouseDown={(event) => event.stopPropagation()}
        >
          <button type="button" role="menuitem" onClick={() => void showFileDetails(entryContextMenu.entry)}>
            <Info size={15} />
            查看详情
          </button>
          <div className="context-separator" />
          <button
            className="danger"
            type="button"
            role="menuitem"
            onClick={() => requestEntryDeletion(entryContextMenu.entry)}
          >
            <Trash2 size={15} />
            删除
          </button>
        </div>
      )}

      {detailsTarget && (
        <div className="dialog-backdrop" onMouseDown={() => setDetailsTarget(null)}>
          <section
            className="details-dialog"
            role="dialog"
            aria-modal="true"
            aria-labelledby="file-details-title"
            onMouseDown={(event) => event.stopPropagation()}
          >
            <button
              className="dialog-close"
              type="button"
              onClick={() => setDetailsTarget(null)}
              title="关闭"
              aria-label="关闭"
            >
              <X size={16} />
            </button>
            <div className={`details-file-icon${detailsTarget.isDirectory ? ' directory' : ''}`}>
              <EntryIcon entry={detailsTarget} size={28} />
            </div>
            <div className="details-heading">
              <h2 id="file-details-title">{detailsTarget.name}</h2>
              <p title={detailsTarget.path}>{compactPath(detailsTarget.path)}</p>
            </div>

            {detailsLoading ? (
              <div className="details-loading"><RefreshCw className="spin" size={18} /> 正在读取详情...</div>
            ) : detailsError ? (
              <div className="details-error" role="alert">{detailsError}</div>
            ) : fileDetails && (
              <dl className="details-grid">
                <div><dt>名称</dt><dd>{fileDetails.name}</dd></div>
                <div><dt>类型</dt><dd>{fileDetails.entryType === 'directory' ? '文件夹' : fileDetails.entryType === 'symlink' ? '符号链接' : fileKind(detailsTarget)}</dd></div>
                <div><dt>大小</dt><dd>{fileDetails.entryType === 'directory' ? '—' : formatSize(fileDetails.size)}</dd></div>
                <div><dt>同步状态</dt><dd><span className={`sync-badge ${fileDetails.syncStatus}`}>{syncStatusLabel(fileDetails.syncStatus)}</span></dd></div>
                <div><dt>创建时间</dt><dd>{formatFullDate(fileDetails.createdAt)}</dd></div>
                <div><dt>修改时间</dt><dd>{formatFullDate(fileDetails.modifiedAt)}</dd></div>
                <div><dt>索引时间</dt><dd>{formatFullDate(fileDetails.indexedAt)}</dd></div>
                <div><dt>权限</dt><dd>{fileDetails.permissions || '不可用'}</dd></div>
                <div className="details-hash">
                  <dt>SHA-256</dt>
                  <dd>{fileDetails.contentHash || (fileDetails.entryType === 'directory' ? '目录不计算哈希' : '不可用')}</dd>
                </div>
              </dl>
            )}
          </section>
        </div>
      )}

      {entryPendingDeletion && (
        <div
          className="dialog-backdrop"
          onMouseDown={() => {
            if (!deletingEntry) setEntryPendingDeletion(null)
          }}
        >
          <section
            className="confirm-dialog"
            role="alertdialog"
            aria-modal="true"
            aria-labelledby="delete-entry-title"
            aria-describedby="delete-entry-description"
            onMouseDown={(event) => event.stopPropagation()}
          >
            <button
              className="dialog-close"
              type="button"
              onClick={() => setEntryPendingDeletion(null)}
              disabled={deletingEntry}
              title="关闭"
              aria-label="关闭"
            >
              <X size={16} />
            </button>
            <div className="dialog-icon"><Trash2 size={20} /></div>
            <div className="dialog-copy">
              <h2 id="delete-entry-title">删除“{entryPendingDeletion.name}”？</h2>
              <p id="delete-entry-description">
                {entryPendingDeletion.isDirectory
                  ? '该文件夹及其中的所有内容将从磁盘永久删除，此操作无法撤销。'
                  : '该文件将从磁盘永久删除，此操作无法撤销。'}
              </p>
              <span title={entryPendingDeletion.path}>{compactPath(entryPendingDeletion.path)}</span>
            </div>
            {deleteEntryError && <p className="dialog-error" role="alert">{deleteEntryError}</p>}
            <div className="dialog-actions">
              <button
                className="dialog-button"
                type="button"
                onClick={() => setEntryPendingDeletion(null)}
                disabled={deletingEntry}
              >
                取消
              </button>
              <button
                className="dialog-button danger"
                type="button"
                onClick={() => void deleteEntry()}
                disabled={deletingEntry}
                autoFocus
              >
                {deletingEntry ? <RefreshCw className="spin" size={14} /> : <Trash2 size={14} />}
                {deletingEntry ? '正在删除' : '永久删除'}
              </button>
            </div>
          </section>
        </div>
      )}

      {folderPendingRemoval && (
        <div
          className="dialog-backdrop"
          onMouseDown={() => {
            if (!removing) setFolderPendingRemoval(null)
          }}
        >
          <section
            className="confirm-dialog"
            role="alertdialog"
            aria-modal="true"
            aria-labelledby="remove-folder-title"
            aria-describedby="remove-folder-description"
            onMouseDown={(event) => event.stopPropagation()}
          >
            <button
              className="dialog-close"
              type="button"
              onClick={() => setFolderPendingRemoval(null)}
              disabled={removing}
              title="关闭"
              aria-label="关闭"
            >
              <X size={16} />
            </button>
            <div className="dialog-icon"><Trash2 size={20} /></div>
            <div className="dialog-copy">
              <h2 id="remove-folder-title">移除“{folderPendingRemoval.name}”？</h2>
              <p id="remove-folder-description">
                将从 SyncNest 中移除该目录及其索引，不会删除磁盘上的文件。
              </p>
              <span title={folderPendingRemoval.path}>{compactPath(folderPendingRemoval.path)}</span>
            </div>
            {removeError && <p className="dialog-error" role="alert">{removeError}</p>}
            <div className="dialog-actions">
              <button
                className="dialog-button"
                type="button"
                onClick={() => setFolderPendingRemoval(null)}
                disabled={removing}
              >
                取消
              </button>
              <button
                className="dialog-button danger"
                type="button"
                onClick={() => void removeFolder()}
                disabled={removing}
                autoFocus
              >
                {removing ? <RefreshCw className="spin" size={14} /> : <Trash2 size={14} />}
                {removing ? '正在移除' : '移除目录'}
              </button>
            </div>
          </section>
        </div>
      )}

      {folderPendingRename && (
        <div
          className="dialog-backdrop"
          onMouseDown={() => {
            if (!renamingFolder) setFolderPendingRename(null)
          }}
        >
          <form
            className="rename-dialog"
            role="dialog"
            aria-modal="true"
            aria-labelledby="rename-folder-title"
            onSubmit={(event) => {
              event.preventDefault()
              void renameFolder()
            }}
            onMouseDown={(event) => event.stopPropagation()}
          >
            <button
              className="dialog-close"
              type="button"
              onClick={() => setFolderPendingRename(null)}
              disabled={renamingFolder}
              title="关闭"
              aria-label="关闭"
            >
              <X size={16} />
            </button>
            <div className="rename-icon"><Pencil size={19} /></div>
            <div className="dialog-copy">
              <h2 id="rename-folder-title">修改显示名称</h2>
              <p>名称仅作为 SyncNest 中的别名，不会修改磁盘上的真实文件夹名称。</p>
            </div>
            <label className="rename-field">
              <span>显示名称</span>
              <input
                value={folderAlias}
                onChange={(event) => setFolderAlias(event.target.value)}
                maxLength={100}
                disabled={renamingFolder}
                autoFocus
                onFocus={(event) => event.currentTarget.select()}
              />
            </label>
            <p className="rename-path" title={folderPendingRename.path}>{compactPath(folderPendingRename.path)}</p>
            {renameError && <p className="dialog-error" role="alert">{renameError}</p>}
            <div className="dialog-actions">
              <button
                className="dialog-button"
                type="button"
                onClick={() => setFolderPendingRename(null)}
                disabled={renamingFolder}
              >
                取消
              </button>
              <button
                className="dialog-button primary"
                type="submit"
                disabled={renamingFolder || !folderAlias.trim()}
              >
                {renamingFolder ? <RefreshCw className="spin" size={14} /> : <Pencil size={14} />}
                {renamingFolder ? '正在保存' : '保存名称'}
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  )
}

export default App
