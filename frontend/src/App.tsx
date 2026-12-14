import {
  type DragEvent as ReactDragEvent,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react'
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  Check,
  CircleAlert,
  CheckCircle2,
  ChevronRight,
  Clock3,
  ClipboardPaste,
  Cloud,
  CloudDownload,
  CloudUpload,
  Copy,
  Download,
  Eye,
  ExternalLink,
  File,
  FileArchive,
  FileCode2,
  FileImage,
  FileText,
  FileVideo,
  Folder,
  FolderOpen,
  Grid2X2,
  Github,
  Info,
  Laptop,
  List,
  ListChecks,
  LoaderCircle,
  LockKeyhole,
  LogIn,
  LogOut,
  Menu,
  Minus,
  PanelLeft,
  Pause,
  Pencil,
  Plus,
  RefreshCw,
  Rows3,
  Search,
  Scissors,
  Server,
  Settings,
  ShieldCheck,
  Trash2,
  Unplug,
  UserRound,
  X,
} from 'lucide-react'
import { Browser, Events, System } from '@wailsio/runtime'
import {
  AuthService,
  type AuthSession,
  type DeviceSession,
  type DirectoryEntry,
  type FileDetails,
  FolderService,
  SystemService,
  type Folder as SyncedFolder,
  type ServerStatus,
  UpdateService,
  type UpdateStatus,
} from '../bindings/github.com/syncnest-io/syncnest-desktop/internal/transport'
import { TransfersView, type TransferActivityItem } from './transfers/TransfersView'

type ViewMode = 'list' | 'grid'
type AppView = 'browser' | 'transfers' | 'settings'
type SettingsSection = 'account' | 'devices' | 'appearance' | 'sync' | 'update'
type ServerConnectionState = 'checking' | 'online' | 'offline'
type SortField = 'name' | 'kind' | 'size' | 'modifiedAt' | 'syncStatus'
type SortDirection = 'ascending' | 'descending'
type UpdateNotice = { tone: 'success' | 'available' | 'error'; message: string }
type EntryContextMenu = { entry: DirectoryEntry; x: number; y: number }
type FolderContextMenu = { folder: SyncedFolder; x: number; y: number }
type BrowserContextMenu = { x: number; y: number }
type SelectionMarquee = { left: number; top: number; width: number; height: number }
type TransferDirection = 'upload' | 'download'
type TransferFilter = 'all' | TransferDirection
type PreparingTransfers = Record<TransferDirection, number>
type TransferQueueItem = {
  id: string
  operationId: string
  rootPath: string
  path: string
  name: string
  isDirectory: boolean
  size: number
  direction: TransferDirection
  state: 'pending' | 'transferring' | 'paused' | 'success' | 'error'
  detail: string
  transferred: number
  total: number
  bytesPerSecond: number
}
type TransferOperation = {
  id: string
  rootPath: string
  path: string
  name: string
  isDirectory: boolean
  direction: TransferDirection
  itemIds: string[]
  previewEntries: DirectoryEntry[]
}
type TransferRun = {
  operation: TransferOperation
  status: 'queued' | 'running' | 'paused' | 'cancelled' | 'done'
  taskID: string
  resume?: () => void
  wasPaused?: boolean
}
type PersistedTransferRun = {
  operation: TransferOperation
  items: TransferQueueItem[]
}
type PersistedTransferState = {
  version: number
  savedAt: number
  runs: PersistedTransferRun[]
}
type MoveConflict = {
  operation: '复制' | '移动' | '导入'
  sourceNames: string[]
  destinationName: string
  existingNames: string[]
  overwriteRequest?: {
    kind: 'copy' | 'import'
    rootPath: string
    sourcePaths: string[]
    destinationPath: string
    errorPlacement: PasteErrorPlacement
  }
}
type PasteErrorPlacement = 'browser' | 'top'
type EntryClipboard = {
  mode: 'copy' | 'move'
  rootPath: string
  entries: Array<{ path: string; name: string }>
}
type NativeDragGesture = {
  pointerId: number
  startX: number
  startY: number
  rootPath: string
  paths: string[]
  selectPath: string | null
}

type FolderDragGesture = {
  pointerId: number
  key: string
  startX: number
  startY: number
}

const preferences = {
  viewMode: 'syncnest.viewMode',
  showHiddenFiles: 'syncnest.showHiddenFiles',
  showFileExtensions: 'syncnest.showFileExtensions',
  syncHiddenFiles: 'syncnest.syncHiddenFiles',
  compactList: 'syncnest.compactList',
  autoSync: 'syncnest.autoSync',
  folderOrder: 'syncnest.folderOrder',
  uploadConcurrency: 'syncnest.uploadConcurrency',
  downloadConcurrency: 'syncnest.downloadConcurrency',
  uploadSpeedLimit: 'syncnest.uploadSpeedLimitKB',
  downloadSpeedLimit: 'syncnest.downloadSpeedLimitKB',
  sortField: 'syncnest.sortField',
  sortDirection: 'syncnest.sortDirection',
  serverURL: 'syncnest.serverUrl',
  showInMenuBar: 'syncnest.showInMenuBar',
  sidebarVisible: 'syncnest.sidebarVisible',
  transferState: 'syncnest.transferState',
} as const

const defaultServerURL = 'http://127.0.0.1:8081'
const projectURL = 'https://github.com/syncnest-io/syncnest-desktop'
const releasesURL = `${projectURL}/releases`
const folderContentsChangedEvent = 'syncnest:folder-contents-changed'
const externalFilesDroppedEvent = 'syncnest:external-files-dropped'
const updateAvailableEvent = 'syncnest:update-available'
const transferProgressEvent = 'syncnest:transfer-progress'
const openSettingsEvent = 'syncnest:open-settings'
const autoSyncToggledEvent = 'syncnest:auto-sync-toggled'
const serverCheckIntervalMS = 30_000
const serverCheckRetryMS = 1_500
const serverCheckMaxAttempts = 2
const autoSyncIntervalMS = 30_000
const autoSyncChangeDelayMS = 500
const defaultTransferConcurrency = 3
const maxTransferConcurrency = 8
const defaultTransferSpeedLimitKB = 128
const maxTransferSpeedLimitKB = 1024 ** 2
const bytesPerKiB = 1024
const platformClassName = System.IsMac() ? ' platform-mac' : ''
const sortFields: Array<{ value: SortField; label: string }> = [
  { value: 'name', label: '名称' },
  { value: 'kind', label: '种类' },
  { value: 'size', label: '大小' },
  { value: 'modifiedAt', label: '修改日期' },
  { value: 'syncStatus', label: '同步状态' },
]
const nameCollator = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' })
const imageExtensions = new Set(['avif', 'bmp', 'gif', 'heic', 'heif', 'jpeg', 'jpg', 'png', 'svg', 'tif', 'tiff', 'webp'])
const videoExtensions = new Set(['avi', 'm4v', 'mkv', 'mov', 'mp4', 'mpeg', 'mpg', 'webm', 'wmv'])
const syncNestInternalDirectoryName = '.syncnest'
const thumbnailCacheLimit = 200
const thumbnailGenerationConcurrency = 2
const gridThumbnailWidth = 176
const gridThumbnailHeight = 128
let transferBatchSequence = 0
let transferTaskSequence = 0

class TransferLimiter {
  private active = 0
  private limit: number
  private readonly queue: Array<() => void> = []

  constructor(limit: number) {
    this.limit = limit
  }

  setLimit(limit: number) {
    this.limit = limit
    this.drain()
  }

  run<T>(task: () => Promise<T>): Promise<T> {
    return new Promise<T>((resolve, reject) => {
      this.queue.push(() => {
        this.active += 1
        void Promise.resolve()
          .then(task)
          .then(resolve, reject)
          .finally(() => {
            this.active -= 1
            this.drain()
          })
      })
      this.drain()
    })
  }

  private drain() {
    while (this.active < this.limit && this.queue.length > 0) {
      this.queue.shift()?.()
    }
  }
}

function currentTransferStatus(run: TransferRun): TransferRun['status'] {
  return run.status
}

class LRUCache<K, V> {
  private readonly entries = new Map<K, V>()

  constructor(private readonly limit: number) {}

  get(key: K) {
    const value = this.entries.get(key)
    if (value === undefined) return undefined
    this.entries.delete(key)
    this.entries.set(key, value)
    return value
  }

  set(key: K, value: V) {
    this.entries.delete(key)
    this.entries.set(key, value)
    if (this.entries.size <= this.limit) return
    const leastRecentlyUsedKey = this.entries.keys().next().value
    if (leastRecentlyUsedKey !== undefined) this.entries.delete(leastRecentlyUsedKey)
  }
}

const thumbnailGenerationLimiter = new TransferLimiter(thumbnailGenerationConcurrency)
const thumbnailCache = new LRUCache<string, string>(thumbnailCacheLimit)
const pendingPreviewThumbnailRequests = new Map<string, Promise<string>>()
const thumbnailSyncCache = new LRUCache<string, true>(thumbnailCacheLimit)
const pendingThumbnailSyncs = new Map<string, Promise<void>>()

function thumbnailCacheKey(
  rootPath: string,
  entry: DirectoryEntry,
  maxWidth: number,
  maxHeight: number,
) {
  return `${entry.local ? 'local' : 'remote'}:${rootPath}:${entry.path}:${entry.size}:${entry.modifiedAt}:${maxWidth}x${maxHeight}`
}

function requestPreviewThumbnail(
  rootPath: string,
  entry: DirectoryEntry,
  maxWidth: number,
  maxHeight: number,
) {
  if (isSyncNestInternalEntry(rootPath, entry)) return Promise.resolve('')
  const cacheKey = thumbnailCacheKey(rootPath, entry, maxWidth, maxHeight)
  const cached = thumbnailCache.get(cacheKey)
  if (cached) return Promise.resolve(cached)

  const pending = pendingPreviewThumbnailRequests.get(cacheKey)
  if (pending) return pending

  const request = thumbnailGenerationLimiter
    .run(() => FolderService.GetPreviewThumbnail(rootPath, entry.path, maxWidth, maxHeight))
    .then((dataURL) => {
      if (dataURL) thumbnailCache.set(cacheKey, dataURL)
      return dataURL
    })
    .finally(() => pendingPreviewThumbnailRequests.delete(cacheKey))
  pendingPreviewThumbnailRequests.set(cacheKey, request)
  return request
}

function storedSortField(): SortField {
  const value = window.localStorage.getItem(preferences.sortField)
  return sortFields.some((field) => field.value === value) ? value as SortField : 'name'
}

function storedSortDirection(): SortDirection {
  return window.localStorage.getItem(preferences.sortDirection) === 'descending'
    ? 'descending'
    : 'ascending'
}

function storedBoolean(key: string, fallback: boolean) {
  const value = window.localStorage.getItem(key)
  return value === null ? fallback : value === 'true'
}

function storedFolderOrder() {
  try {
    const value: unknown = JSON.parse(window.localStorage.getItem(preferences.folderOrder) ?? '[]')
    if (!Array.isArray(value)) return []
    return value.filter((key): key is string => typeof key === 'string')
  } catch {
    return []
  }
}

function folderPreferenceKey(folder: SyncedFolder) {
  return folder.remoteFolderId || folder.path
}

function folderDropLocation(clientX: number, clientY: number) {
  const element = document.elementFromPoint(clientX, clientY)
  const row = element instanceof Element ? element.closest<HTMLElement>('.source-row[data-folder-key]') : null
  const key = row?.dataset.folderKey
  if (!row || !key) return null
  const bounds = row.getBoundingClientRect()
  return { key, after: clientY > bounds.top + bounds.height / 2 }
}

function reorderFolderKeys(keys: string[], draggedKey: string, targetKey: string, after: boolean) {
  const remaining = keys.filter((key) => key !== draggedKey)
  const targetIndex = remaining.indexOf(targetKey)
  if (targetIndex < 0) return null
  remaining.splice(targetIndex + (after ? 1 : 0), 0, draggedKey)
  return remaining
}

function clampTransferConcurrency(value: number) {
  if (!Number.isFinite(value)) return defaultTransferConcurrency
  return Math.max(1, Math.min(maxTransferConcurrency, Math.round(value)))
}

function storedTransferConcurrency(key: string) {
  const value = Number.parseInt(window.localStorage.getItem(key) ?? '', 10)
  return clampTransferConcurrency(value)
}

function clampTransferSpeedLimit(value: number) {
  if (!Number.isFinite(value)) return 0
  return Math.max(0, Math.min(maxTransferSpeedLimitKB, Math.round(value)))
}

function storedTransferSpeedLimit(key: string) {
  const value = Number.parseInt(window.localStorage.getItem(key) ?? '', 10)
  return clampTransferSpeedLimit(value)
}

function compactPath(path: string) {
  const homeMatch = path.match(/^\/Users\/[^/]+/)
  return homeMatch ? path.replace(homeMatch[0], '~') : path
}

function fileNameFromPath(path: string) {
  const segments = path.split(/[\\/]/).filter(Boolean)
  return segments[segments.length - 1] ?? path
}

function isHiddenEntry(entry: DirectoryEntry) {
  return entry.name.startsWith('.')
}

function entryDisplayName(entry: DirectoryEntry, showFileExtensions: boolean) {
  if (showFileExtensions || entry.isDirectory) return entry.name
  const dot = entry.name.lastIndexOf('.')
  return dot > 0 ? entry.name.slice(0, dot) : entry.name
}

function entryHoverTitle(entry: DirectoryEntry, showFileExtensions: boolean) {
  const name = entryDisplayName(entry, showFileExtensions)
  return entry.isDirectory ? `打开 ${name}` : name
}

function relativeTransferPath(rootPath: string, path: string) {
  const normalizedRoot = rootPath.replace(/\\/g, '/').replace(/\/+$/, '')
  const normalizedPath = path.replace(/\\/g, '/')
  if (normalizedPath === normalizedRoot) return fileNameFromPath(path)
  if (normalizedPath.startsWith(`${normalizedRoot}/`)) {
    return normalizedPath.slice(normalizedRoot.length + 1)
  }
  return fileNameFromPath(path)
}

function isSyncNestInternalEntry(rootPath: string, entry: DirectoryEntry) {
  const normalizedRoot = rootPath.replace(/\\/g, '/').replace(/\/+$/, '')
  const normalizedPath = entry.path.replace(/\\/g, '/').replace(/^\.\//, '')
  const relativePath = normalizedPath.startsWith(`${normalizedRoot}/`)
    ? normalizedPath.slice(normalizedRoot.length + 1)
    : normalizedPath
  return relativePath.split('/').includes(syncNestInternalDirectoryName)
}

function transferEntryAvailable(entry: DirectoryEntry, direction: TransferDirection) {
  if (direction === 'upload') return entry.local
  return entry.syncStatus !== 'upload' && entry.syncStatus !== 'pending'
}

function entrySupportsThumbnail(entry: DirectoryEntry) {
  if (entry.isDirectory) return false
  const extension = fileExtension(entry.name)
  return imageExtensions.has(extension) || videoExtensions.has(extension)
}

async function collectTransferDetails(
  rootPath: string,
  entry: DirectoryEntry,
  direction: TransferDirection,
  syncHiddenFiles: boolean,
): Promise<DirectoryEntry[]> {
  if (isSyncNestInternalEntry(rootPath, entry)) return []
  if (!entry.isDirectory) return [entry]

  const files: DirectoryEntry[] = []
  const visitDirectory = async (directory: DirectoryEntry): Promise<void> => {
    const children = (await FolderService.ListDirectory(rootPath, directory.path))?.entries ?? []
    for (const child of children) {
      if (isSyncNestInternalEntry(rootPath, child)) continue
      if (!syncHiddenFiles && isHiddenEntry(child)) continue
      if (!transferEntryAvailable(child, direction)) continue
      if (child.isDirectory) {
        await visitDirectory(child)
      } else {
        files.push(child)
      }
    }
  }
  await visitDirectory(entry)
  return files.length > 0 ? files : [entry]
}

async function prepareTransferBatch(
  rootPath: string,
  entries: DirectoryEntry[],
  direction: TransferDirection,
  syncHiddenFiles: boolean,
) {
  const batchId = `${Date.now()}-${direction}-${transferBatchSequence++}`
  const operations: TransferOperation[] = []
  const queueItems: TransferQueueItem[] = []

  for (const [operationIndex, entry] of entries.entries()) {
    if (isSyncNestInternalEntry(rootPath, entry)) continue
    const operationId = `${batchId}-${operationIndex}`
    const details = await collectTransferDetails(rootPath, entry, direction, syncHiddenFiles)
    const itemIds: string[] = []
    for (const [detailIndex, detail] of details.entries()) {
      const id = `${operationId}-${detailIndex}`
      itemIds.push(id)
      queueItems.push({
        id,
        operationId,
        rootPath,
        path: detail.path,
        name: detail.name,
        isDirectory: detail.isDirectory,
        size: detail.size,
        direction,
        state: 'pending',
        detail: detail.isDirectory ? '等待创建空文件夹' : '等待传输',
        transferred: 0,
        total: detail.size,
        bytesPerSecond: 0,
      })
    }
    operations.push({
      id: operationId,
      rootPath,
      path: entry.path,
      name: entry.name,
      isDirectory: entry.isDirectory,
      direction,
      itemIds,
      previewEntries: direction === 'upload' ? details.filter(entrySupportsThumbnail) : [],
    })
  }
  return { operations, queueItems }
}

function containedDimensions(width: number, height: number, maxWidth: number, maxHeight: number) {
  const scale = Math.min(maxWidth / width, maxHeight / height, 1)
  return {
    width: Math.max(1, Math.round(width * scale)),
    height: Math.max(1, Math.round(height * scale)),
  }
}

function loadThumbnailImage(source: string) {
  return new Promise<HTMLImageElement>((resolve, reject) => {
    const image = new Image()
    image.onload = () => resolve(image)
    image.onerror = () => reject(new Error('无法读取本地图片缩略图'))
    image.src = source
  })
}

function loadThumbnailVideo(source: string) {
  return new Promise<HTMLVideoElement>((resolve, reject) => {
    const video = document.createElement('video')
    let settled = false
    const fail = () => {
      if (settled) return
      settled = true
      video.remove()
      reject(new Error('无法读取本地视频预览'))
    }
    video.preload = 'auto'
    video.muted = true
    video.playsInline = true
    video.addEventListener('error', fail, { once: true })
    video.addEventListener('loadedmetadata', () => {
      const target = Number.isFinite(video.duration) && video.duration > 0
        ? Math.min(1, video.duration / 10)
        : 0
      const ready = () => {
        if (settled || video.videoWidth <= 0 || video.videoHeight <= 0) return
        settled = true
        resolve(video)
      }
      if (target === 0 && video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA) {
        ready()
        return
      }
      if (target === 0) {
        video.addEventListener('loadeddata', ready, { once: true })
      } else {
        video.addEventListener('seeked', ready, { once: true })
        video.currentTime = target
      }
    }, { once: true })
    video.src = source
    video.load()
  })
}

async function createEntryThumbnail(rootPath: string, entry: DirectoryEntry) {
  const kind = gridPreviewKind(entry)
  if (!kind) return null

  const cachedSource = await requestPreviewThumbnail(
    rootPath,
    entry,
    gridThumbnailWidth,
    gridThumbnailHeight,
  )
  let source: CanvasImageSource
  let sourceWidth: number
  let sourceHeight: number
  let mediaType: 'image/png' | 'image/jpeg'
  if (cachedSource) {
    const image = await loadThumbnailImage(cachedSource)
    const expectedMediaType = kind === 'image' ? 'image/png' : 'image/jpeg'
    if (
      cachedSource.startsWith(`data:${expectedMediaType};base64,`) &&
      image.naturalWidth <= gridThumbnailWidth &&
      image.naturalHeight <= gridThumbnailHeight
    ) {
      return {
        dataURL: cachedSource,
        width: image.naturalWidth,
        height: image.naturalHeight,
      }
    }
    source = image
    sourceWidth = image.naturalWidth
    sourceHeight = image.naturalHeight
  } else {
    if (kind !== 'video') return null
    const video = await loadThumbnailVideo(await FolderService.GetVideoPreviewURL(rootPath, entry.path))
    source = video
    sourceWidth = video.videoWidth
    sourceHeight = video.videoHeight
  }
  mediaType = kind === 'image' ? 'image/png' : 'image/jpeg'
  if (sourceWidth <= 0 || sourceHeight <= 0) throw new Error('缩略图尺寸无效')

  const dimensions = containedDimensions(sourceWidth, sourceHeight, gridThumbnailWidth, gridThumbnailHeight)
  const canvas = document.createElement('canvas')
  canvas.width = dimensions.width
  canvas.height = dimensions.height
  const context = canvas.getContext('2d')
  if (!context) throw new Error('无法创建缩略图画布')
  context.drawImage(source, 0, 0, dimensions.width, dimensions.height)
  if (source instanceof HTMLVideoElement) source.remove()
  const dataURL = canvas.toDataURL(mediaType, mediaType === 'image/jpeg' ? 0.82 : undefined)
  try {
    await FolderService.SavePreviewThumbnail(
      rootPath,
      entry.path,
      dataURL,
      gridThumbnailWidth,
      gridThumbnailHeight,
    )
  } catch {
    // A cache write failure must not prevent displaying a generated preview.
  }
  return {
    dataURL,
    ...dimensions,
  }
}

function syncLocalThumbnailIfMissing(
  rootPath: string,
  entry: DirectoryEntry,
  previewSource: string,
) {
  if (entry.syncStatus !== 'synced') return
  const cacheKey = thumbnailCacheKey(rootPath, entry, gridThumbnailWidth, gridThumbnailHeight)
  if (thumbnailSyncCache.get(cacheKey) || pendingThumbnailSyncs.has(cacheKey)) return

  const request = (async () => {
    const thumbnail = await loadThumbnailImage(previewSource).then((image) => ({
      dataURL: previewSource,
      width: image.naturalWidth,
      height: image.naturalHeight,
    }))
    await FolderService.UploadThumbnailIfMissing(
      rootPath,
      entry.path,
      thumbnail.dataURL,
      thumbnail.width,
      thumbnail.height,
    )
    thumbnailSyncCache.set(cacheKey, true)
  })().finally(() => pendingThumbnailSyncs.delete(cacheKey))
  pendingThumbnailSyncs.set(cacheKey, request)
  void request.catch(() => undefined)
}

async function uploadEntryThumbnails(operation: TransferOperation) {
  for (const entry of operation.previewEntries) {
    try {
      const thumbnail = await createEntryThumbnail(operation.rootPath, entry)
      if (thumbnail) {
        await FolderService.UploadThumbnail(
          operation.rootPath,
          entry.path,
          thumbnail.dataURL,
          thumbnail.width,
          thumbnail.height,
        )
      }
    } catch {
      // The original file upload remains successful when optional preview creation fails.
    }
  }
}

function fileURLFromPath(path: string) {
  const normalized = path.replace(/\\/g, '/')
  const absolutePath = normalized.startsWith('/') ? normalized : `/${normalized}`
  const encodedPath = absolutePath.split('/').map((segment) => (
    /^[A-Za-z]:$/.test(segment) ? segment : encodeURIComponent(segment)
  )).join('/')
  return `file://${encodedPath}`
}

function formatSize(size: number) {
  if (size < 1024) return `${size} B`
  if (size < 1024 ** 2) return `${(size / 1024).toFixed(size < 10 * 1024 ? 1 : 0)} KB`
  if (size < 1024 ** 3) return `${(size / 1024 ** 2).toFixed(size < 10 * 1024 ** 2 ? 1 : 0)} MB`
  return `${(size / 1024 ** 3).toFixed(1)} GB`
}

function formatTransferSize(size: number) {
  if (!Number.isFinite(size) || size <= 0) return '0 B'
  if (size < 1024) return `${Math.round(size)} B`
  if (size < 1024 ** 2) return `${(size / 1024).toFixed(2)} KB`
  if (size < 1024 ** 3) return `${(size / 1024 ** 2).toFixed(2)} MB`
  return `${(size / 1024 ** 3).toFixed(2)} GB`
}

function formatTransferSpeed(bytesPerSecond: number) {
  if (!Number.isFinite(bytesPerSecond) || bytesPerSecond <= 0) return '计算中'
  return `${formatTransferSize(Math.round(bytesPerSecond))}/s`
}

function normalizedTransferPath(path: string) {
  const normalized = path.replace(/\\/g, '/').replace(/\/+$/, '')
  return /^[A-Za-z]:\//.test(normalized) ? normalized.toLocaleLowerCase() : normalized
}

const transferStateVersion = 1
const transferStateSaveDelayMS = 800

function transferScheduleKey(operation: TransferOperation) {
  return `${operation.direction}\0${normalizedTransferPath(operation.rootPath)}\0${normalizedTransferPath(operation.path)}`
}

function activeTransferItem(item: TransferQueueItem) {
  return item.state === 'pending' || item.state === 'transferring' || item.state === 'paused'
}

function persistedOperation(candidate: unknown): TransferOperation | null {
  if (!candidate || typeof candidate !== 'object') return null
  const operation = candidate as Partial<TransferOperation>
  if (typeof operation.id !== 'string' || operation.id === '') return null
  if (typeof operation.rootPath !== 'string' || operation.rootPath === '') return null
  if (typeof operation.path !== 'string' || operation.path === '') return null
  if (typeof operation.name !== 'string' || operation.name === '') return null
  if (operation.direction !== 'upload' && operation.direction !== 'download') return null
  if (!Array.isArray(operation.itemIds)) return null
  const itemIds = operation.itemIds.filter((id): id is string => typeof id === 'string' && id.length > 0)
  if (itemIds.length === 0) return null
  const previewEntries = Array.isArray(operation.previewEntries)
    ? operation.previewEntries.filter((entry): entry is DirectoryEntry => (
        Boolean(entry) && typeof entry === 'object' && typeof (entry as DirectoryEntry).path === 'string'
      ))
    : []
  return {
    id: operation.id,
    rootPath: operation.rootPath,
    path: operation.path,
    name: operation.name,
    isDirectory: Boolean(operation.isDirectory),
    direction: operation.direction,
    itemIds,
    previewEntries,
  }
}

function persistedQueueItem(candidate: unknown, operation: TransferOperation, itemIds: Set<string>): TransferQueueItem | null {
  if (!candidate || typeof candidate !== 'object') return null
  const item = candidate as Partial<TransferQueueItem>
  if (typeof item.id !== 'string' || item.id === '' || !itemIds.has(item.id)) return null
  if (typeof item.path !== 'string' || item.path === '') return null
  if (typeof item.name !== 'string') return null
  const size = typeof item.size === 'number' && Number.isFinite(item.size) ? Math.max(0, item.size) : 0
  const transferred = typeof item.transferred === 'number' && Number.isFinite(item.transferred)
    ? Math.max(0, item.transferred)
    : 0
  return {
    id: item.id,
    operationId: operation.id,
    rootPath: operation.rootPath,
    path: item.path,
    name: item.name,
    isDirectory: Boolean(item.isDirectory),
    size,
    direction: operation.direction,
    state: 'paused',
    detail: '客户端重启，等待继续',
    transferred,
    total: typeof item.total === 'number' && Number.isFinite(item.total) ? Math.max(0, item.total) : size,
    bytesPerSecond: 0,
  }
}

// loadPersistedTransferRuns returns the active transfer queue saved before the
// client last exited. Restored operations stay paused until the user resumes
// them; the backend keeps resumable upload buffers and download staging files
// so the next request continues from the saved byte offset.
function loadPersistedTransferRuns(): PersistedTransferRun[] {
  let raw: string | null = null
  try {
    raw = window.localStorage.getItem(preferences.transferState)
  } catch {
    return []
  }
  if (!raw) return []
  try {
    const parsed = JSON.parse(raw) as { version?: unknown; runs?: unknown } | null
    if (!parsed || parsed.version !== transferStateVersion || !Array.isArray(parsed.runs)) return []
    const runs: PersistedTransferRun[] = []
    const seenOperations = new Set<string>()
    const seenItems = new Set<string>()
    for (const candidate of parsed.runs) {
      const value = candidate as { operation?: unknown; items?: unknown } | null
      const operation = persistedOperation(value?.operation)
      if (!operation || seenOperations.has(operation.id)) continue
      const itemIds = new Set(operation.itemIds)
      const items: TransferQueueItem[] = []
      for (const rawItem of Array.isArray(value?.items) ? value.items : []) {
        const item = persistedQueueItem(rawItem, operation, itemIds)
        if (!item || seenItems.has(item.id)) continue
        items.push(item)
      }
      if (items.length === 0) continue
      seenOperations.add(operation.id)
      for (const item of items) seenItems.add(item.id)
      runs.push({ operation, items })
    }
    return runs
  } catch {
    return []
  }
}

function transferItemPercent(item: TransferQueueItem) {
  if (item.state === 'success') return 100
  if (item.total <= 0) return 0
  return Math.max(0, Math.min(100, item.transferred / item.total * 100))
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

function deviceSessionLabel(session: DeviceSession) {
  const name = session.deviceName?.trim()
  if (name) return name
  return session.current ? '当前设备' : '较早登录的设备'
}

function devicePlatformLabel(platform: string) {
  switch (platform) {
    case 'darwin':
      return 'macOS'
    case 'windows':
      return 'Windows'
    case 'linux':
      return 'Linux'
    case 'ios':
      return 'iOS'
    case 'android':
      return 'Android'
    default:
      return platform || '未知平台'
  }
}

function formatLastSeen(value: string) {
  if (!value) return '刚刚活跃'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '活跃时间未知'
  const diff = Date.now() - date.getTime()
  if (diff < 60_000) return '刚刚活跃'
  if (diff < 3_600_000) return `${Math.floor(diff / 60_000)} 分钟前活跃`
  if (diff < 86_400_000) return `${Math.floor(diff / 3_600_000)} 小时前活跃`
  return `${formatDate(value)} 活跃`
}

function syncStatusLabel(status: string) {
  const labels: Record<string, string> = {
    pending: '待同步',
    synced: '已同步',
    syncing: '同步中',
    deleted: '已删除',
    error: '同步失败',
    upload: '需要上传',
    download: '需要下载',
    conflict: '同步冲突',
  }
  return labels[status] ?? status
}

function entryLocationLabel(entry: DirectoryEntry) {
  if (!entry.local) return '仅服务端'
  return entry.syncStatus === 'pending' || entry.syncStatus === 'upload'
    ? '仅本地'
    : '本地和服务端'
}

function canUploadEntries(entries: DirectoryEntry[]) {
  return entries.length > 0 && entries.every((entry) => (
    entry.local && entry.syncStatus !== 'download'
  ))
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

function LoginView({
  initialError,
  onLogin,
}: {
  initialError: string
  onLogin: (session: AuthSession) => void
}) {
  const [serverURL, setServerURL] = useState(() => (
    window.localStorage.getItem(preferences.serverURL) ?? defaultServerURL
  ))
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [loginError, setLoginError] = useState(initialError)

  const submit = async () => {
    setSubmitting(true)
    setLoginError('')
    try {
      const session = await AuthService.Login(serverURL, username, password)
      if (!session) throw new Error('服务器未返回登录会话')
      window.localStorage.setItem(preferences.serverURL, session.serverUrl)
      setPassword('')
      onLogin(session)
    } catch (reason) {
      setLoginError(reason instanceof Error ? reason.message : '登录失败')
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <main className={`login-shell${platformClassName}`}>
      <div className="login-drag-region" aria-hidden="true" />
      <section className="login-panel" aria-labelledby="login-title">
        <div className="login-brand">
          <div className="login-brand-mark"><img src="/brand/syncnest-mark.png" alt="" /></div>
          <div>
            <strong>SyncNest</strong>
            <span>桌面客户端</span>
          </div>
        </div>
        <div className="login-heading">
          <h1 id="login-title">登录</h1>
          <p>连接到你的 SyncNest Server</p>
        </div>
        <form
          className="login-form"
          onSubmit={(event) => {
            event.preventDefault()
            void submit()
          }}
        >
          <label className="login-field">
            <span>服务器地址</span>
            <div><Server size={15} /><input value={serverURL} onChange={(event) => setServerURL(event.target.value)} disabled={submitting} autoCapitalize="none" spellCheck={false} /></div>
          </label>
          <label className="login-field">
            <span>用户名</span>
            <div><UserRound size={15} /><input value={username} onChange={(event) => setUsername(event.target.value)} disabled={submitting} autoComplete="username" autoCapitalize="none" autoFocus /></div>
          </label>
          <label className="login-field">
            <span>密码</span>
            <div><LockKeyhole size={15} /><input type="password" value={password} onChange={(event) => setPassword(event.target.value)} disabled={submitting} autoComplete="current-password" /></div>
          </label>
          {loginError && <p className="login-error" role="alert"><CircleAlert size={14} />{loginError}</p>}
          <button className="login-submit" type="submit" disabled={submitting || !serverURL.trim() || !username.trim() || !password}>
            {submitting ? <RefreshCw className="spin" size={16} /> : <LogIn size={16} />}
            {submitting ? '正在登录' : '登录'}
          </button>
        </form>
      </section>
    </main>
  )
}

function EntryIcon({ entry, size }: { entry: DirectoryEntry; size: number }) {
  if (entry.isDirectory) return <Folder size={size} fill="currentColor" strokeWidth={1.6} />

  const extension = fileExtension(entry.name)
  if (imageExtensions.has(extension)) {
    return <FileImage size={size} strokeWidth={1.55} />
  }
  if (videoExtensions.has(extension)) {
    return <FileVideo size={size} strokeWidth={1.55} />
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

type GridPreviewKind = 'image' | 'video'

function gridPreviewKind(entry: DirectoryEntry): GridPreviewKind | null {
  const extension = fileExtension(entry.name)
  if (imageExtensions.has(extension)) return 'image'
  if (videoExtensions.has(extension)) return 'video'
  return null
}

function GridEntryPreview({ rootPath, entry, kind }: { rootPath: string; entry: DirectoryEntry; kind: GridPreviewKind }) {
  const cacheKey = thumbnailCacheKey(rootPath, entry, gridThumbnailWidth, gridThumbnailHeight)
  const [thumbnail, setThumbnail] = useState(() => thumbnailCache.get(cacheKey) ?? '')

  useEffect(() => {
    const cached = thumbnailCache.get(cacheKey)
    if (cached) {
      setThumbnail(cached)
      if (entry.local) syncLocalThumbnailIfMissing(rootPath, entry, cached)
      return
    }

    let cancelled = false
    setThumbnail('')
    const request = !entry.local
      ? FolderService.GetRemoteThumbnail(rootPath, entry.path)
      : createEntryThumbnail(rootPath, entry).then((result) => result?.dataURL ?? '')
    void request
      .then((dataURL) => {
        if (!dataURL) return
        thumbnailCache.set(cacheKey, dataURL)
        if (!cancelled) setThumbnail(dataURL)
        if (entry.local) syncLocalThumbnailIfMissing(rootPath, entry, dataURL)
      })
      .catch(() => undefined)
    return () => {
      cancelled = true
    }
  }, [cacheKey, entry.local, entry.path, entry.syncStatus, kind, rootPath])

  if (!thumbnail) return <EntryIcon entry={entry} size={44} />
  return (
    <img
      className="tile-thumbnail"
      src={thumbnail}
      alt=""
      draggable={false}
      onError={() => setThumbnail('')}
    />
  )
}

function ViewportGridEntryPreview({
  rootPath,
  entry,
  kind,
}: {
  rootPath: string
  entry: DirectoryEntry
  kind: GridPreviewKind
}) {
  const containerRef = useRef<HTMLSpanElement>(null)
  const [inViewport, setInViewport] = useState(false)

  useEffect(() => {
    const container = containerRef.current
    if (!container || typeof IntersectionObserver === 'undefined') {
      setInViewport(true)
      return
    }
    const observer = new IntersectionObserver(([intersection]) => {
      setInViewport(intersection?.isIntersecting ?? false)
    }, { threshold: 0.01 })
    observer.observe(container)
    return () => observer.disconnect()
  }, [])

  return (
    <span ref={containerRef} className="tile-icon thumbnail">
      {inViewport
        ? <GridEntryPreview rootPath={rootPath} entry={entry} kind={kind} />
        : <EntryIcon entry={entry} size={44} />}
      <TileSyncStatusIcon status={entry.syncStatus} />
    </span>
  )
}

function GridEntryIcon({ rootPath, entry }: { rootPath: string; entry: DirectoryEntry }) {
  const previewKind = !entry.isDirectory && !isSyncNestInternalEntry(rootPath, entry)
    ? gridPreviewKind(entry)
    : null
  if (previewKind) {
    return <ViewportGridEntryPreview rootPath={rootPath} entry={entry} kind={previewKind} />
  }
  return (
    <span className={`tile-icon${entry.isDirectory ? ' directory' : ''}`}>
      <EntryIcon entry={entry} size={44} />
      <TileSyncStatusIcon status={entry.syncStatus} />
    </span>
  )
}

function SyncStatusIcon({ status }: { status: DirectoryEntry['syncStatus'] }) {
  if (status === 'upload') {
    return <span className="sync-status upload" title="需要上传" aria-label="需要上传"><CloudUpload size={16} /></span>
  }
  if (status === 'download') {
    return <span className="sync-status download" title="需要下载" aria-label="需要下载"><CloudDownload size={16} /></span>
  }
  if (status === 'synced') {
    return <span className="sync-status synced" title="已同步" aria-label="已同步"><CheckCircle2 size={16} /></span>
  }
  if (status === 'conflict') {
    return <span className="sync-status conflict" title="同步冲突" aria-label="同步冲突"><CircleAlert size={16} /></span>
  }
  return <span className="sync-status" aria-hidden="true" />
}

function TileSyncStatusIcon({ status }: { status: DirectoryEntry['syncStatus'] }) {
  if (status === 'upload') {
    return <span className="tile-sync-status upload" title="需要上传" aria-label="需要上传"><ArrowUp size={13} strokeWidth={2.6} /></span>
  }
  if (status === 'download') {
    return <span className="tile-sync-status download" title="需要下载" aria-label="需要下载"><ArrowDown size={13} strokeWidth={2.6} /></span>
  }
  if (status === 'synced') {
    return <span className="tile-sync-status synced" title="已同步" aria-label="已同步"><Check size={13} strokeWidth={2.8} /></span>
  }
  if (status === 'conflict') {
    return <span className="tile-sync-status conflict" title="同步冲突" aria-label="同步冲突"><CircleAlert size={13} strokeWidth={2.6} /></span>
  }
  return null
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
  const selectionAnchorPath = useRef('')
  const nativeDragGesture = useRef<NativeDragGesture | null>(null)
  const folderDragGesture = useRef<FolderDragGesture | null>(null)
  const folderDragMoved = useRef(false)
  const suppressFolderClick = useRef(false)
  const loadedDirectory = useRef('')
  const fileBrowserRef = useRef<HTMLElement | null>(null)
  const marqueeCleanupRef = useRef<(() => void) | null>(null)
  const autoSyncActive = useRef(false)
  const scheduledTransfers = useRef(new Set<string>())
  const uploadLimiter = useRef(new TransferLimiter(storedTransferConcurrency(preferences.uploadConcurrency)))
  const downloadLimiter = useRef(new TransferLimiter(storedTransferConcurrency(preferences.downloadConcurrency)))
  const transferRuns = useRef(new Map<string, TransferRun>())
  const transferStateHydrationStarted = useRef(false)
  const transferStateSnapshot = useRef<PersistedTransferState | null>(null)
  const transferStateSaveTimer = useRef(0)
  const clipboardAvailabilityRequest = useRef(0)
  const [appView, setAppView] = useState<AppView>('browser')
  const [settingsSection, setSettingsSection] = useState<SettingsSection>('account')
  const [settingsQuery, setSettingsQuery] = useState('')
  const [authLoading, setAuthLoading] = useState(true)
  const [authSession, setAuthSession] = useState<AuthSession | null>(null)
  const [authError, setAuthError] = useState('')
  const [signingOut, setSigningOut] = useState(false)
  const [changePasswordOpen, setChangePasswordOpen] = useState(false)
  const [currentPassword, setCurrentPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmedPassword, setConfirmedPassword] = useState('')
  const [changingPassword, setChangingPassword] = useState(false)
  const [changePasswordError, setChangePasswordError] = useState('')
  const [changePasswordNotice, setChangePasswordNotice] = useState('')
  const [deviceSessions, setDeviceSessions] = useState<DeviceSession[]>([])
  const [deviceSessionsLoading, setDeviceSessionsLoading] = useState(false)
  const [deviceSessionError, setDeviceSessionError] = useState('')
  const [deviceSessionNotice, setDeviceSessionNotice] = useState('')
  const [revokingSessionID, setRevokingSessionID] = useState('')
  const [revokingOtherSessions, setRevokingOtherSessions] = useState(false)
  const [serverConnection, setServerConnection] = useState<ServerConnectionState>('checking')
  const [serverStatus, setServerStatus] = useState<ServerStatus | null>(null)
  const [serverWakeRequest, setServerWakeRequest] = useState(0)
  const serverCheckFailures = useRef(0)
  const [folders, setFolders] = useState<SyncedFolder[]>([])
  const [folderOrder, setFolderOrder] = useState<string[]>(() => storedFolderOrder())
  const [selectedRoot, setSelectedRoot] = useState('')
  const [currentPath, setCurrentPath] = useState('')
  const [currentDirectoryLocal, setCurrentDirectoryLocal] = useState(false)
  const [entries, setEntries] = useState<DirectoryEntry[]>([])
  const [selectedEntryPaths, setSelectedEntryPaths] = useState<string[]>([])
  const [query, setQuery] = useState('')
  const [viewMode, setViewMode] = useState<ViewMode>(() => (
    window.localStorage.getItem(preferences.viewMode) === 'grid' ? 'grid' : 'list'
  ))
  const [showHiddenFiles, setShowHiddenFiles] = useState(() => (
    storedBoolean(preferences.showHiddenFiles, false)
  ))
  const [showFileExtensions, setShowFileExtensions] = useState(() => (
    storedBoolean(preferences.showFileExtensions, false)
  ))
  const [syncHiddenFiles, setSyncHiddenFiles] = useState(() => (
    storedBoolean(preferences.syncHiddenFiles, false)
  ))
  const [compactList, setCompactList] = useState(() => (
    storedBoolean(preferences.compactList, false)
  ))
  const [autoSyncEnabled, setAutoSyncEnabled] = useState(() => (
    storedBoolean(preferences.autoSync, false)
  ))
  const [showInMenuBar, setShowInMenuBar] = useState(() => (
    storedBoolean(preferences.showInMenuBar, true)
  ))
  const [sidebarVisible, setSidebarVisible] = useState(() => (
    storedBoolean(preferences.sidebarVisible, true)
  ))
  const [uploadConcurrency, setUploadConcurrency] = useState(() => (
    storedTransferConcurrency(preferences.uploadConcurrency)
  ))
  const [downloadConcurrency, setDownloadConcurrency] = useState(() => (
    storedTransferConcurrency(preferences.downloadConcurrency)
  ))
  const [uploadSpeedLimit, setUploadSpeedLimit] = useState(() => (
    storedTransferSpeedLimit(preferences.uploadSpeedLimit)
  ))
  const [downloadSpeedLimit, setDownloadSpeedLimit] = useState(() => (
    storedTransferSpeedLimit(preferences.downloadSpeedLimit)
  ))
  const [sortField, setSortField] = useState<SortField>(storedSortField)
  const [sortDirection, setSortDirection] = useState<SortDirection>(storedSortDirection)
  const [autoSyncMessage, setAutoSyncMessage] = useState('已关闭')
  const [autoSyncError, setAutoSyncError] = useState('')
  const [autoSyncing, setAutoSyncing] = useState(false)
  const [loading, setLoading] = useState(true)
  const [browserLoading, setBrowserLoading] = useState(false)
  const [adding, setAdding] = useState(false)
  const [folderPendingRemoval, setFolderPendingRemoval] = useState<SyncedFolder | null>(null)
  const [folderPendingDeletion, setFolderPendingDeletion] = useState<SyncedFolder | null>(null)
  const [folderContextMenu, setFolderContextMenu] = useState<FolderContextMenu | null>(null)
  const [draggedFolderKey, setDraggedFolderKey] = useState('')
  const [folderDropTarget, setFolderDropTarget] = useState<{ key: string; after: boolean } | null>(null)
  const [folderPendingRename, setFolderPendingRename] = useState<SyncedFolder | null>(null)
  const [folderAlias, setFolderAlias] = useState('')
  const [renamingFolder, setRenamingFolder] = useState(false)
  const [renameError, setRenameError] = useState('')
  const [removing, setRemoving] = useState(false)
  const [removeError, setRemoveError] = useState('')
  const [deletingFolder, setDeletingFolder] = useState(false)
  const [deleteFolderError, setDeleteFolderError] = useState('')
  const [mountingFolderID, setMountingFolderID] = useState('')
  const [error, setError] = useState('')
  const [browserError, setBrowserError] = useState('')
  const [pasteError, setPasteError] = useState('')
  const [systemClipboardHasFiles, setSystemClipboardHasFiles] = useState(false)
  const [reloadKey, setReloadKey] = useState(0)
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null)
  const [checkingUpdate, setCheckingUpdate] = useState(false)
  const [installingUpdate, setInstallingUpdate] = useState(false)
  const [updateReady, setUpdateReady] = useState(false)
  const [updateNotice, setUpdateNotice] = useState<UpdateNotice | null>(null)
  const [updatePromptVisible, setUpdatePromptVisible] = useState(false)
  const [entryContextMenu, setEntryContextMenu] = useState<EntryContextMenu | null>(null)
  const [browserContextMenu, setBrowserContextMenu] = useState<BrowserContextMenu | null>(null)
  const [detailsTarget, setDetailsTarget] = useState<DirectoryEntry | null>(null)
  const [fileDetails, setFileDetails] = useState<FileDetails | null>(null)
  const [detailsLoading, setDetailsLoading] = useState(false)
  const [detailsError, setDetailsError] = useState('')
  const [entriesPendingDeletion, setEntriesPendingDeletion] = useState<DirectoryEntry[]>([])
  const [deletingEntry, setDeletingEntry] = useState(false)
  const [deleteEntryError, setDeleteEntryError] = useState('')
  const [entryPendingRename, setEntryPendingRename] = useState<DirectoryEntry | null>(null)
  const [entryName, setEntryName] = useState('')
  const [renamingEntry, setRenamingEntry] = useState(false)
  const [renameEntryError, setRenameEntryError] = useState('')
  const [draggedEntryPaths, setDraggedEntryPaths] = useState<string[]>([])
  const [dropTargetPath, setDropTargetPath] = useState('')
  const [movingEntry, setMovingEntry] = useState(false)
  const [moveConflict, setMoveConflict] = useState<MoveConflict | null>(null)
  const [moveConflictError, setMoveConflictError] = useState('')
  const [entryClipboard, setEntryClipboard] = useState<EntryClipboard | null>(null)
  const [selectionMarquee, setSelectionMarquee] = useState<SelectionMarquee | null>(null)
  const [transferQueue, setTransferQueue] = useState<TransferQueueItem[]>([])
  const [transferQueueOpen, setTransferQueueOpen] = useState(false)
  const [transferHistoryRevision, setTransferHistoryRevision] = useState(0)
  const [transferStateHydrated, setTransferStateHydrated] = useState(false)
  const [transferFilter, setTransferFilter] = useState<TransferFilter>('all')
  const [preparingTransfers, setPreparingTransfers] = useState<PreparingTransfers>({ upload: 0, download: 0 })
  const transferQueueActive = transferQueue.some((item) => (
    item.state === 'pending' || item.state === 'transferring' || item.state === 'paused'
  ))
  const uploadPreparing = preparingTransfers.upload > 0
  const downloadBusy = preparingTransfers.download > 0 || transferQueue.some((item) => (
    item.direction === 'download' && (item.state === 'pending' || item.state === 'transferring')
  ))
  const transferQueueCompleted = transferQueue.filter((item) => (
    item.state === 'success' || item.state === 'error'
  )).length
  const transferQueueSucceeded = transferQueue.filter((item) => item.state === 'success').length
  const transferQueueErrors = transferQueue.filter((item) => item.state === 'error').length
  const transferQueueProgress = transferQueue.length === 0
    ? 0
    : transferQueue.reduce((total, item) => (
        total + (item.state === 'error' ? 100 : transferItemPercent(item))
      ), 0) / transferQueue.length
  const pasteAvailable = Boolean(entryClipboard) || systemClipboardHasFiles
  const mountedFolderPaths = folders.filter((folder) => folder.mounted && folder.available).map((folder) => folder.path)
  const mountedFolderPathsKey = mountedFolderPaths.join('\0')
  const orderedFolders = useMemo(() => {
    if (folderOrder.length === 0) return folders
    const positions = new Map(folderOrder.map((key, index) => [key, index]))
    return folders
      .map((folder, index) => ({ folder, index }))
      .sort((left, right) => {
        const leftPosition = positions.get(folderPreferenceKey(left.folder))
        const rightPosition = positions.get(folderPreferenceKey(right.folder))
        if (leftPosition === undefined && rightPosition === undefined) return left.index - right.index
        if (leftPosition === undefined) return -1
        if (rightPosition === undefined) return 1
        return leftPosition - rightPosition
      })
      .map(({ folder }) => folder)
  }, [folderOrder, folders])

  const loadFolders = async () => {
    try {
      setError('')
      const result = (await FolderService.ListFolders()) ?? []
      setFolders(result)
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '无法读取文件夹列表')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    const selection = folders.find((folder) => folder.mounted && folder.available && folder.path === selectedRoot)
      ?? folders.find((folder) => folder.mounted && folder.available)
    const nextPath = selection?.path ?? ''
    if (nextPath === selectedRoot) return
    setSelectedRoot(nextPath)
    setCurrentPath(nextPath)
    setEntries([])
    setSelectedEntryPaths([])
    setQuery('')
  }, [folders, selectedRoot])

  useEffect(() => {
    if (!authSession) return
    const interval = window.setInterval(() => {
      void FolderService.ListFolders().then((result) => {
        setFolders(result ?? [])
      }).catch(() => undefined)
    }, serverCheckIntervalMS)
    return () => window.clearInterval(interval)
  }, [authSession])

  useEffect(() => {
    const serverURL = window.localStorage.getItem(preferences.serverURL) ?? defaultServerURL
    void AuthService.RestoreSession(serverURL)
      .then((session) => {
        setAuthSession(session)
        if (session) {
          window.localStorage.setItem(preferences.serverURL, session.serverUrl)
          void loadFolders()
        } else {
          setLoading(false)
        }
      })
      .catch((reason) => {
        setAuthError(reason instanceof Error ? reason.message : '无法恢复登录')
        setLoading(false)
      })
      .finally(() => setAuthLoading(false))
    void UpdateService.GetStatus().then(setUpdateStatus).catch(() => undefined)
  }, [])

  useEffect(() => {
    if (!authSession) {
      serverCheckFailures.current = 0
      setServerConnection('checking')
      setServerStatus(null)
      return
    }

    let cancelled = false
    let checking = false
    let retryTimer: number | undefined

    const recordFailure = (status?: ServerStatus) => {
      serverCheckFailures.current += 1
      if (serverCheckFailures.current >= serverCheckMaxAttempts) {
        if (status) setServerStatus(status)
        setServerConnection('offline')
        return
      }
      window.clearTimeout(retryTimer)
      retryTimer = window.setTimeout(() => void checkServer(), serverCheckRetryMS)
    }

    const checkServer = async () => {
      if (checking || cancelled) return
      checking = true
      try {
        const status = await AuthService.CheckServerStatus()
        if (cancelled) return
        if (status.state === 'unauthenticated') {
          window.clearTimeout(retryTimer)
          setAuthError(status.message || '登录已过期，请重新登录')
          setAuthSession(null)
          setAppView('browser')
          setFolders([])
          setEntries([])
          setSelectedRoot('')
          setCurrentPath('')
          void AuthService.Logout().catch(() => undefined)
          return
        }
        if (status.state === 'online') {
          window.clearTimeout(retryTimer)
          serverCheckFailures.current = 0
          setServerStatus(status)
          setServerConnection('online')
          try {
            const refreshed = (await FolderService.RefreshFolders()) ?? []
            if (!cancelled) {
              setFolders(refreshed)
              setReloadKey((key) => key + 1)
            }
          } catch (reason) {
            if (!cancelled) setError(reason instanceof Error ? reason.message : '同步文件夹列表失败')
          }
        } else {
          recordFailure(status)
        }
      } catch {
        if (!cancelled) recordFailure()
      } finally {
        checking = false
      }
    }

    serverCheckFailures.current = 0
    setServerConnection('checking')
    setServerStatus(null)
    void checkServer()

    const interval = window.setInterval(() => void checkServer(), serverCheckIntervalMS)
    const checkWhenVisible = () => {
      if (document.visibilityState === 'visible') void checkServer()
    }
    const checkWhenFocused = () => void checkServer()
    document.addEventListener('visibilitychange', checkWhenVisible)
    window.addEventListener('focus', checkWhenFocused)

    return () => {
      cancelled = true
      window.clearInterval(interval)
      window.clearTimeout(retryTimer)
      document.removeEventListener('visibilitychange', checkWhenVisible)
      window.removeEventListener('focus', checkWhenFocused)
    }
  }, [authSession, serverWakeRequest])

  useEffect(() => {
    window.localStorage.setItem(preferences.viewMode, viewMode)
  }, [viewMode])

  useEffect(() => {
    window.localStorage.setItem(preferences.showHiddenFiles, String(showHiddenFiles))
  }, [showHiddenFiles])

  useEffect(() => {
    window.localStorage.setItem(preferences.showFileExtensions, String(showFileExtensions))
  }, [showFileExtensions])

  useEffect(() => {
    window.localStorage.setItem(preferences.syncHiddenFiles, String(syncHiddenFiles))
    void FolderService.SetSyncHiddenFiles(syncHiddenFiles)
  }, [syncHiddenFiles])

  useEffect(() => {
    window.localStorage.setItem(preferences.compactList, String(compactList))
  }, [compactList])

  useEffect(() => {
    window.localStorage.setItem(preferences.autoSync, String(autoSyncEnabled))
    void SystemService.SetAutoSyncEnabled(autoSyncEnabled)
  }, [autoSyncEnabled])

  useEffect(() => {
    window.localStorage.setItem(preferences.showInMenuBar, String(showInMenuBar))
    void SystemService.SetMenuBarVisible(showInMenuBar)
  }, [showInMenuBar])

  useEffect(() => {
    window.localStorage.setItem(preferences.sidebarVisible, String(sidebarVisible))
  }, [sidebarVisible])

  useEffect(() => {
    window.localStorage.setItem(preferences.folderOrder, JSON.stringify(folderOrder))
  }, [folderOrder])

  useEffect(() => Events.On(openSettingsEvent, () => {
    setAppView('settings')
  }), [])

  useEffect(() => Events.On(autoSyncToggledEvent, (event) => {
    const enabled = event.data
    if (typeof enabled === 'boolean') setAutoSyncEnabled(enabled)
  }), [])

  useEffect(() => {
    window.localStorage.setItem(preferences.uploadConcurrency, String(uploadConcurrency))
    uploadLimiter.current.setLimit(uploadConcurrency)
  }, [uploadConcurrency])

  useEffect(() => {
    window.localStorage.setItem(preferences.downloadConcurrency, String(downloadConcurrency))
    downloadLimiter.current.setLimit(downloadConcurrency)
  }, [downloadConcurrency])

  useEffect(() => {
    window.localStorage.setItem(preferences.uploadSpeedLimit, String(uploadSpeedLimit))
    window.localStorage.setItem(preferences.downloadSpeedLimit, String(downloadSpeedLimit))
    void FolderService.SetTransferLimits(
      uploadSpeedLimit * bytesPerKiB,
      downloadSpeedLimit * bytesPerKiB,
    )
  }, [uploadSpeedLimit, downloadSpeedLimit])

  useEffect(() => {
    window.localStorage.setItem(preferences.sortField, sortField)
  }, [sortField])

  useEffect(() => {
    window.localStorage.setItem(preferences.sortDirection, sortDirection)
  }, [sortDirection])

  useEffect(() => () => marqueeCleanupRef.current?.(), [])

  useEffect(() => {
    const clearInternalClipboard = () => setEntryClipboard(null)
    window.addEventListener('blur', clearInternalClipboard)
    return () => window.removeEventListener('blur', clearInternalClipboard)
  }, [])

  useEffect(() => {
    return Events.On(folderContentsChangedEvent, (event) => {
      const change = event.data as { rootPath?: unknown } | null
      void FolderService.ListFolders().then((result) => {
        setFolders(result ?? [])
      }).catch(() => undefined)
      if (change?.rootPath === selectedRoot) {
        setReloadKey((key) => key + 1)
      }
    })
  }, [selectedRoot])

  useEffect(() => Events.On(transferProgressEvent, (event) => {
    const progress = event.data as {
      direction?: unknown
      rootPath?: unknown
      path?: unknown
      transferred?: unknown
      total?: unknown
      bytesPerSecond?: unknown
    } | null
    if ((progress?.direction !== 'upload' && progress?.direction !== 'download') ||
      typeof progress.rootPath !== 'string' || typeof progress.path !== 'string' ||
      typeof progress.transferred !== 'number' || typeof progress.total !== 'number' ||
      typeof progress.bytesPerSecond !== 'number') return

    const rootKey = normalizedTransferPath(progress.rootPath)
    const pathKey = normalizedTransferPath(progress.path)
    setTransferQueue((current) => current.map((item) => (
      (item.state === 'pending' || item.state === 'transferring') &&
      item.direction === progress.direction &&
      normalizedTransferPath(item.rootPath) === rootKey &&
      normalizedTransferPath(item.path) === pathKey
        ? {
            ...item,
            state: 'transferring',
            detail: progress.direction === 'upload' ? '正在上传' : '正在下载',
            transferred: Math.max(0, progress.transferred as number),
            total: Math.max(0, progress.total as number),
            bytesPerSecond: Math.max(0, progress.bytesPerSecond as number),
          }
        : item
    )))
  }), [])

  useEffect(() => Events.On(updateAvailableEvent, (event) => {
    const update = event.data as { version?: unknown } | null
    if (typeof update?.version !== 'string' || update.version === '') return
    const version = update.version
    setUpdateStatus((status) => status
      ? {
          ...status,
          latestVersion: version,
          state: 'available',
          updateAvailable: true,
        }
      : status)
    setUpdateNotice({ tone: 'available', message: `发现新版本 v${version}` })
    setUpdatePromptVisible(true)
    void UpdateService.GetStatus().then(setUpdateStatus).catch(() => undefined)
  }), [])

  useEffect(() => {
    if (!autoSyncEnabled) {
      setAutoSyncMessage('已关闭')
      setAutoSyncError('')
      setAutoSyncing(false)
      return
    }
    if (!authSession || serverConnection !== 'online') {
      setAutoSyncMessage('等待服务器')
      setAutoSyncing(false)
      return
    }

    if (mountedFolderPaths.length === 0) {
      setAutoSyncMessage('等待关联文件夹')
      setAutoSyncError('')
      setAutoSyncing(false)
      return
    }

    let cancelled = false
    const synchronize = async () => {
      if (autoSyncActive.current) return
      autoSyncActive.current = true
      setAutoSyncing(true)
      setAutoSyncMessage('正在同步')
      setAutoSyncError('')
      let changed = 0
      let conflicts = 0
      const failures: string[] = []
      const visited = new Set<string>()

      const synchronizeDirectory = async (
        rootPath: string,
        path: string,
        uploads: DirectoryEntry[],
        downloads: DirectoryEntry[],
      ): Promise<void> => {
        const directoryKey = `${rootPath}\0${path}`
        if (cancelled || visited.has(directoryKey)) return
        visited.add(directoryKey)

        let directoryEntries: DirectoryEntry[] = []
        try {
          directoryEntries = (await FolderService.ListDirectory(rootPath, path))?.entries ?? []
        } catch (reason) {
          failures.push(reason instanceof Error ? reason.message : '读取同步目录失败')
          return
        }
        for (const entry of directoryEntries) {
          if (cancelled) return
          if (isSyncNestInternalEntry(rootPath, entry)) continue
          if (!syncHiddenFiles && isHiddenEntry(entry)) continue
          if (entry.syncStatus === 'upload' && entry.local) {
            uploads.push(entry)
          } else if (entry.syncStatus === 'download') {
            downloads.push(entry)
          } else if (entry.syncStatus === 'conflict') {
            conflicts += 1
          } else if (entry.isDirectory) {
            await synchronizeDirectory(rootPath, entry.path, uploads, downloads)
          }
        }
      }

      try {
        for (const rootPath of mountedFolderPaths) {
          if (cancelled) break
          const uploads: DirectoryEntry[] = []
          const downloads: DirectoryEntry[] = []
          await synchronizeDirectory(rootPath, rootPath, uploads, downloads)
          if (cancelled) break
          const results = await Promise.all([
            transferEntries(rootPath, uploads, 'upload', false),
            transferEntries(rootPath, downloads, 'download', false),
          ])
          for (const result of results) {
            changed += result.transferred
            failures.push(...result.failures)
          }
        }
        if (cancelled) return
        if (failures.length > 0) {
          setAutoSyncMessage('同步失败')
          setAutoSyncError(failures[0])
        } else if (conflicts > 0) {
          setAutoSyncMessage(`${conflicts} 项冲突`)
          setAutoSyncError('冲突项目需要手动处理')
        } else if (changed > 0) {
          setAutoSyncMessage(`已同步 ${changed} 项`)
          setReloadKey((key) => key + 1)
        } else {
          setAutoSyncMessage('已是最新')
        }
      } finally {
        autoSyncActive.current = false
        if (!cancelled) setAutoSyncing(false)
      }
    }

    void synchronize()
    const interval = window.setInterval(() => void synchronize(), autoSyncIntervalMS)
    let changeTimer: number | undefined
    const stopWatchingChanges = Events.On(folderContentsChangedEvent, () => {
      window.clearTimeout(changeTimer)
      changeTimer = window.setTimeout(() => void synchronize(), autoSyncChangeDelayMS)
    })
    return () => {
      cancelled = true
      window.clearInterval(interval)
      window.clearTimeout(changeTimer)
      stopWatchingChanges()
    }
  }, [authSession, autoSyncEnabled, mountedFolderPathsKey, serverConnection, syncHiddenFiles])

  useEffect(() => {
    if (!folderPendingRemoval && !folderPendingDeletion && !folderPendingRename) return
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      if (folderPendingRemoval && !removing) setFolderPendingRemoval(null)
      if (folderPendingDeletion && !deletingFolder) setFolderPendingDeletion(null)
      if (folderPendingRename && !renamingFolder) setFolderPendingRename(null)
    }
    window.addEventListener('keydown', closeOnEscape)
    return () => window.removeEventListener('keydown', closeOnEscape)
  }, [folderPendingRemoval, folderPendingDeletion, folderPendingRename, removing, deletingFolder, renamingFolder])

  useEffect(() => {
    if (!entryContextMenu && !folderContextMenu && !browserContextMenu) return
    const closeMenu = () => {
      setEntryContextMenu(null)
      setFolderContextMenu(null)
      setBrowserContextMenu(null)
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
  }, [entryContextMenu, folderContextMenu, browserContextMenu])

  useEffect(() => {
    if (!detailsTarget && entriesPendingDeletion.length === 0 && !entryPendingRename) return
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      if (detailsTarget) setDetailsTarget(null)
      if (entriesPendingDeletion.length > 0 && !deletingEntry) setEntriesPendingDeletion([])
      if (entryPendingRename && !renamingEntry) setEntryPendingRename(null)
    }
    window.addEventListener('keydown', closeOnEscape)
    return () => window.removeEventListener('keydown', closeOnEscape)
  }, [detailsTarget, entriesPendingDeletion, entryPendingRename, deletingEntry, renamingEntry])

  useEffect(() => {
    if (!moveConflict) return
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !movingEntry) setMoveConflict(null)
    }
    window.addEventListener('keydown', closeOnEscape)
    return () => window.removeEventListener('keydown', closeOnEscape)
  }, [moveConflict, movingEntry])

  useEffect(() => {
    if (!changePasswordOpen) return
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !changingPassword) setChangePasswordOpen(false)
    }
    window.addEventListener('keydown', closeOnEscape)
    return () => window.removeEventListener('keydown', closeOnEscape)
  }, [changePasswordOpen, changingPassword])

  useEffect(() => {
    if (!selectedRoot || !currentPath) {
      loadedDirectory.current = ''
      setCurrentDirectoryLocal(false)
      setEntries([])
      setSelectedEntryPaths([])
      selectionAnchorPath.current = ''
      return
    }

    let cancelled = false
    const directoryKey = `${selectedRoot}\0${currentPath}`
    const directoryChanged = loadedDirectory.current !== directoryKey
    loadedDirectory.current = directoryKey
    if (directoryChanged) {
      setEntries([])
      setCurrentDirectoryLocal(false)
      setSelectedEntryPaths([])
      selectionAnchorPath.current = ''
    }
    setBrowserLoading(true)
    setBrowserError('')
    const request = FolderService.ListDirectory(selectedRoot, currentPath)
    void request
      .then((listing) => {
        if (!cancelled) {
          const nextEntries = listing?.entries ?? []
          const nextPaths = new Set(nextEntries.map((entry) => entry.path))
          setCurrentDirectoryLocal(Boolean(listing?.local))
          setEntries(nextEntries)
          setSelectedEntryPaths((paths) => paths.filter((path) => nextPaths.has(path)))
          if (!nextPaths.has(selectionAnchorPath.current)) selectionAnchorPath.current = ''
        }
      })
      .catch((reason) => {
        if (!cancelled) {
          setCurrentDirectoryLocal(false)
          if (directoryChanged) setEntries([])
          setBrowserError(reason instanceof Error ? reason.message : '无法读取目录内容')
        }
      })
      .finally(() => {
        if (!cancelled) setBrowserLoading(false)
      })

    return () => {
      cancelled = true
      void request.cancel()
    }
  }, [selectedRoot, currentPath, reloadKey])

  const checkForUpdates = async () => {
    setCheckingUpdate(true)
    setUpdateNotice(null)
    try {
      const status = await UpdateService.CheckForUpdates()
      setUpdateStatus(status)
      setUpdateNotice(status.updateAvailable
        ? { tone: 'available', message: `发现新版本 v${status.latestVersion}` }
        : { tone: 'success', message: `当前已是最新版本 v${status.currentVersion}` })
    } catch (reason) {
      setUpdateNotice({
        tone: 'error',
        message: reason instanceof Error ? reason.message : '检查更新失败',
      })
    } finally {
      setCheckingUpdate(false)
    }
  }

  const installUpdate = async () => {
    setInstallingUpdate(true)
    setUpdateNotice({ tone: 'available', message: '正在下载并验证新版本…' })
    try {
      await UpdateService.InstallUpdate()
      setUpdateReady(true)
      setUpdateNotice({ tone: 'success', message: '新版本已准备好，重启应用即可完成更新' })
    } catch (reason) {
      setUpdateNotice({
        tone: 'error',
        message: reason instanceof Error ? reason.message : '安装更新失败',
      })
    } finally {
      setInstallingUpdate(false)
    }
  }

  const restartToUpdate = async () => {
    setInstallingUpdate(true)
    try {
      await UpdateService.RestartToUpdate()
    } catch (reason) {
      setInstallingUpdate(false)
      setUpdateNotice({
        tone: 'error',
        message: reason instanceof Error ? reason.message : '重启更新失败',
      })
    }
  }

  const runUpdateAction = () => {
    if (updateReady) {
      void restartToUpdate()
    } else if (updateStatus?.updateAvailable) {
      void installUpdate()
    } else {
      void checkForUpdates()
    }
  }

  const completeLogin = (session: AuthSession) => {
    setAuthSession(session)
    setAuthError('')
    setLoading(true)
    void loadFolders()
  }

  const logout = async () => {
    setSigningOut(true)
    try {
      await AuthService.Logout()
      setAuthSession(null)
      setAppView('browser')
      setDeviceSessions([])
      setDeviceSessionError('')
      setDeviceSessionNotice('')
      setFolders([])
      setEntries([])
      setSelectedRoot('')
      setCurrentPath('')
      setAuthError('')
    } catch (reason) {
      setAuthError(reason instanceof Error ? reason.message : '退出登录失败')
    } finally {
      setSigningOut(false)
    }
  }

  const loadDeviceSessions = async () => {
    setDeviceSessionsLoading(true)
    setDeviceSessionError('')
    try {
      const sessions = await AuthService.ListDeviceSessions()
      setDeviceSessions(sessions ?? [])
    } catch (reason) {
      setDeviceSessionError(reason instanceof Error ? reason.message : '读取设备会话失败')
    } finally {
      setDeviceSessionsLoading(false)
    }
  }

  const revokeDeviceSession = async (session: DeviceSession) => {
    if (revokingSessionID || revokingOtherSessions) return
    setRevokingSessionID(session.id)
    setDeviceSessionError('')
    setDeviceSessionNotice('')
    try {
      await AuthService.RevokeDeviceSession(session.id)
      setDeviceSessionNotice(`已退出 ${deviceSessionLabel(session)}`)
      await loadDeviceSessions()
    } catch (reason) {
      setDeviceSessionError(reason instanceof Error ? reason.message : '退出设备失败')
    } finally {
      setRevokingSessionID('')
    }
  }

  const revokeOtherDeviceSessions = async () => {
    if (revokingOtherSessions || revokingSessionID) return
    setRevokingOtherSessions(true)
    setDeviceSessionError('')
    setDeviceSessionNotice('')
    try {
      const session = await AuthService.RevokeOtherDeviceSessions()
      if (!session) throw new Error('服务器未返回新的登录会话')
      setAuthSession(session)
      setDeviceSessionNotice('其他设备已全部退出')
      await loadDeviceSessions()
    } catch (reason) {
      setDeviceSessionError(reason instanceof Error ? reason.message : '退出其他设备失败')
    } finally {
      setRevokingOtherSessions(false)
    }
  }

  useEffect(() => {
    if (appView !== 'settings' || !authSession || serverConnection !== 'online') return
    void loadDeviceSessions()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [appView, authSession?.user.id, serverConnection])

  const openChangePassword = () => {
    setCurrentPassword('')
    setNewPassword('')
    setConfirmedPassword('')
    setChangePasswordError('')
    setChangePasswordNotice('')
    setChangePasswordOpen(true)
  }

  const changePassword = async () => {
    if (!currentPassword || !newPassword || !confirmedPassword) {
      setChangePasswordError('请填写全部密码字段')
      return
    }
    if (newPassword === currentPassword) {
      setChangePasswordError('新密码不能与当前密码相同')
      return
    }
    if (newPassword !== confirmedPassword) {
      setChangePasswordError('两次输入的新密码不一致')
      return
    }

    setChangingPassword(true)
    setChangePasswordError('')
    try {
      const session = await AuthService.ChangePassword(currentPassword, newPassword)
      if (!session) throw new Error('服务器未返回新的登录会话')
      setAuthSession(session)
      setCurrentPassword('')
      setNewPassword('')
      setConfirmedPassword('')
      setChangePasswordOpen(false)
      setChangePasswordNotice('密码已更新，其他登录会话已失效')
      void loadDeviceSessions()
    } catch (reason) {
      setChangePasswordError(reason instanceof Error ? reason.message : '修改密码失败')
    } finally {
      setChangingPassword(false)
    }
  }

  const openRoot = async (folder: SyncedFolder) => {
    if (!folder.mounted || !folder.available) {
      setMountingFolderID(folder.remoteFolderId)
      setError('')
      try {
        const mounted = await FolderService.MountFolder(folder.remoteFolderId)
        if (!mounted) return
        setFolders((current) => current.map((item) => (
          item.remoteFolderId === mounted.remoteFolderId ? mounted : item
        )))
        folder = mounted
      } catch (reason) {
        setError(reason instanceof Error ? reason.message : '关联本地文件夹失败')
        return
      } finally {
        setMountingFolderID('')
      }
    }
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
        setFolders((current) => [folder, ...current.filter((item) => item.remoteFolderId !== folder.remoteFolderId)])
        void openRoot(folder)
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '添加同步文件夹失败')
    } finally {
      setAdding(false)
    }
  }

  const requestFolderRemoval = (folder: SyncedFolder) => {
    setFolderContextMenu(null)
    setRemoveError('')
    setFolderPendingRemoval(folder)
  }

  const requestFolderDeletion = (folder: SyncedFolder) => {
    setFolderContextMenu(null)
    setDeleteFolderError('')
    setFolderPendingDeletion(folder)
  }

  const openFolderInFileManager = async (folder: SyncedFolder) => {
    setFolderContextMenu(null)
    setError('')
    try {
      await FolderService.OpenInFileManager(folder.path, folder.path)
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '无法在文件管理器中打开文件夹')
    }
  }

  const refreshClipboardAvailability = async () => {
    const request = ++clipboardAvailabilityRequest.current
    setSystemClipboardHasFiles(false)
    try {
      const paths = (await FolderService.ClipboardFiles()) ?? []
      if (request === clipboardAvailabilityRequest.current) {
        setSystemClipboardHasFiles(paths.length > 0)
      }
    } catch {
      if (request === clipboardAvailabilityRequest.current) {
        setSystemClipboardHasFiles(false)
      }
    }
  }

  const prepareFolderReorder = (event: ReactPointerEvent, folder: SyncedFolder) => {
    suppressFolderClick.current = false
    if (event.button !== 0 || !event.isPrimary || orderedFolders.length < 2) return
    folderDragGesture.current = {
      pointerId: event.pointerId,
      key: folderPreferenceKey(folder),
      startX: event.clientX,
      startY: event.clientY,
    }
    folderDragMoved.current = false
  }

  useEffect(() => {
    const finishFolderDrag = (pointerId: number) => {
      const gesture = folderDragGesture.current
      if (!gesture || gesture.pointerId !== pointerId) return null
      folderDragGesture.current = null
      setDraggedFolderKey('')
      setFolderDropTarget(null)
      if (!folderDragMoved.current) return null
      folderDragMoved.current = false
      suppressFolderClick.current = true
      return gesture
    }

    const handleFolderDragMove = (event: PointerEvent) => {
      const gesture = folderDragGesture.current
      if (!gesture || gesture.pointerId !== event.pointerId) return
      if ((event.buttons & 1) === 0) {
        finishFolderDrag(event.pointerId)
        return
      }
      if (!folderDragMoved.current) {
        if (Math.hypot(event.clientX - gesture.startX, event.clientY - gesture.startY) < 5) return
        folderDragMoved.current = true
        setDraggedFolderKey(gesture.key)
      }
      const location = folderDropLocation(event.clientX, event.clientY)
      const nextTarget = location && location.key !== gesture.key ? location : null
      setFolderDropTarget((current) => (
        current?.key === nextTarget?.key && current?.after === nextTarget?.after ? current : nextTarget
      ))
    }

    const handleFolderDragEnd = (event: PointerEvent) => {
      const gesture = finishFolderDrag(event.pointerId)
      if (!gesture) return
      const location = folderDropLocation(event.clientX, event.clientY)
      if (!location || location.key === gesture.key) return
      const next = reorderFolderKeys(orderedFolders.map(folderPreferenceKey), gesture.key, location.key, location.after)
      if (next) setFolderOrder(next)
    }

    const resetFolderDrag = () => {
      folderDragGesture.current = null
      folderDragMoved.current = false
      setDraggedFolderKey('')
      setFolderDropTarget(null)
    }

    const cancelFolderDrag = (event: PointerEvent) => {
      if (folderDragGesture.current?.pointerId !== event.pointerId) return
      resetFolderDrag()
    }

    window.addEventListener('pointermove', handleFolderDragMove, true)
    window.addEventListener('pointerup', handleFolderDragEnd, true)
    window.addEventListener('pointercancel', cancelFolderDrag, true)
    window.addEventListener('blur', resetFolderDrag)
    return () => {
      window.removeEventListener('pointermove', handleFolderDragMove, true)
      window.removeEventListener('pointerup', handleFolderDragEnd, true)
      window.removeEventListener('pointercancel', cancelFolderDrag, true)
      window.removeEventListener('blur', resetFolderDrag)
    }
  }, [orderedFolders])

  const showFolderMenu = (event: ReactMouseEvent, folder: SyncedFolder) => {
    event.preventDefault()
    setEntryContextMenu(null)
    setBrowserContextMenu(null)
    setFolderContextMenu({
      folder,
      x: Math.max(8, Math.min(event.clientX, window.innerWidth - 174)),
      y: Math.max(8, Math.min(event.clientY, window.innerHeight - 260)),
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
      setRenameError('同步文件夹名称不能为空')
      return
    }
    setRenamingFolder(true)
    setRenameError('')
    try {
      const renamed = await FolderService.RenameFolder(folderPendingRename.remoteFolderId, alias)
      if (renamed) {
        setFolders((current) => current.map((folder) => (
          folder.remoteFolderId === renamed.remoteFolderId ? renamed : folder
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
      setFolders((current) => current.map((folder) => (
        folder.remoteFolderId === folderPendingRemoval.remoteFolderId
          ? { ...folder, path: '', mounted: false }
          : folder
      )))
      setFolderPendingRemoval(null)
    } catch (reason) {
      setRemoveError(reason instanceof Error ? reason.message : '移除同步文件夹失败')
    } finally {
      setRemoving(false)
    }
  }

  const deleteFolder = async () => {
    if (!folderPendingDeletion) return
    setDeletingFolder(true)
    setDeleteFolderError('')
    try {
      await FolderService.DeleteFolder(
        folderPendingDeletion.remoteFolderId,
        folderPendingDeletion.remoteRevision,
      )
      setFolders((current) => current.filter((folder) => (
        folder.remoteFolderId !== folderPendingDeletion.remoteFolderId
      )))
      setFolderPendingDeletion(null)
    } catch (reason) {
      setDeleteFolderError(reason instanceof Error ? reason.message : '删除同步文件夹失败')
    } finally {
      setDeletingFolder(false)
    }
  }

  const showEntryMenu = (event: ReactMouseEvent, entry: DirectoryEntry) => {
    event.preventDefault()
    event.stopPropagation()
    setBrowserContextMenu(null)
    if (!selectedEntryPaths.includes(entry.path)) {
      setSelectedEntryPaths([entry.path])
      selectionAnchorPath.current = entry.path
    }
    const contextEntries = selectedEntryPaths.includes(entry.path)
      ? entries.filter((item) => selectedEntryPaths.includes(item.path))
      : [entry]
    const hasDownloadAction = contextEntries.some((item) => item.syncStatus === 'download')
    if (entry.local && entry.isDirectory) void refreshClipboardAvailability()
    setEntryContextMenu({
      entry,
      x: Math.max(8, Math.min(event.clientX, window.innerWidth - 174)),
      y: Math.max(8, Math.min(
        event.clientY,
        window.innerHeight - (entry.local ? 330 : 49) - (hasDownloadAction ? 31 : 0),
      )),
    })
  }

  async function executeTransferRun(
    run: TransferRun,
    limiter: TransferLimiter,
    failures: string[],
    reportBrowserErrors: boolean,
  ): Promise<boolean> {
    const operation = run.operation
    const operationItemIds = new Set(operation.itemIds)
    try {
      while (true) {
        if (run.status === 'cancelled') return false
        if (run.status === 'paused') {
          // Release the concurrency slot while paused so queued tasks can run.
          run.resume = () => {
            void limiter.run(() => executeTransferRun(run, limiter, failures, reportBrowserErrors))
          }
          return false
        }
        if (run.status !== 'queued') return false

        run.status = 'running'
        run.taskID = `${operation.id}-${++transferTaskSequence}`
        setTransferQueue((current) => current.map((item) => (
          operationItemIds.has(item.id)
            ? {
              ...item,
              state: operation.isDirectory && !item.isDirectory ? 'pending' : 'transferring',
              detail: operation.isDirectory && !item.isDirectory
                ? '等待传输'
                : operation.direction === 'upload' ? '正在上传' : '正在下载',
              transferred: item.transferred,
              bytesPerSecond: 0,
            }
            : item
        )))

        try {
          let existing = false
          if (operation.direction === 'upload') {
            const result = await FolderService.UploadEntryWithTask(
              run.taskID,
              operation.rootPath,
              operation.path,
            )
            if (!result) throw new Error('SyncNest Server 未返回上传结果')
            existing = !operation.isDirectory && result.existing > 0
            await uploadEntryThumbnails(operation)
          } else {
            const result = await FolderService.DownloadEntryWithTask(
              run.taskID,
              operation.rootPath,
              operation.path,
            )
            if (!result) throw new Error('SyncNest Server 未返回下载结果')
          }
          run.status = 'done'
          setTransferQueue((current) => current.map((item) => (
            operationItemIds.has(item.id)
              ? {
                ...item,
                state: 'success',
                transferred: item.total,
                bytesPerSecond: 0,
                detail: item.isDirectory
                  ? '空文件夹创建完成'
                  : existing ? '已存在，秒传完成' : '传输完成',
              }
              : item
          )))
          if (operation.direction === 'download') {
            setEntries((current) => current.map((item) => (
              item.path === operation.path ? { ...item, local: true, syncStatus: 'synced' } : item
            )))
          }
          if (run.wasPaused) setReloadKey((key) => key + 1)
          return true
        } catch (reason) {
          const status = currentTransferStatus(run)
          if (status === 'paused') continue
          if (status === 'cancelled') return false
          const message = reason instanceof Error
            ? reason.message
            : `“${operation.name}”${operation.direction === 'upload' ? '上传' : '下载'}失败`
          failures.push(`“${operation.name}”：${message}`)
          if (run.wasPaused && reportBrowserErrors) setBrowserError(`“${operation.name}”：${message}`)
          run.status = 'done'
          setTransferQueue((current) => current.map((item) => (
            operationItemIds.has(item.id)
              ? { ...item, state: 'error', detail: message, bytesPerSecond: 0 }
              : item
          )))
          return false
        } finally {
          run.taskID = ''
        }
      }
    } finally {
      if (run.status !== 'paused') {
        scheduledTransfers.current.delete(transferScheduleKey(operation))
        if (transferRuns.current.get(operation.id) === run) {
          transferRuns.current.delete(operation.id)
        }
        setTransferHistoryRevision((revision) => revision + 1)
      }
    }
  }

  async function transferEntries(
    rootPath: string,
    requestedEntries: DirectoryEntry[],
    direction: TransferDirection,
    reportBrowserErrors = true,
  ) {
    const eligibleEntries = (direction === 'upload'
      ? requestedEntries.filter((entry) => entry.local && entry.syncStatus !== 'download')
      : requestedEntries.filter((entry) => entry.syncStatus === 'download'))
      .filter((entry) => !isSyncNestInternalEntry(rootPath, entry))
      .filter((entry) => !scheduledTransfers.current.has(
        `${direction}\0${normalizedTransferPath(rootPath)}\0${normalizedTransferPath(entry.path)}`,
      ))
    if (eligibleEntries.length === 0) {
      return { transferred: 0, failures: [] as string[] }
    }

    const scheduledKeys: string[] = []
    for (const entry of eligibleEntries) {
      const key = `${direction}\0${normalizedTransferPath(rootPath)}\0${normalizedTransferPath(entry.path)}`
      scheduledTransfers.current.add(key)
      scheduledKeys.push(key)
    }

    setPreparingTransfers((current) => ({ ...current, [direction]: current[direction] + 1 }))
    setEntryContextMenu(null)
    if (reportBrowserErrors) setBrowserError('')
    let transferred = 0
    const failures: string[] = []
    let operations: TransferOperation[] = []
    try {
      const batch = await prepareTransferBatch(
        rootPath,
        eligibleEntries,
        direction,
        syncHiddenFiles,
      )
      operations = batch.operations
      setTransferQueue((current) => (
        current.some((item) => item.state === 'pending' || item.state === 'transferring' || item.state === 'paused')
          ? [...current, ...batch.queueItems]
          : batch.queueItems
      ))
      setTransferQueueOpen(true)
    } catch (reason) {
      const message = reason instanceof Error ? reason.message : '无法准备传输队列'
      failures.push(message)
      if (reportBrowserErrors) setBrowserError(message)
      for (const key of scheduledKeys) scheduledTransfers.current.delete(key)
      return { transferred, failures }
    } finally {
      setPreparingTransfers((current) => ({
        ...current,
        [direction]: Math.max(0, current[direction] - 1),
      }))
    }

    const limiter = direction === 'upload' ? uploadLimiter.current : downloadLimiter.current
    const outcomes = await Promise.all(operations.map((operation) => {
      const run: TransferRun = {
        operation,
        status: 'queued',
        taskID: '',
      }
      transferRuns.current.set(operation.id, run)
      return limiter.run(() => executeTransferRun(run, limiter, failures, reportBrowserErrors))
    }))
    transferred = outcomes.filter(Boolean).length

    if (transferred > 0) setReloadKey((key) => key + 1)
    if (reportBrowserErrors && failures.length > 0) {
      setBrowserError(failures.length === 1
        ? failures[0]
        : `${failures.length} 个项目传输失败：${failures[0]}`)
    }
    return { transferred, failures }
  }

  const uploadEntries = (entriesToUpload: DirectoryEntry[]) => (
    transferEntries(selectedRoot, entriesToUpload, 'upload')
  )

  const pauseTransferOperation = (operationId: string) => {
    const run = transferRuns.current.get(operationId)
    if (!run || run.status === 'paused' || run.status === 'cancelled' || run.status === 'done') return
    run.status = 'paused'
    const itemIds = new Set(run.operation.itemIds)
    setTransferQueue((current) => current.map((item) => (
      itemIds.has(item.id)
        ? { ...item, state: 'paused', detail: '已暂停', bytesPerSecond: 0 }
        : item
    )))
    if (run.taskID) {
      void FolderService.PauseTransfer(run.taskID).catch(() => undefined)
    }
  }

  const resumeTransferOperation = (operationId: string) => {
    const run = transferRuns.current.get(operationId)
    if (!run || run.status !== 'paused') return
    run.status = 'queued'
    run.wasPaused = true
    const itemIds = new Set(run.operation.itemIds)
    setTransferQueue((current) => current.map((item) => (
      itemIds.has(item.id)
        ? { ...item, state: 'pending', detail: '等待继续传输', transferred: item.transferred, bytesPerSecond: 0 }
        : item
    )))
    const resume = run.resume
    run.resume = undefined
    resume?.()
  }

  const deleteTransferOperation = (operationId: string) => {
    const run = transferRuns.current.get(operationId)
    if (!run) return
    run.status = 'cancelled'
    if (run.taskID) {
      void FolderService.PauseTransfer(run.taskID).catch(() => undefined)
    }
    const resume = run.resume
    run.resume = undefined
    resume?.()
    transferRuns.current.delete(operationId)
    const itemIds = new Set(run.operation.itemIds)
    setTransferQueue((current) => current.filter((item) => !itemIds.has(item.id)))
    scheduledTransfers.current.delete(transferScheduleKey(run.operation))
    setTransferHistoryRevision((revision) => revision + 1)
  }

  const persistTransferStateSnapshot = () => {
    const snapshot = transferStateSnapshot.current
    if (!snapshot) return
    try {
      window.localStorage.setItem(preferences.transferState, JSON.stringify(snapshot))
    } catch {
      // The queue keeps running in memory when storage is unavailable or full.
    }
  }

  // Restore in-flight queue rows that were saved before the client last exited.
  // Resumable backend state lets restored runs continue from their saved offset
  // once the user resumes them.
  useEffect(() => {
    if (transferStateHydrationStarted.current) {
      setTransferStateHydrated(true)
      return
    }
    transferStateHydrationStarted.current = true
    const restored = loadPersistedTransferRuns()
    if (restored.length > 0) {
      const restoredItems: TransferQueueItem[] = []
      for (const entry of restored) {
        const operation = entry.operation
        const limiter = operation.direction === 'upload' ? uploadLimiter.current : downloadLimiter.current
        const run: TransferRun = { operation, status: 'paused', taskID: '' }
        run.resume = () => {
          void limiter.run(() => executeTransferRun(run, limiter, [], true))
        }
        transferRuns.current.set(operation.id, run)
        scheduledTransfers.current.add(transferScheduleKey(operation))
        restoredItems.push(...entry.items)
      }
      setTransferQueue((current) => (
        current.length > 0 ? [...restoredItems, ...current] : restoredItems
      ))
      setTransferQueueOpen(true)
    }
    setTransferStateHydrated(true)
    // executeTransferRun only reads stable setters and refs on resume.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // Persist only rows that are still queued, transferring, or paused. Finished
  // and failed transfers already live in the backend transfer history.
  useEffect(() => {
    if (!transferStateHydrated) return
    const runs = new Map<string, PersistedTransferRun>()
    for (const item of transferQueue) {
      if (!activeTransferItem(item)) continue
      let entry = runs.get(item.operationId)
      if (!entry) {
        const operation = transferRuns.current.get(item.operationId)?.operation
        if (!operation) continue
        entry = { operation, items: [] }
        runs.set(item.operationId, entry)
      }
      entry.items.push(item)
    }
    transferStateSnapshot.current = {
      version: transferStateVersion,
      savedAt: Date.now(),
      runs: [...runs.values()],
    }
    if (transferStateSaveTimer.current !== 0) return
    transferStateSaveTimer.current = window.setTimeout(() => {
      transferStateSaveTimer.current = 0
      persistTransferStateSnapshot()
    }, transferStateSaveDelayMS)
  }, [transferQueue, transferStateHydrated])

  useEffect(() => {
    const flush = () => {
      if (transferStateSaveTimer.current !== 0) {
        window.clearTimeout(transferStateSaveTimer.current)
        transferStateSaveTimer.current = 0
      }
      persistTransferStateSnapshot()
    }
    const handleVisibilityChange = () => {
      if (document.visibilityState === 'hidden') flush()
    }
    window.addEventListener('pagehide', flush)
    window.addEventListener('beforeunload', flush)
    document.addEventListener('visibilitychange', handleVisibilityChange)
    return () => {
      window.removeEventListener('pagehide', flush)
      window.removeEventListener('beforeunload', flush)
      document.removeEventListener('visibilitychange', handleVisibilityChange)
      flush()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const showBrowserMenu = (event: ReactMouseEvent) => {
    event.preventDefault()
    void refreshClipboardAvailability()
    setEntryContextMenu(null)
    setFolderContextMenu(null)
    setSelectedEntryPaths([])
    selectionAnchorPath.current = ''
    setBrowserContextMenu({
      x: Math.max(8, Math.min(event.clientX, window.innerWidth - 174)),
      y: Math.max(8, Math.min(event.clientY, window.innerHeight - 80)),
    })
  }

  const refreshCurrentDirectory = () => {
    setBrowserContextMenu(null)
    setReloadKey((key) => key + 1)
  }

  const showFileDetails = async (entry: DirectoryEntry) => {
    const request = ++detailsRequest.current
    setEntryContextMenu(null)
    setDetailsTarget(entry)
    setFileDetails(null)
    setDetailsError('')
    if (!entry.local) {
      setFileDetails({
        name: entry.name,
        path: entry.path,
        entryType: entry.isDirectory ? 'directory' : 'file',
        size: entry.size,
        contentHash: '',
        syncStatus: entry.syncStatus,
        createdAt: '',
        modifiedAt: entry.modifiedAt,
        indexedAt: '',
        permissions: '',
      })
      setDetailsLoading(false)
      return
    }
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

  const downloadEntries = (entriesToDownload: DirectoryEntry[]) => (
    transferEntries(selectedRoot, entriesToDownload, 'download')
  )

  const openEntryInFileManager = async (entry: DirectoryEntry) => {
    setEntryContextMenu(null)
    setBrowserError('')
    try {
      await FolderService.OpenInFileManager(selectedRoot, entry.path)
    } catch (reason) {
      setBrowserError(reason instanceof Error ? reason.message : '无法在文件管理器中打开项目')
    }
  }

  const requestEntryDeletion = (entriesToDelete: DirectoryEntry[]) => {
    setEntryContextMenu(null)
    setDeleteEntryError('')
    setEntriesPendingDeletion(entriesToDelete)
  }

  const requestEntryRename = (entry: DirectoryEntry) => {
    setEntryContextMenu(null)
    setRenameEntryError('')
    setEntryName(entry.name)
    setEntryPendingRename(entry)
  }

  const renameEntry = async () => {
    if (!entryPendingRename) return
    const name = entryName.trim()
    if (!name) {
      setRenameEntryError('名称不能为空')
      return
    }

    setRenamingEntry(true)
    setRenameEntryError('')
    try {
      await FolderService.RenameEntry(selectedRoot, entryPendingRename.path, name)
      const oldPath = entryPendingRename.path
      const separator = oldPath.includes('\\') ? '\\' : '/'
      const parentEnd = Math.max(oldPath.lastIndexOf('/'), oldPath.lastIndexOf('\\'))
      const newPath = `${oldPath.slice(0, parentEnd)}${separator}${name}`
      const replacePath = (path: string) => (
        path === oldPath || path.startsWith(`${oldPath}${separator}`)
          ? `${newPath}${path.slice(oldPath.length)}`
          : path
      )
      setEntries((current) => current.map((entry) => (
        entry.path === oldPath ? { ...entry, name, path: newPath } : entry
      )))
      setSelectedEntryPaths((current) => current.map(replacePath))
      setEntryClipboard((current) => current ? {
        ...current,
        entries: current.entries.map((entry) => ({
          ...entry,
          path: replacePath(entry.path),
          name: entry.path === oldPath ? name : entry.name,
        })),
      } : null)
      setEntryPendingRename(null)
      setReloadKey((key) => key + 1)
    } catch (reason) {
      setRenameEntryError(reason instanceof Error ? reason.message : '重命名失败')
    } finally {
      setRenamingEntry(false)
    }
  }

  const deleteEntry = async () => {
    if (entriesPendingDeletion.length === 0) return
    setDeletingEntry(true)
    setDeleteEntryError('')
    const deletedPaths = new Set<string>()
    const failures: Array<{ entry: DirectoryEntry; message: string }> = []
    for (const entry of entriesPendingDeletion) {
      try {
        await FolderService.DeleteEntry(selectedRoot, entry.path)
        deletedPaths.add(entry.path)
      } catch (reason) {
        failures.push({
          entry,
          message: reason instanceof Error ? reason.message : '删除文件失败',
        })
      }
    }
    if (deletedPaths.size > 0) {
      setEntries((current) => current.filter((entry) => !deletedPaths.has(entry.path)))
      setSelectedEntryPaths((current) => current.filter((path) => !deletedPaths.has(path)))
      if (deletedPaths.has(selectionAnchorPath.current)) selectionAnchorPath.current = ''
      setReloadKey((key) => key + 1)
    }
    if (failures.length === 0) {
      setEntriesPendingDeletion([])
    } else {
      setEntriesPendingDeletion(failures.map(({ entry }) => entry))
      setDeleteEntryError(failures.length === 1
        ? `“${failures[0].entry.name}”：${failures[0].message}`
        : `${failures.length} 个项目删除失败：“${failures[0].entry.name}”：${failures[0].message}`)
    }
    setDeletingEntry(false)
  }

  const setClipboardEntries = async (selected: DirectoryEntry[], mode: 'copy' | 'move') => {
    if (selected.length === 0 || selected.some((item) => !item.local)) return
    const paths = selected.map((item) => item.path)
    setEntryClipboard({
      mode,
      rootPath: selectedRoot,
      entries: selected.map((item) => ({ path: item.path, name: item.name })),
    })
    setEntryContextMenu(null)
    if (mode !== 'copy') return
    try {
      await FolderService.SetClipboardFiles(selectedRoot, paths)
    } catch (reason) {
      setBrowserError(reason instanceof Error ? reason.message : '无法将文件复制到系统剪贴板')
    }
  }

  const setClipboardFromEntry = (entry: DirectoryEntry, mode: 'copy' | 'move') => {
    const paths = selectedEntryPaths.includes(entry.path) ? selectedEntryPaths : [entry.path]
    const selected = entries.filter((item) => paths.includes(item.path))
    void setClipboardEntries(selected, mode)
  }

  const reportPasteError = (message: string, placement: PasteErrorPlacement) => {
    if (placement === 'top') {
      setPasteError(message)
    } else {
      setBrowserError(message)
    }
  }

  const clearPasteError = (placement: PasteErrorPlacement) => {
    if (placement === 'top') {
      setPasteError('')
    } else {
      setBrowserError('')
    }
  }

  const pasteClipboard = async (
    destinationPath: string,
    destinationName: string,
    errorPlacement: PasteErrorPlacement = 'browser',
  ) => {
    if (!entryClipboard || movingEntry) return
    if (entryClipboard.rootPath !== selectedRoot) {
      reportPasteError('当前仅支持在同一个同步文件夹内复制或移动', errorPlacement)
      return
    }

    setEntryContextMenu(null)
    setBrowserContextMenu(null)
    setMovingEntry(true)
    clearPasteError(errorPlacement)
    try {
      const sourcePaths = entryClipboard.entries.map((entry) => entry.path)
      const result = entryClipboard.mode === 'copy'
        ? await FolderService.CopyEntries(selectedRoot, sourcePaths, destinationPath, false)
        : await FolderService.MoveEntries(selectedRoot, sourcePaths, destinationPath)
      if (result?.conflict) {
        setMoveConflictError('')
        setMoveConflict({
          operation: entryClipboard.mode === 'copy' ? '复制' : '移动',
          sourceNames: entryClipboard.entries.map((entry) => entry.name),
          destinationName,
          existingNames: result.existingNames?.length
            ? result.existingNames
            : [result.existingName || entryClipboard.entries[0].name],
          overwriteRequest: entryClipboard.mode === 'copy' && result.overwritable
            ? {
                kind: 'copy',
                rootPath: selectedRoot,
                sourcePaths,
                destinationPath,
                errorPlacement,
              }
            : undefined,
        })
        return
      }
      if (!result?.moved) throw new Error(`${entryClipboard.mode === 'copy' ? '复制' : '移动'}文件失败`)
      if (entryClipboard.mode === 'move') {
        const movedPaths = new Set(sourcePaths)
        setEntries((current) => current.filter((entry) => !movedPaths.has(entry.path)))
        setSelectedEntryPaths([])
        selectionAnchorPath.current = ''
        setEntryClipboard(null)
      }
      setReloadKey((key) => key + 1)
    } catch (reason) {
      reportPasteError(reason instanceof Error ? reason.message : '粘贴文件失败', errorPlacement)
    } finally {
      setMovingEntry(false)
    }
  }

  const importExternalEntries = async (
    rootPath: string,
    sourcePaths: string[],
    destinationPath: string,
    destinationName: string,
    errorPlacement: PasteErrorPlacement = 'browser',
  ) => {
    if (movingEntry || rootPath !== selectedRoot || sourcePaths.length === 0) return
    setEntryContextMenu(null)
    setBrowserContextMenu(null)
    setMovingEntry(true)
    clearPasteError(errorPlacement)
    try {
      const result = await FolderService.DropEntries(rootPath, sourcePaths, destinationPath, false)
      if (result?.conflict) {
        setMoveConflictError('')
        setMoveConflict({
          operation: '导入',
          sourceNames: sourcePaths.map(fileNameFromPath),
          destinationName,
          existingNames: result.existingNames?.length
            ? result.existingNames
            : [result.existingName || fileNameFromPath(sourcePaths[0])],
          overwriteRequest: result.overwritable
            ? {
                kind: 'import',
                rootPath,
                sourcePaths,
                destinationPath,
                errorPlacement,
              }
            : undefined,
        })
        return
      }
      if (!result?.moved) throw new Error('导入文件失败')
      setSelectedEntryPaths([])
      selectionAnchorPath.current = ''
      setReloadKey((key) => key + 1)
    } catch (reason) {
      reportPasteError(reason instanceof Error ? reason.message : '导入文件失败', errorPlacement)
    } finally {
      setMovingEntry(false)
    }
  }

  const overwriteConflictingFiles = async () => {
    const request = moveConflict?.overwriteRequest
    if (!request || movingEntry) return

    setMovingEntry(true)
    setMoveConflictError('')
    clearPasteError(request.errorPlacement)
    try {
      const result = request.kind === 'copy'
        ? await FolderService.CopyEntries(
            request.rootPath,
            request.sourcePaths,
            request.destinationPath,
            true,
          )
        : await FolderService.DropEntries(
            request.rootPath,
            request.sourcePaths,
            request.destinationPath,
            true,
          )
      if (!result?.moved) throw new Error('覆盖文件失败')
      setMoveConflict(null)
      setSelectedEntryPaths([])
      selectionAnchorPath.current = ''
      setReloadKey((key) => key + 1)
    } catch (reason) {
      setMoveConflictError(reason instanceof Error ? reason.message : '覆盖文件失败')
    } finally {
      setMovingEntry(false)
    }
  }

  const pasteFromSystemClipboard = async (
    destinationPath: string,
    destinationName: string,
    errorPlacement: PasteErrorPlacement = 'browser',
  ) => {
    if (movingEntry) return
    if (entryClipboard) {
      await pasteClipboard(destinationPath, destinationName, errorPlacement)
      return
    }
    clearPasteError(errorPlacement)
    try {
      const externalPaths = (await FolderService.ClipboardFiles()) ?? []
      setSystemClipboardHasFiles(externalPaths.length > 0)
      if (externalPaths.length > 0) {
        await importExternalEntries(
          selectedRoot,
          externalPaths,
          destinationPath,
          destinationName,
          errorPlacement,
        )
        return
      }
    } catch (reason) {
      setSystemClipboardHasFiles(false)
      reportPasteError(
        reason instanceof Error ? reason.message : '无法读取系统剪贴板',
        errorPlacement,
      )
      return
    }
    reportPasteError('剪贴板中没有可粘贴的文件', errorPlacement)
  }

  useEffect(() => {
    if (appView !== 'browser') return
    const handleClipboardShortcut = (event: KeyboardEvent) => {
      if (!(event.metaKey || event.ctrlKey) || event.altKey) return
      if (event.target instanceof HTMLInputElement || event.target instanceof HTMLTextAreaElement) return
      const key = event.key.toLocaleLowerCase()
      if ((key === 'c' || key === 'x') && selectedEntryPaths.length > 0) {
        const selected = entries.filter((entry) => selectedEntryPaths.includes(entry.path))
        if (selected.length === 0 || selected.some((entry) => !entry.local)) return
        event.preventDefault()
        void setClipboardEntries(selected, key === 'c' ? 'copy' : 'move')
      } else if (key === 'v' && currentPath && currentDirectoryLocal && !movingEntry) {
        event.preventDefault()
        const segments = currentPath.split(/[\\/]/).filter(Boolean)
        void pasteFromSystemClipboard(
          currentPath,
          segments[segments.length - 1] ?? '当前目录',
          'top',
        )
      }
    }
    window.addEventListener('keydown', handleClipboardShortcut)
    return () => window.removeEventListener('keydown', handleClipboardShortcut)
  }, [appView, currentDirectoryLocal, currentPath, entries, entryClipboard, movingEntry, selectedEntryPaths, selectedRoot])

  const prepareNativeEntryDrag = (event: ReactPointerEvent, entry: DirectoryEntry) => {
    if (!System.IsMac() || event.button !== 0 || !event.isPrimary || movingEntry || !entry.local) return
    const paths = selectedEntryPaths.includes(entry.path) ? selectedEntryPaths : [entry.path]
    const draggedEntries = entries.filter((item) => paths.includes(item.path))
    if (draggedEntries.length !== paths.length || draggedEntries.some((item) => !item.local)) return
    nativeDragGesture.current = {
      pointerId: event.pointerId,
      startX: event.clientX,
      startY: event.clientY,
      rootPath: selectedRoot,
      paths,
      selectPath: selectedEntryPaths.includes(entry.path) ? null : entry.path,
    }
  }

  useEffect(() => {
    const clearNativeDragGesture = (event: PointerEvent) => {
      if (nativeDragGesture.current?.pointerId === event.pointerId) {
        nativeDragGesture.current = null
      }
    }
    const startNativeDrag = (event: PointerEvent) => {
      const gesture = nativeDragGesture.current
      if (!gesture || gesture.pointerId !== event.pointerId) return
      if ((event.buttons & 1) === 0) {
        nativeDragGesture.current = null
        return
      }
      if (Math.hypot(event.clientX - gesture.startX, event.clientY - gesture.startY) < 6) return

      nativeDragGesture.current = null
      event.preventDefault()
      event.stopPropagation()
      setDraggedEntryPaths(gesture.paths)
      if (gesture.selectPath) {
        setSelectedEntryPaths([gesture.selectPath])
        selectionAnchorPath.current = gesture.selectPath
      }
      void FolderService.StartFileDrag(gesture.rootPath, gesture.paths).catch((reason) => {
        setBrowserError(reason instanceof Error ? reason.message : '无法启动系统文件拖拽')
      }).finally(() => {
        setDraggedEntryPaths([])
        setDropTargetPath('')
      })
    }

    window.addEventListener('pointermove', startNativeDrag, true)
    window.addEventListener('pointerup', clearNativeDragGesture, true)
    window.addEventListener('pointercancel', clearNativeDragGesture, true)
    return () => {
      window.removeEventListener('pointermove', startNativeDrag, true)
      window.removeEventListener('pointerup', clearNativeDragGesture, true)
      window.removeEventListener('pointercancel', clearNativeDragGesture, true)
    }
  }, [])

  const startEntryDrag = (event: ReactDragEvent, entry: DirectoryEntry) => {
    const paths = selectedEntryPaths.includes(entry.path) ? selectedEntryPaths : [entry.path]
    const draggedEntries = entries.filter((item) => paths.includes(item.path))
    if (movingEntry || !entry.local || draggedEntries.some((item) => !item.local)) {
      event.preventDefault()
      return
    }
    setDraggedEntryPaths(paths)
    if (!selectedEntryPaths.includes(entry.path)) {
      setSelectedEntryPaths([entry.path])
      selectionAnchorPath.current = entry.path
    }
    const fileURLs = paths.map(fileURLFromPath)
    event.dataTransfer.clearData()
    event.dataTransfer.effectAllowed = 'copyMove'
    event.dataTransfer.setData('text/uri-list', fileURLs.join('\r\n'))
    if (paths.length === 1) {
      event.dataTransfer.setData(
        'DownloadURL',
        `application/octet-stream:${fileNameFromPath(paths[0])}:${fileURLs[0]}`,
      )
    }
    void FolderService.SetClipboardFiles(selectedRoot, paths).catch((reason) => {
      setBrowserError(reason instanceof Error ? reason.message : '无法准备文件拖拽')
    })
  }

  const allowFolderDrop = (event: ReactDragEvent, destination: DirectoryEntry) => {
    if (!destination.local || !destination.isDirectory || draggedEntryPaths.length === 0 || draggedEntryPaths.includes(destination.path) || movingEntry) return
    event.preventDefault()
    event.stopPropagation()
    event.dataTransfer.dropEffect = 'move'
    setDropTargetPath(destination.path)
  }

  const leaveFolderDropTarget = (event: ReactDragEvent, destination: DirectoryEntry) => {
    const nextTarget = event.relatedTarget
    if (nextTarget instanceof Node && event.currentTarget.contains(nextTarget)) return
    if (dropTargetPath === destination.path) setDropTargetPath('')
  }

  const moveEntry = async (event: ReactDragEvent, destination: DirectoryEntry) => {
    if (Array.from(event.dataTransfer.types).includes('Files')) return
    event.preventDefault()
    event.stopPropagation()
    const sources = entries.filter((entry) => draggedEntryPaths.includes(entry.path))
    setDropTargetPath('')
    if (sources.length === 0 || sources.some((source) => !source.local) || !destination.local || !destination.isDirectory || draggedEntryPaths.includes(destination.path)) return

    setMovingEntry(true)
    setBrowserError('')
    try {
      const result = await FolderService.MoveEntries(
        selectedRoot,
        sources.map((source) => source.path),
        destination.path,
      )
      if (result?.conflict) {
        setMoveConflictError('')
        setMoveConflict({
          operation: '移动',
          sourceNames: sources.map((source) => source.name),
          destinationName: destination.name,
          existingNames: result.existingNames?.length
            ? result.existingNames
            : [result.existingName || sources[0].name],
        })
        return
      }
      if (!result?.moved) throw new Error('移动文件失败')
      const movedPaths = new Set(sources.map((source) => source.path))
      setEntries((current) => current.filter((entry) => !movedPaths.has(entry.path)))
      setSelectedEntryPaths([])
      selectionAnchorPath.current = ''
      setReloadKey((key) => key + 1)
    } catch (reason) {
      setBrowserError(reason instanceof Error ? reason.message : '移动文件失败')
    } finally {
      setMovingEntry(false)
      setDraggedEntryPaths([])
    }
  }

  const finishEntryDrag = () => {
    setDraggedEntryPaths([])
    setDropTargetPath('')
  }

  useEffect(() => Events.On(externalFilesDroppedEvent, (event) => {
    const payload = event.data as {
      rootPath?: unknown
      destinationPath?: unknown
      files?: unknown
    } | null
    if (
      typeof payload?.rootPath !== 'string'
      || typeof payload.destinationPath !== 'string'
      || !Array.isArray(payload.files)
      || !payload.files.every((path) => typeof path === 'string')
    ) return
    void importExternalEntries(
      payload.rootPath,
      payload.files,
      payload.destinationPath,
      fileNameFromPath(payload.destinationPath),
    )
  }), [movingEntry, selectedRoot])

  const selectedFolder = folders.find((folder) => folder.path === selectedRoot)
  const breadcrumbs = useMemo(
    () => createBreadcrumbs(selectedFolder, currentPath),
    [selectedFolder, currentPath],
  )
  const visibleEntries = useMemo(() => {
    const keyword = query.trim().toLocaleLowerCase()
    const filtered = entries.filter((entry) => {
      if (!showHiddenFiles && entry.name.startsWith('.')) return false
      return !keyword || entry.name.toLocaleLowerCase().includes(keyword)
    })
    const compare = (left: DirectoryEntry, right: DirectoryEntry) => {
      let result = 0
      switch (sortField) {
        case 'kind':
          result = nameCollator.compare(fileKind(left), fileKind(right))
          break
        case 'size':
          result = left.size - right.size
          break
        case 'modifiedAt':
          result = (Date.parse(left.modifiedAt) || 0) - (Date.parse(right.modifiedAt) || 0)
          break
        case 'syncStatus':
          result = nameCollator.compare(syncStatusLabel(left.syncStatus), syncStatusLabel(right.syncStatus))
          break
        default:
          result = nameCollator.compare(
            entryDisplayName(left, showFileExtensions),
            entryDisplayName(right, showFileExtensions),
          )
      }
      if (result === 0 && sortField !== 'name') {
        result = nameCollator.compare(
          entryDisplayName(left, showFileExtensions),
          entryDisplayName(right, showFileExtensions),
        )
      }
      return sortDirection === 'ascending' ? result : -result
    }
    return [...filtered].sort(compare)
  }, [entries, query, showFileExtensions, showHiddenFiles, sortDirection, sortField])
  const selectedEntries = visibleEntries.filter((entry) => selectedEntryPaths.includes(entry.path))
  const selectedEntry = selectedEntries.length === 1 ? selectedEntries[0] : undefined
  const contextMenuEntries = entryContextMenu
    ? selectedEntryPaths.includes(entryContextMenu.entry.path)
      ? entries.filter((entry) => selectedEntryPaths.includes(entry.path))
      : [entryContextMenu.entry]
    : []
  const contextDownloadEntries = contextMenuEntries.filter((entry) => entry.syncStatus === 'download')
  const contextCanUpload = canUploadEntries(contextMenuEntries)
  const hasFilteredEntries = visibleEntries.length !== entries.length

  const changeSortField = (field: SortField) => {
    if (field === sortField) {
      setSortDirection((direction) => direction === 'ascending' ? 'descending' : 'ascending')
      return
    }
    setSortField(field)
    setSortDirection('ascending')
  }

  const selectEntry = (event: ReactMouseEvent, entry: DirectoryEntry) => {
    if (event.shiftKey && selectionAnchorPath.current) {
      const anchorIndex = visibleEntries.findIndex((item) => item.path === selectionAnchorPath.current)
      const entryIndex = visibleEntries.findIndex((item) => item.path === entry.path)
      if (anchorIndex >= 0 && entryIndex >= 0) {
        const start = Math.min(anchorIndex, entryIndex)
        const end = Math.max(anchorIndex, entryIndex)
        const range = visibleEntries.slice(start, end + 1).map((item) => item.path)
        setSelectedEntryPaths((current) => (
          event.metaKey || event.ctrlKey ? [...new Set([...current, ...range])] : range
        ))
        return
      }
    }
    if (event.metaKey || event.ctrlKey) {
      setSelectedEntryPaths((current) => (
        current.includes(entry.path)
          ? current.filter((path) => path !== entry.path)
          : [...current, entry.path]
      ))
      selectionAnchorPath.current = entry.path
      return
    }
    setSelectedEntryPaths([entry.path])
    selectionAnchorPath.current = entry.path
  }

  const startMarqueeSelection = (event: ReactMouseEvent) => {
    if (event.button !== 0 || movingEntry || browserLoading) return
    const target = event.target as Element
    if (target.closest('.file-row, .file-tile, .directory-heading, .file-table-header, .status-bar, button, input, label')) return

    const browser = fileBrowserRef.current
    if (!browser) return
    event.preventDefault()
    marqueeCleanupRef.current?.()
    setBrowserContextMenu(null)
    setEntryContextMenu(null)

    const bounds = browser.getBoundingClientRect()
    const startX = Math.min(Math.max(event.clientX, bounds.left), bounds.right)
    const startY = Math.min(Math.max(event.clientY, bounds.top), bounds.bottom)
    const additive = event.metaKey || event.ctrlKey || event.shiftKey
    const basePaths = additive ? selectedEntryPaths : []
    let active = false
    let lastSelectedPaths = basePaths

    const removeListeners = () => {
      window.removeEventListener('mousemove', handleMouseMove)
      window.removeEventListener('mouseup', finishSelection)
      window.removeEventListener('blur', cancelSelection)
      if (marqueeCleanupRef.current === removeListeners) marqueeCleanupRef.current = null
    }
    const cancelSelection = () => {
      removeListeners()
      setSelectionMarquee(null)
    }
    const finishSelection = () => {
      removeListeners()
      setSelectionMarquee(null)
      if (active) {
        selectionAnchorPath.current = lastSelectedPaths[lastSelectedPaths.length - 1] ?? ''
      } else if (!additive) {
        setSelectedEntryPaths([])
        selectionAnchorPath.current = ''
      }
    }
    const handleMouseMove = (moveEvent: MouseEvent) => {
      const currentX = Math.min(Math.max(moveEvent.clientX, bounds.left), bounds.right)
      const currentY = Math.min(Math.max(moveEvent.clientY, bounds.top), bounds.bottom)
      if (!active && Math.hypot(currentX - startX, currentY - startY) < 4) return

      active = true
      moveEvent.preventDefault()
      const rectangle = {
        left: Math.min(startX, currentX),
        top: Math.min(startY, currentY),
        width: Math.abs(currentX - startX),
        height: Math.abs(currentY - startY),
      }
      setSelectionMarquee(rectangle)

      const selected = new Set(basePaths)
      browser.querySelectorAll<HTMLElement>('[data-entry-path]').forEach((element) => {
        const entryPath = element.dataset.entryPath
        if (!entryPath) return
        const entryBounds = element.getBoundingClientRect()
        const intersects = entryBounds.right >= rectangle.left
          && entryBounds.left <= rectangle.left + rectangle.width
          && entryBounds.bottom >= rectangle.top
          && entryBounds.top <= rectangle.top + rectangle.height
        if (intersects) selected.add(entryPath)
      })
      lastSelectedPaths = [...selected]
      setSelectedEntryPaths(lastSelectedPaths)
    }

    marqueeCleanupRef.current = removeListeners
    window.addEventListener('mousemove', handleMouseMove)
    window.addEventListener('mouseup', finishSelection)
    window.addEventListener('blur', cancelSelection)
  }

  const openEntry = (entry: DirectoryEntry) => {
    if (entry.isDirectory) {
      setCurrentPath(entry.path)
      setQuery('')
    }
  }

  if (authLoading) {
    return (
      <main className={`login-shell login-loading${platformClassName}`} aria-label="正在恢复登录">
        <div className="login-drag-region" aria-hidden="true" />
        <div className="login-loading-mark"><img src="/brand/syncnest-mark.png" alt="" /><RefreshCw className="spin" size={17} /></div>
      </main>
    )
  }

  if (!authSession) {
    return <LoginView initialError={authError} onLogin={completeLogin} />
  }

  const serverConnectionLabel = serverConnection === 'online'
    ? '服务器在线'
    : serverConnection === 'offline' ? '服务器离线' : '正在检测'
  const serverConnectionTitle = serverConnection === 'online' && serverStatus
    ? [serverConnectionLabel, serverStatus.serverVersion ? `v${serverStatus.serverVersion}` : '', `${serverStatus.latencyMs} ms`].filter(Boolean).join(' · ')
    : serverStatus?.message || serverConnectionLabel
  const wakeServer = () => {
    if (serverConnection !== 'offline') return
    setServerConnection('checking')
    setServerStatus(null)
    setServerWakeRequest((request) => request + 1)
  }
  const serverConnectionContent = (
    <>
      <div className="connection-dot" />
      <div className="connection-status-copy">
        <strong>{serverConnectionLabel}</strong>
        <span title={serverConnection === 'offline' ? undefined : authSession.serverUrl}>
          {serverConnection === 'offline' ? '点击唤醒' : authSession.serverUrl.replace(/^https?:\/\//, '')}
        </span>
      </div>
      {serverConnection === 'offline' && <RefreshCw className="connection-wake-icon" size={13} />}
    </>
  )

  const settingsNavItems = [
    { id: 'account', group: '账户', label: '账号', summary: '个人资料、服务器和登录', keywords: '账号 用户 用户名 密码 服务器 登录 退出 修改密码', icon: UserRound },
    { id: 'devices', group: '账户', label: '设备会话', summary: '查看并管理已登录的设备', keywords: '设备 会话 登录 本机 其他设备 刷新 退出', icon: Laptop },
    { id: 'appearance', group: '应用', label: '浏览与外观', summary: '文件名称显示方式和菜单栏', keywords: '浏览 显示 列表 图标 隐藏文件 后缀 扩展名 紧凑 菜单栏 通用 外观', icon: Eye },
    { id: 'sync', group: '应用', label: '同步与传输', summary: '同步范围、并发和限速', keywords: '同步 隐藏文件 传输 上传 下载 并发 限速 带宽 KB', icon: Cloud },
    { id: 'update', group: '应用', label: '软件更新', summary: '版本信息、检查更新和更新日志', keywords: '更新 版本 升级 日志 GitHub 检查更新', icon: Download },
  ] as const
  const settingsNavGroups = ['账户', '应用'] as const
  const transferNavItems = [
    { id: 'all', label: '全部', icon: ArrowUpDown },
    { id: 'upload', label: '上传', icon: CloudUpload },
    { id: 'download', label: '下载', icon: CloudDownload },
  ] as const
  const normalizedSettingsQuery = settingsQuery.trim().toLowerCase()
  const filteredSettingsItems = normalizedSettingsQuery === ''
    ? settingsNavItems
    : settingsNavItems.filter((item) => `${item.label} ${item.summary} ${item.keywords}`.toLowerCase().includes(normalizedSettingsQuery))
  const activeSettingsItem = settingsNavItems.find((item) => item.id === settingsSection) ?? settingsNavItems[0]

  return (
    <div className={`app-shell${platformClassName}${appView === 'browser' && !sidebarVisible ? ' sidebar-collapsed' : ''}`}>
      <aside className="app-rail" onContextMenu={(event) => event.preventDefault()}>
        <div className="window-drag-region" aria-hidden="true" />
        <button
          className="rail-brand"
          type="button"
          onClick={() => setAppView('browser')}
          title="SyncNest"
          aria-label="回到文件"
        >
          <img src="/brand/syncnest-mark.png" alt="" />
        </button>
        <nav className="rail-nav" aria-label="主导航">
          <button
            className={`rail-button${appView === 'browser' ? ' active' : ''}`}
            type="button"
            onClick={() => setAppView('browser')}
            title="文件"
            aria-label="文件"
            aria-current={appView === 'browser' ? 'page' : undefined}
          >
            <FolderOpen size={17} />
          </button>
          <button
            className={`rail-button${appView === 'transfers' ? ' active' : ''}`}
            type="button"
            onClick={() => setAppView('transfers')}
            title="传输"
            aria-label="传输"
            aria-current={appView === 'transfers' ? 'page' : undefined}
          >
            <span className="rail-transfer-icon">
              <ArrowUpDown size={12} strokeWidth={2.1} />
            </span>
            {transferQueueActive && <span className="rail-activity-dot" aria-hidden="true" />}
          </button>
          <button
            className={`rail-button${appView === 'settings' ? ' active' : ''}`}
            type="button"
            onClick={() => setAppView('settings')}
            title="设置"
            aria-label="设置"
            aria-current={appView === 'settings' ? 'page' : undefined}
          >
            <Settings size={17} />
            {updateStatus?.updateAvailable && <span className="rail-badge" aria-hidden="true" />}
          </button>
        </nav>
      </aside>

      {appView === 'settings' ? (
        <aside className="settings-nav" onContextMenu={(event) => event.preventDefault()}>
          <div className="window-drag-region" aria-hidden="true" />
          <header className="settings-nav-header">
            <h1>设置</h1>
          </header>
          <div className="settings-search">
            <Search size={14} />
            <input
              value={settingsQuery}
              onChange={(event) => setSettingsQuery(event.currentTarget.value)}
              placeholder="搜索设置"
              aria-label="搜索设置"
              spellCheck={false}
            />
            {settingsQuery !== '' && (
              <button type="button" onClick={() => setSettingsQuery('')} title="清除搜索" aria-label="清除搜索">
                <X size={12} />
              </button>
            )}
          </div>
          <nav className="settings-nav-list" aria-label="设置分类">
            {settingsNavGroups.map((group) => {
              const items = filteredSettingsItems.filter((item) => item.group === group)
              if (items.length === 0) return null
              return (
                <div className="settings-nav-group" key={group}>
                  <p>{group}</p>
                  {items.map((item) => {
                    const ItemIcon = item.icon
                    return (
                      <button
                        className={`settings-nav-item${settingsSection === item.id ? ' active' : ''}`}
                        type="button"
                        key={item.id}
                        onClick={() => setSettingsSection(item.id)}
                        aria-current={settingsSection === item.id ? 'page' : undefined}
                      >
                        <ItemIcon size={17} />
                        <span>{item.label}</span>
                        <ChevronRight size={13} />
                      </button>
                    )
                  })}
                </div>
              )
            })}
            {filteredSettingsItems.length === 0 && <p className="settings-nav-empty">没有找到匹配的设置。</p>}
          </nav>
        </aside>
      ) : appView === 'transfers' ? (
        <aside className="sidebar transfers-sidebar" onContextMenu={(event) => event.preventDefault()}>
          <div className="window-drag-region" aria-hidden="true" />
          <header className="sidebar-header">
            <h1>传输</h1>
          </header>
          <nav className="transfers-nav-list" aria-label="传输分类">
            {transferNavItems.map((item) => {
              const ItemIcon = item.icon
              return (
                <button
                  className={`transfers-nav-item${transferFilter === item.id ? ' active' : ''}`}
                  type="button"
                  key={item.id}
                  onClick={() => setTransferFilter(item.id)}
                  aria-current={transferFilter === item.id ? 'page' : undefined}
                >
                  <ItemIcon size={17} />
                  <span>{item.label}</span>
                </button>
              )
            })}
          </nav>
        </aside>
      ) : appView === 'browser' && sidebarVisible ? (
      <aside className="sidebar" onContextMenu={(event) => event.preventDefault()}>
        <div className="window-drag-region" aria-hidden="true" />
        <header className="sidebar-header">
          <h1>文件</h1>
        </header>
        <div className="source-heading">
          <span>同步文件夹</span>
          <button
            className="icon-button subtle"
            type="button"
            onClick={() => void addFolder()}
            disabled={adding}
            title="添加同步文件夹"
            aria-label="添加同步文件夹"
          >
            {adding ? <RefreshCw className="spin" size={14} /> : <Plus size={15} />}
          </button>
        </div>

        <nav className="source-list" aria-label="同步文件夹列表">
          {orderedFolders.map((folder) => {
            const key = folderPreferenceKey(folder)
            return (
              <div
                className={`source-row${draggedFolderKey === key ? ' dragging' : ''}${folderDropTarget?.key === key ? folderDropTarget.after ? ' drop-after' : ' drop-before' : ''}`}
                key={key}
                data-folder-key={key}
                onPointerDown={(event) => prepareFolderReorder(event, folder)}
                onClickCapture={(event) => {
                  if (!suppressFolderClick.current) return
                  suppressFolderClick.current = false
                  event.preventDefault()
                  event.stopPropagation()
                }}
              >
                <button
                  className={`source-item${folder.mounted && folder.available ? '' : ' unmounted'}${appView === 'browser' && folder.mounted && folder.available && folder.path === selectedRoot ? ' active' : ''}`}
                  type="button"
                  onClick={() => void openRoot(folder)}
                  onContextMenu={(event) => showFolderMenu(event, folder)}
                  title={folder.mounted && folder.available ? folder.path : folder.mounted ? '本地目录不可用，点击重新关联' : '未关联本地目录，点击选择目录'}
                >
                  {folder.mounted && folder.available
                    ? <Folder size={17} fill="currentColor" strokeWidth={1.7} />
                    : mountingFolderID === folder.remoteFolderId
                      ? <RefreshCw className="spin" size={16} />
                      : <CloudDownload size={17} strokeWidth={1.8} />}
                  <span>{folder.name}{folder.mounted && !folder.available ? '（本地目录不可用）' : ''}</span>
                </button>
              </div>
            )
          })}
          {!loading && folders.length === 0 && <p className="source-empty">还没有同步文件夹</p>}
        </nav>

        <div className="sidebar-footer">
          {serverConnection === 'offline' ? (
            <button
              className="connection-status offline"
              type="button"
              onClick={wakeServer}
              title={`${serverConnectionTitle}，点击唤醒`}
              aria-label="服务器离线，点击唤醒"
            >
              {serverConnectionContent}
            </button>
          ) : (
            <div className={`connection-status ${serverConnection}`} title={serverConnectionTitle}>
              {serverConnectionContent}
            </div>
          )}
          <div className="auto-sync-control" title={autoSyncError || autoSyncMessage}>
            <div className="auto-sync-copy">
              {autoSyncing ? <RefreshCw className="spin" size={16} /> : <Cloud size={16} />}
              <div>
                <strong>自动同步</strong>
                <span>{autoSyncMessage}</span>
              </div>
            </div>
            <button
              className={`toggle${autoSyncEnabled ? ' active' : ''}`}
              type="button"
              role="switch"
              aria-checked={autoSyncEnabled}
              aria-label="自动同步"
              onClick={() => setAutoSyncEnabled((enabled) => !enabled)}
            >
              <span />
            </button>
          </div>
        </div>
      </aside>
      ) : null}

      <main
        className="content"
        onContextMenu={appView === 'browser' ? undefined : (event) => event.preventDefault()}
      >
        {appView === 'settings' ? (
          <section className="settings-page" aria-labelledby="settings-title">
            <header className="settings-toolbar">
              <div className="settings-toolbar-copy">
                <h1 id="settings-title">{activeSettingsItem.label}</h1>
                <p>{activeSettingsItem.summary}</p>
              </div>
            </header>

            <div className="settings-scroll" key={settingsSection}>
              <div className="settings-content">
                {settingsSection === 'account' && (
                  <>
                    <div className="settings-group">
                      <div className="settings-row">
                        <div className="settings-label">
                          <UserRound size={17} />
                          <div>
                            <strong>{authSession.user.displayName || authSession.user.username}</strong>
                            <span>@{authSession.user.username} · {authSession.user.role || 'user'}</span>
                          </div>
                        </div>
                        <span className="account-state"><CheckCircle2 size={14} />已连接</span>
                      </div>
                      <div className="settings-row">
                        <div className="settings-label">
                          <Server size={17} />
                          <div>
                            <strong>服务器</strong>
                            <span>{authSession.serverUrl}</span>
                          </div>
                        </div>
                      </div>
                      <div className="settings-row">
                        <div className="settings-label">
                          <LockKeyhole size={17} />
                          <div>
                            <strong>登录密码</strong>
                            <span>{authSession.managedByEnvironment ? '当前会话由开发环境配置提供' : '修改后其他登录会话将自动失效'}</span>
                          </div>
                        </div>
                        <div className="account-action">
                          <button
                            className="secondary-button"
                            type="button"
                            onClick={openChangePassword}
                            disabled={authSession.managedByEnvironment}
                          >
                            <LockKeyhole size={14} />
                            修改密码
                          </button>
                        </div>
                      </div>
                      <div className="settings-row">
                        <div className="settings-label">
                          <LogOut size={17} />
                          <div>
                            <strong>{authSession.managedByEnvironment ? '环境变量托管' : '退出登录'}</strong>
                            <span>{authSession.managedByEnvironment ? '当前会话由开发环境配置提供' : '移除本机保存的登录信息'}</span>
                          </div>
                        </div>
                        <button
                          className="secondary-button account-logout"
                          type="button"
                          onClick={() => void logout()}
                          disabled={signingOut || authSession.managedByEnvironment}
                        >
                          {signingOut ? <RefreshCw className="spin" size={14} /> : <LogOut size={14} />}
                          {signingOut ? '正在退出' : '退出登录'}
                        </button>
                      </div>
                    </div>
                    {changePasswordNotice && (
                      <p className="settings-success" role="status"><CheckCircle2 size={14} />{changePasswordNotice}</p>
                    )}
                  </>
                )}

                {settingsSection === 'devices' && (
                  <>
                    <div className="session-toolbar">
                      <span className="session-count">
                        <Laptop size={14} />
                        {deviceSessions.length > 0 ? `${deviceSessions.length} 台设备` : '设备会话'}
                      </span>
                      <div className="session-toolbar-actions">
                        <button
                          className="secondary-button"
                          type="button"
                          onClick={() => void loadDeviceSessions()}
                          disabled={deviceSessionsLoading}
                        >
                          {deviceSessionsLoading ? <RefreshCw className="spin" size={14} /> : <RefreshCw size={14} />}
                          刷新
                        </button>
                        <button
                          className="secondary-button primary-danger"
                          type="button"
                          onClick={() => void revokeOtherDeviceSessions()}
                          disabled={
                            authSession.managedByEnvironment
                            || deviceSessionsLoading
                            || revokingOtherSessions
                            || revokingSessionID !== ''
                            || deviceSessions.filter((session) => !session.current).length === 0
                          }
                          title={authSession.managedByEnvironment ? '环境变量托管的会话不能管理设备会话' : undefined}
                        >
                          {revokingOtherSessions ? <RefreshCw className="spin" size={14} /> : <LogOut size={14} />}
                          {revokingOtherSessions ? '正在退出' : '退出其他设备'}
                        </button>
                      </div>
                    </div>

                    <div className="settings-group session-list">
                      {deviceSessionsLoading && deviceSessions.length === 0 ? (
                        <div className="session-state" role="status">
                          <RefreshCw className="spin" size={16} />
                          正在读取设备会话…
                        </div>
                      ) : deviceSessions.length === 0 ? (
                        <div className="session-state">
                          <Laptop size={16} />
                          {deviceSessionError
                            ? '暂时无法读取设备会话'
                            : serverConnection === 'online'
                              ? '暂无设备会话'
                              : '服务器离线，暂时无法读取设备会话'}
                        </div>
                      ) : (
                        deviceSessions.map((session) => (
                          <div className={`settings-row session-row${session.current ? ' current' : ''}`} key={session.id}>
                            <div className="settings-label session-device">
                              <span className="session-device-icon"><Laptop size={17} /></span>
                              <div className="session-device-detail">
                                <div className="session-device-name">
                                  <strong>{deviceSessionLabel(session)}</strong>
                                  {session.current && <span className="session-badge">当前设备</span>}
                                </div>
                                <span className="session-meta">
                                  {devicePlatformLabel(session.platform)}
                                  {session.appVersion ? ` · v${session.appVersion}` : ''}
                                </span>
                                <span className="session-meta">
                                  {formatLastSeen(session.lastSeenAt)}
                                  {session.expiresAt ? ` · 有效至 ${formatDate(session.expiresAt)}` : ''}
                                </span>
                              </div>
                            </div>
                            {session.current ? (
                              <span className="session-current-note"><ShieldCheck size={14} />本机</span>
                            ) : (
                              <button
                                className="secondary-button session-revoke"
                                type="button"
                                onClick={() => void revokeDeviceSession(session)}
                                disabled={
                                  authSession.managedByEnvironment
                                  || revokingOtherSessions
                                  || revokingSessionID !== ''
                                }
                                title={authSession.managedByEnvironment ? '环境变量托管的会话不能管理设备会话' : undefined}
                              >
                                {revokingSessionID === session.id ? <RefreshCw className="spin" size={14} /> : <LogOut size={14} />}
                                {revokingSessionID === session.id ? '正在退出' : '退出'}
                              </button>
                            )}
                          </div>
                        ))
                      )}
                    </div>

                    {deviceSessionError && (
                      <p className="settings-error" role="alert"><CircleAlert size={14} />{deviceSessionError}</p>
                    )}
                    {deviceSessionNotice && (
                      <p className="settings-success" role="status"><CheckCircle2 size={14} />{deviceSessionNotice}</p>
                    )}
                  </>
                )}

                {settingsSection === 'appearance' && (
                  <>
                    <section className="settings-section" aria-labelledby="appearance-files-title">
                      <div className="settings-section-heading">
                        <h2 id="appearance-files-title">文件与文件夹</h2>
                        <p>设置默认视图、隐藏文件、文件后缀显示和列表密度。</p>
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
                            <File size={17} />
                            <div>
                              <strong>显示文件后缀</strong>
                              <span>在文件名后显示扩展名，例如 .txt、.png</span>
                            </div>
                          </div>
                          <button
                            className={`toggle${showFileExtensions ? ' active' : ''}`}
                            type="button"
                            role="switch"
                            aria-checked={showFileExtensions}
                            aria-label="显示文件后缀"
                            onClick={() => setShowFileExtensions((value) => !value)}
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

                    <section className="settings-section" aria-labelledby="appearance-menubar-title">
                      <div className="settings-section-heading">
                        <h2 id="appearance-menubar-title">菜单栏</h2>
                        <p>控制 SyncNest 是否固定在系统菜单栏。</p>
                      </div>
                      <div className="settings-group">
                        <div className="settings-row">
                          <div className="settings-label">
                            <Menu size={17} />
                            <div>
                              <strong>显示在菜单栏</strong>
                              <span>在系统菜单栏保留 SyncNest 图标，点击可快速打开应用</span>
                            </div>
                          </div>
                          <button
                            className={`toggle${showInMenuBar ? ' active' : ''}`}
                            type="button"
                            role="switch"
                            aria-checked={showInMenuBar}
                            aria-label="显示在菜单栏"
                            onClick={() => setShowInMenuBar((value) => !value)}
                          >
                            <span />
                          </button>
                        </div>
                      </div>
                    </section>
                  </>
                )}

                {settingsSection === 'sync' && (
                  <>
                    <section className="settings-section" aria-labelledby="sync-settings-title">
                      <div className="settings-section-heading">
                        <h2 id="sync-settings-title">同步</h2>
                        <p>控制自动同步包含的文件范围。</p>
                      </div>

                      <div className="settings-group">
                        <div className="settings-row">
                          <div className="settings-label">
                            <Cloud size={17} />
                            <div>
                              <strong>同步隐藏文件</strong>
                              <span>同步名称以“.”开头的文件和文件夹</span>
                            </div>
                          </div>
                          <button
                            className={`toggle${syncHiddenFiles ? ' active' : ''}`}
                            type="button"
                            role="switch"
                            aria-checked={syncHiddenFiles}
                            aria-label="同步隐藏文件"
                            onClick={() => setSyncHiddenFiles((value) => !value)}
                          >
                            <span />
                          </button>
                        </div>
                      </div>
                    </section>

                    <section className="settings-section" aria-labelledby="transfer-settings-title">
                      <div className="settings-section-heading">
                        <h2 id="transfer-settings-title">传输</h2>
                        <p>分别控制上传、下载任务数量和带宽上限。</p>
                      </div>

                      <div className="settings-group">
                        <div className="settings-row">
                          <div className="settings-label">
                            <CloudUpload size={17} />
                            <div>
                              <strong>上传并发数</strong>
                              <span>同时上传的项目数量，范围 1–{maxTransferConcurrency}</span>
                            </div>
                          </div>
                          <div className="concurrency-stepper" role="group" aria-label="上传并发数">
                            <button
                              type="button"
                              onClick={() => setUploadConcurrency((value) => clampTransferConcurrency(value - 1))}
                              disabled={uploadConcurrency <= 1}
                              title="减少上传并发数"
                              aria-label="减少上传并发数"
                            >
                              <Minus size={13} />
                            </button>
                            <output aria-live="polite">{uploadConcurrency}</output>
                            <button
                              type="button"
                              onClick={() => setUploadConcurrency((value) => clampTransferConcurrency(value + 1))}
                              disabled={uploadConcurrency >= maxTransferConcurrency}
                              title="增加上传并发数"
                              aria-label="增加上传并发数"
                            >
                              <Plus size={13} />
                            </button>
                          </div>
                        </div>

                        <div className="settings-row">
                          <div className="settings-label">
                            <CloudDownload size={17} />
                            <div>
                              <strong>下载并发数</strong>
                              <span>同时下载的项目数量，范围 1–{maxTransferConcurrency}</span>
                            </div>
                          </div>
                          <div className="concurrency-stepper" role="group" aria-label="下载并发数">
                            <button
                              type="button"
                              onClick={() => setDownloadConcurrency((value) => clampTransferConcurrency(value - 1))}
                              disabled={downloadConcurrency <= 1}
                              title="减少下载并发数"
                              aria-label="减少下载并发数"
                            >
                              <Minus size={13} />
                            </button>
                            <output aria-live="polite">{downloadConcurrency}</output>
                            <button
                              type="button"
                              onClick={() => setDownloadConcurrency((value) => clampTransferConcurrency(value + 1))}
                              disabled={downloadConcurrency >= maxTransferConcurrency}
                              title="增加下载并发数"
                              aria-label="增加下载并发数"
                            >
                              <Plus size={13} />
                            </button>
                          </div>
                        </div>

                        <div className="settings-row">
                          <div className="settings-label">
                            <ArrowUp size={17} />
                            <div>
                              <strong>上传限速</strong>
                              <span>所有上传任务共享此带宽上限</span>
                            </div>
                          </div>
                          <div className="rate-limit-control" role="radiogroup" aria-label="上传限速">
                            <label className={uploadSpeedLimit === 0 ? 'active' : ''}>
                              <input
                                type="radio"
                                name="upload-speed-limit-mode"
                                checked={uploadSpeedLimit === 0}
                                onChange={() => setUploadSpeedLimit(0)}
                              />
                              <span>不限速</span>
                            </label>
                            <label className={uploadSpeedLimit > 0 ? 'active' : ''}>
                              <input
                                type="radio"
                                name="upload-speed-limit-mode"
                                checked={uploadSpeedLimit > 0}
                                onChange={() => setUploadSpeedLimit(defaultTransferSpeedLimitKB)}
                              />
                              <span>限速为</span>
                            </label>
                            <span className="rate-limit-value">
                              <input
                                type="number"
                                min={1}
                                max={maxTransferSpeedLimitKB}
                                step={1}
                                value={uploadSpeedLimit || defaultTransferSpeedLimitKB}
                                disabled={uploadSpeedLimit === 0}
                                onChange={(event) => {
                                  if (Number.isFinite(event.currentTarget.valueAsNumber)) {
                                    setUploadSpeedLimit(Math.max(1, clampTransferSpeedLimit(event.currentTarget.valueAsNumber)))
                                  }
                                }}
                                aria-label="上传速度上限"
                              />
                              <span>KB/s</span>
                            </span>
                          </div>
                        </div>

                        <div className="settings-row">
                          <div className="settings-label">
                            <ArrowDown size={17} />
                            <div>
                              <strong>下载限速</strong>
                              <span>所有下载任务共享此带宽上限</span>
                            </div>
                          </div>
                          <div className="rate-limit-control" role="radiogroup" aria-label="下载限速">
                            <label className={downloadSpeedLimit === 0 ? 'active' : ''}>
                              <input
                                type="radio"
                                name="download-speed-limit-mode"
                                checked={downloadSpeedLimit === 0}
                                onChange={() => setDownloadSpeedLimit(0)}
                              />
                              <span>不限速</span>
                            </label>
                            <label className={downloadSpeedLimit > 0 ? 'active' : ''}>
                              <input
                                type="radio"
                                name="download-speed-limit-mode"
                                checked={downloadSpeedLimit > 0}
                                onChange={() => setDownloadSpeedLimit(defaultTransferSpeedLimitKB)}
                              />
                              <span>限速为</span>
                            </label>
                            <span className="rate-limit-value">
                              <input
                                type="number"
                                min={1}
                                max={maxTransferSpeedLimitKB}
                                step={1}
                                value={downloadSpeedLimit || defaultTransferSpeedLimitKB}
                                disabled={downloadSpeedLimit === 0}
                                onChange={(event) => {
                                  if (Number.isFinite(event.currentTarget.valueAsNumber)) {
                                    setDownloadSpeedLimit(Math.max(1, clampTransferSpeedLimit(event.currentTarget.valueAsNumber)))
                                  }
                                }}
                                aria-label="下载速度上限"
                              />
                              <span>KB/s</span>
                            </span>
                          </div>
                        </div>
                      </div>
                    </section>
                  </>
                )}

                {settingsSection === 'update' && (
                  <div className="update-panel">
                    <div className="update-panel-main">
                      <div className="update-app-mark"><img src="/brand/syncnest-mark.png" alt="" /></div>
                      <div className="update-details">
                        <strong>SyncNest</strong>
                        <span>版本 {updateStatus ? `v${updateStatus.currentVersion}` : '读取中'}</span>
                      </div>
                      <button
                        className="update-primary-action"
                        type="button"
                        onClick={runUpdateAction}
                        disabled={checkingUpdate || installingUpdate}
                      >
                        {checkingUpdate || installingUpdate
                          ? <RefreshCw className="spin" size={16} />
                          : updateStatus?.updateAvailable && !updateReady
                            ? <Download size={16} />
                            : <RefreshCw size={16} />}
                        {checkingUpdate
                          ? '正在检查'
                          : installingUpdate
                            ? updateReady ? '正在重启' : '正在更新'
                            : updateReady
                              ? '重启应用'
                              : updateStatus?.updateAvailable
                                ? `更新到 v${updateStatus.latestVersion}`
                                : '检查更新'}
                      </button>
                    </div>
                    {updateNotice && (
                      <div
                        className={`update-notice ${updateNotice.tone}`}
                        role={updateNotice.tone === 'error' ? 'alert' : 'status'}
                        aria-live="polite"
                      >
                        {updateNotice.tone === 'error'
                          ? <CircleAlert size={14} />
                          : updateNotice.tone === 'available'
                            ? <CloudDownload size={14} />
                            : <CheckCircle2 size={14} />}
                        <span>{updateNotice.message}</span>
                      </div>
                    )}
                    <div className="update-links">
                      <button type="button" onClick={() => void Browser.OpenURL(projectURL)}>
                        <Github size={15} />
                        GitHub
                      </button>
                      <button type="button" onClick={() => void Browser.OpenURL(releasesURL)}>
                        <ExternalLink size={15} />
                        更新日志
                      </button>
                    </div>
                  </div>
                )}
              </div>
            </div>
          </section>
        ) : appView === 'transfers' ? (
          <TransfersView
            activeItems={transferQueue.filter((item): item is TransferQueueItem & TransferActivityItem => (
              item.state === 'pending' || item.state === 'transferring' || item.state === 'paused'
            ))}
            direction={transferFilter}
            folderNames={Object.fromEntries(folders.map((folder) => [folder.path, folder.name]))}
            revision={transferHistoryRevision}
            onPause={pauseTransferOperation}
            onResume={resumeTransferOperation}
            onDelete={deleteTransferOperation}
          />
        ) : (
          <>
        <header className="browser-toolbar">
          <button
            className="icon-button"
            type="button"
            onClick={() => setSidebarVisible((visible) => !visible)}
            title="显示/隐藏侧边栏"
            aria-label="显示/隐藏侧边栏"
            aria-pressed={sidebarVisible}
          >
            <PanelLeft size={17} />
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

        {pasteError && (
          <div className="error-banner paste-error-banner" role="alert">
            <span>{pasteError}</span>
            <button
              type="button"
              onClick={() => setPasteError('')}
              title="关闭提示"
              aria-label="关闭提示"
            >
              <X size={14} />
            </button>
          </div>
        )}

        {loading ? (
          <div className="loading-state"><RefreshCw className="spin" size={20} /> 正在读取...</div>
        ) : folders.length === 0 ? (
          <div className="empty-state">
            <div className="empty-folder"><Folder size={52} strokeWidth={1.35} /></div>
            <h1>添加第一个同步文件夹</h1>
            <p>添加后，同步文件夹会固定在左侧，目录内容显示在这里。</p>
            <button className="primary-button" type="button" onClick={() => void addFolder()} disabled={adding}>
              {adding ? <RefreshCw className="spin" size={16} /> : <Plus size={16} />}
              添加同步文件夹
            </button>
          </div>
        ) : !selectedFolder ? (
          <div className="empty-state">
            <div className="empty-folder"><CloudDownload size={46} strokeWidth={1.35} /></div>
            <h1>本机尚未关联同步目录</h1>
            <p>服务器上的同步文件夹已就绪，当前设备还没有对应的本地目录。</p>
            <button
              className="primary-button"
              type="button"
              onClick={() => void openRoot(folders[0])}
              disabled={Boolean(mountingFolderID)}
            >
              {mountingFolderID
                ? <RefreshCw className="spin" size={16} />
                : <CloudDownload size={16} />}
              {mountingFolderID ? '正在关联' : `关联“${folders[0].name}”`}
            </button>
          </div>
        ) : (
          <section
            ref={fileBrowserRef}
            className="file-browser"
            aria-label="目录内容"
            data-file-drop-target={currentDirectoryLocal ? '' : undefined}
            data-root-path={currentDirectoryLocal ? selectedRoot : undefined}
            data-destination-path={currentDirectoryLocal ? currentPath : undefined}
            onMouseDown={startMarqueeSelection}
            onContextMenu={showBrowserMenu}
          >
            <div className="directory-heading">
              <div>
                <h1>{breadcrumbs[breadcrumbs.length - 1]?.name ?? selectedFolder?.name}</h1>
                <p title={currentPath}>{compactPath(currentPath)}</p>
              </div>
              <div className="directory-actions">
                {canUploadEntries(selectedEntries) && (
                  <button
                    className="upload-selection-button"
                    type="button"
                    onClick={() => void uploadEntries(selectedEntries)}
                    disabled={uploadPreparing}
                  >
                    {uploadPreparing
                      ? <RefreshCw className="spin" size={14} />
                      : <CloudUpload size={14} />}
                    上传{selectedEntries.length > 1 ? ` ${selectedEntries.length} 项` : ''}
                  </button>
                )}
                {transferQueue.length > 0 && (
                  <button
                    className={`transfer-queue-toggle${transferQueueActive ? ' active' : ''}`}
                    type="button"
                    onClick={() => setTransferQueueOpen((open) => !open)}
                    title="传输队列"
                    aria-label="传输队列"
                    aria-expanded={transferQueueOpen}
                  >
                    <ListChecks size={15} />
                    <span>{transferQueueCompleted}/{transferQueue.length}</span>
                  </button>
                )}
                <div className="sort-control">
                  <select
                    value={sortField}
                    onChange={(event) => {
                      setSortField(event.target.value as SortField)
                      setSortDirection('ascending')
                    }}
                    aria-label="排序字段"
                    title="排序字段"
                  >
                    {sortFields.map((field) => (
                      <option value={field.value} key={field.value}>{field.label}</option>
                    ))}
                  </select>
                  <button
                    type="button"
                    onClick={() => setSortDirection((direction) => (
                      direction === 'ascending' ? 'descending' : 'ascending'
                    ))}
                    title={sortDirection === 'ascending' ? '当前升序，点击切换为降序' : '当前降序，点击切换为升序'}
                    aria-label={sortDirection === 'ascending' ? '升序排列' : '降序排列'}
                  >
                    {sortDirection === 'ascending' ? <ArrowUp size={14} /> : <ArrowDown size={14} />}
                  </button>
                </div>
                <span className="directory-item-count">{visibleEntries.length} 个项目</span>
              </div>
            </div>

            {transferQueueOpen && transferQueue.length > 0 && (
              <aside className="transfer-queue" aria-label="传输队列">
                <header className="transfer-queue-header">
                  <div>
                    <ListChecks size={17} />
                    <span>
                      <strong>传输队列</strong>
                      <small>
                        {transferQueueActive
                          ? `已处理 ${transferQueueCompleted}/${transferQueue.length}`
                          : transferQueueErrors > 0
                            ? `已完成，${transferQueueErrors} 项失败`
                            : `已完成 ${transferQueue.length} 项`}
                      </small>
                    </span>
                  </div>
                  <button
                    type="button"
                    onClick={() => setTransferQueueOpen(false)}
                    title="收起队列"
                    aria-label="收起传输队列"
                  >
                    <X size={14} />
                  </button>
                </header>
                <div
                  className="transfer-queue-progress"
                  role="progressbar"
                  aria-label="传输队列进度"
                  aria-valuemin={0}
                  aria-valuemax={100}
                  aria-valuenow={Math.round(transferQueueProgress)}
                >
                  <span style={{ width: `${transferQueueProgress}%` }} />
                </div>
                <div className="transfer-queue-list">
                  {transferQueue.map((item) => (
                    <div className={`transfer-queue-item ${item.state}`} key={item.id}>
                      <span className={`transfer-queue-file-icon${item.isDirectory ? ' directory' : ''}`}>
                        {item.isDirectory ? <Folder size={17} /> : <File size={17} />}
                      </span>
                      <span className="transfer-queue-item-copy">
                        <strong title={item.path}>{relativeTransferPath(item.rootPath, item.path)}</strong>
                        <small title={item.detail}>
                          {item.direction === 'upload' ? '上传' : '下载'} · {item.detail}
                          {!item.isDirectory && ` · ${formatTransferSize(item.size)}`}
                        </small>
                        {item.state === 'transferring' && !item.isDirectory && (
                          <>
                            <span className="transfer-queue-metrics">
                              <span>
                                {Math.round(transferItemPercent(item))}% · {formatTransferSize(item.transferred)} / {formatTransferSize(item.total)}
                              </span>
                              <span>{formatTransferSpeed(item.bytesPerSecond)}</span>
                            </span>
                            <span className="transfer-item-progress" aria-hidden="true">
                              <span style={{ width: `${transferItemPercent(item)}%` }} />
                            </span>
                          </>
                        )}
                      </span>
                      <span className="transfer-queue-state" aria-label={item.detail}>
                        {item.state === 'pending'
                          ? <Clock3 size={14} />
                          : item.state === 'transferring'
                            ? <LoaderCircle className="spin" size={14} />
                            : item.state === 'paused'
                              ? <Pause size={14} />
                              : item.state === 'success'
                                ? <CheckCircle2 size={14} />
                                : <CircleAlert size={14} />}
                      </span>
                    </div>
                  ))}
                </div>
                <footer className="transfer-queue-footer">
                  {transferQueueSucceeded > 0 ? (
                    <button
                      type="button"
                      onClick={() => {
                        setTransferQueue((current) => current.filter((item) => item.state !== 'success'))
                      }}
                    >
                      清空已完成
                    </button>
                  ) : <span />}
                  <button
                    className="transfer-queue-view-all"
                    type="button"
                    onClick={() => {
                      setTransferQueueOpen(false)
                      setTransferFilter('all')
                      setAppView('transfers')
                    }}
                  >
                    查看全部
                    <ChevronRight size={12} />
                  </button>
                </footer>
              </aside>
            )}

            {browserError && visibleEntries.length === 0 ? (
              <div className="browser-message error-message">
                <FolderOpen size={28} />
                <span>{browserError}</span>
                <button type="button" onClick={() => setReloadKey((key) => key + 1)}>重新读取</button>
              </div>
            ) : browserLoading && visibleEntries.length === 0 ? (
              <div className="loading-state"><RefreshCw className="spin" size={20} /> 正在读取目录...</div>
            ) : visibleEntries.length === 0 ? (
              <div className="browser-message">
                <FolderOpen size={32} />
                <span>{query ? `没有匹配“${query}”的项目` : '这个文件夹是空的'}</span>
              </div>
            ) : viewMode === 'list' ? (
              <div className={`file-table${compactList ? ' compact' : ''}`}>
                <div className="file-table-header" role="row">
                  {sortFields.map((field) => (
                    <button
                      className={sortField === field.value ? 'active' : ''}
                      type="button"
                      role="columnheader"
                      key={field.value}
                      onClick={() => changeSortField(field.value)}
                      aria-sort={sortField === field.value ? sortDirection : undefined}
                      title={`按${field.label}${sortField === field.value && sortDirection === 'ascending' ? '降序' : '升序'}排列`}
                    >
                      <span>{field.label}</span>
                      {sortField === field.value && (
                        sortDirection === 'ascending' ? <ArrowUp size={11} /> : <ArrowDown size={11} />
                      )}
                    </button>
                  ))}
                </div>
                <div className="file-table-body">
                  {visibleEntries.map((entry) => (
                    <button
                      className={`file-row${selectedEntryPaths.includes(entry.path) ? ' selected' : ''}${draggedEntryPaths.includes(entry.path) ? ' dragging' : ''}${entry.path === dropTargetPath ? ' drop-target' : ''}`}
                      type="button"
                      role="row"
                      key={entry.path}
                      data-entry-path={entry.path}
                      data-file-drop-target={entry.local && entry.isDirectory ? '' : undefined}
                      data-root-path={entry.local && entry.isDirectory ? selectedRoot : undefined}
                      data-destination-path={entry.local && entry.isDirectory ? entry.path : undefined}
                      draggable={!System.IsMac() && !movingEntry && entry.local}
                      onPointerDown={(event) => prepareNativeEntryDrag(event, entry)}
                      onClick={(event) => selectEntry(event, entry)}
                      onDoubleClick={() => openEntry(entry)}
                      onContextMenu={(event) => showEntryMenu(event, entry)}
                      onDragStart={(event) => startEntryDrag(event, entry)}
                      onDragEnd={finishEntryDrag}
                      onDragOver={(event) => allowFolderDrop(event, entry)}
                      onDragLeave={(event) => leaveFolderDropTarget(event, entry)}
                      onDrop={(event) => void moveEntry(event, entry)}
                      title={entryHoverTitle(entry, showFileExtensions)}
                    >
                      <span className={`entry-name ${entry.isDirectory ? 'directory' : ''}`}>
                        <EntryIcon entry={entry} size={21} />
                        <span>{entryDisplayName(entry, showFileExtensions)}</span>
                      </span>
                      <span>{fileKind(entry)}</span>
                      <span>{formatSize(entry.size)}</span>
                      <span>{formatDate(entry.modifiedAt)}</span>
                      <SyncStatusIcon status={entry.syncStatus} />
                    </button>
                  ))}
                </div>
              </div>
            ) : (
              <div className="file-grid">
                {visibleEntries.map((entry) => (
                  <button
                    className={`file-tile${selectedEntryPaths.includes(entry.path) ? ' selected' : ''}${draggedEntryPaths.includes(entry.path) ? ' dragging' : ''}${entry.path === dropTargetPath ? ' drop-target' : ''}`}
                    type="button"
                    key={entry.path}
                    data-entry-path={entry.path}
                    data-file-drop-target={entry.local && entry.isDirectory ? '' : undefined}
                    data-root-path={entry.local && entry.isDirectory ? selectedRoot : undefined}
                    data-destination-path={entry.local && entry.isDirectory ? entry.path : undefined}
                    draggable={!System.IsMac() && !movingEntry && entry.local}
                    onPointerDown={(event) => prepareNativeEntryDrag(event, entry)}
                    onClick={(event) => selectEntry(event, entry)}
                    onDoubleClick={() => openEntry(entry)}
                    onContextMenu={(event) => showEntryMenu(event, entry)}
                    onDragStart={(event) => startEntryDrag(event, entry)}
                    onDragEnd={finishEntryDrag}
                    onDragOver={(event) => allowFolderDrop(event, entry)}
                    onDragLeave={(event) => leaveFolderDropTarget(event, entry)}
                    onDrop={(event) => void moveEntry(event, entry)}
                    title={entryHoverTitle(entry, showFileExtensions)}
                  >
                    <GridEntryIcon rootPath={selectedRoot} entry={entry} />
                    <span className="tile-name">{entryDisplayName(entry, showFileExtensions)}</span>
                    <span className="tile-kind">{fileKind(entry)}</span>
                  </button>
                ))}
              </div>
            )}

            <footer className="status-bar">
              <span>{visibleEntries.length} 个项目{hasFilteredEntries ? `（共 ${entries.length} 个）` : ''}</span>
              {selectedEntries.length > 1 ? (
                <span className="selection-info">
                  <CheckCircle2 size={13} />
                  已选择 {selectedEntries.length} 个项目 · {formatSize(selectedEntries.reduce((total, entry) => total + entry.size, 0))}
                </span>
              ) : selectedEntry && (
                <span className="selection-info">
                  <CheckCircle2 size={13} />
                  {entryDisplayName(selectedEntry, showFileExtensions)} · {formatSize(selectedEntry.size)}
                </span>
              )}
            </footer>
          </section>
        )}
          </>
        )}
      </main>

      {updatePromptVisible && updateStatus?.updateAvailable && (
        <div className="update-prompt" role="status" aria-live="polite">
          <div className="update-prompt-icon"><CloudDownload size={17} /></div>
          <div className="update-prompt-copy">
            <strong>发现新版本 v{updateStatus.latestVersion}</strong>
            <span>可在设置中查看并安装更新</span>
          </div>
          <button
            className="update-prompt-action"
            type="button"
            onClick={() => {
              setAppView('settings')
              setSettingsSection('update')
              setSettingsQuery('')
              setUpdatePromptVisible(false)
            }}
          >
            查看
          </button>
          <button
            className="update-prompt-close"
            type="button"
            onClick={() => setUpdatePromptVisible(false)}
            title="关闭提示"
            aria-label="关闭更新提示"
          >
            <X size={14} />
          </button>
        </div>
      )}

      {selectionMarquee && (
        <div
          className="selection-marquee"
          aria-hidden="true"
          style={selectionMarquee}
        />
      )}

      {browserContextMenu && (
        <div
          className="entry-context-menu"
          role="menu"
          aria-label="当前文件夹操作"
          style={{ left: browserContextMenu.x, top: browserContextMenu.y }}
          onMouseDown={(event) => event.stopPropagation()}
        >
          <button
            type="button"
            role="menuitem"
            onClick={refreshCurrentDirectory}
            disabled={browserLoading}
          >
            <RefreshCw className={browserLoading ? 'spin' : undefined} size={15} />
            {browserLoading ? '正在刷新' : '刷新'}
          </button>
          <button
            type="button"
            role="menuitem"
            onClick={() => void pasteFromSystemClipboard(
              currentPath,
              breadcrumbs[breadcrumbs.length - 1]?.name ?? selectedFolder?.name ?? '当前目录',
            )}
            disabled={!currentDirectoryLocal || movingEntry || !pasteAvailable}
            title={!pasteAvailable ? '剪贴板中没有可粘贴的文件' : undefined}
          >
            <ClipboardPaste size={15} />
            粘贴到当前文件夹
          </button>
        </div>
      )}

      {folderContextMenu && (
        <div
          className="entry-context-menu"
          role="menu"
          aria-label={`${folderContextMenu.folder.name} 操作`}
          style={{ left: folderContextMenu.x, top: folderContextMenu.y }}
          onMouseDown={(event) => event.stopPropagation()}
        >
          {folderContextMenu.folder.mounted && folderContextMenu.folder.available && entryClipboard && entryClipboard.rootPath === folderContextMenu.folder.path && (
            <>
              <button
                type="button"
                role="menuitem"
                onClick={() => void pasteClipboard(folderContextMenu.folder.path, folderContextMenu.folder.name)}
              >
                <ClipboardPaste size={15} />
                粘贴到此文件夹
              </button>
              <div className="context-separator" />
            </>
          )}
          {folderContextMenu.folder.mounted && folderContextMenu.folder.available ? (
            <button
              type="button"
              role="menuitem"
              onClick={() => void openFolderInFileManager(folderContextMenu.folder)}
            >
              <FolderOpen size={15} />
              在文件管理器中打开
            </button>
          ) : (
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                const folder = folderContextMenu.folder
                setFolderContextMenu(null)
                void openRoot(folder)
              }}
              disabled={mountingFolderID === folderContextMenu.folder.remoteFolderId}
            >
              {mountingFolderID === folderContextMenu.folder.remoteFolderId
                ? <RefreshCw className="spin" size={15} />
                : <CloudDownload size={15} />}
              {folderContextMenu.folder.mounted ? '重新关联本地目录' : '关联本地目录'}
            </button>
          )}
          <div className="context-separator" />
          {folderContextMenu.folder.remoteFolderId && (
            <button type="button" role="menuitem" onClick={() => requestFolderRename(folderContextMenu.folder)}>
              <Pencil size={15} />
              修改名称
            </button>
          )}
          {folderContextMenu.folder.mounted && (
            <button
              type="button"
              role="menuitem"
              onClick={() => requestFolderRemoval(folderContextMenu.folder)}
            >
              <Unplug size={15} />
              从此设备移除
            </button>
          )}
          {folderContextMenu.folder.remoteFolderId && (
            <>
              <div className="context-separator" />
              <button
                className="danger"
                type="button"
                role="menuitem"
                onClick={() => requestFolderDeletion(folderContextMenu.folder)}
              >
                <Trash2 size={15} />
                删除同步文件夹
              </button>
            </>
          )}
        </div>
      )}

      {moveConflict && (
        <div
          className="dialog-backdrop"
          onMouseDown={() => {
            if (!movingEntry) setMoveConflict(null)
          }}
        >
          <section
            className="confirm-dialog"
            role="alertdialog"
            aria-modal="true"
            aria-labelledby="move-conflict-title"
            aria-describedby="move-conflict-description"
            onMouseDown={(event) => event.stopPropagation()}
          >
            <button
              className="dialog-close"
              type="button"
              onClick={() => setMoveConflict(null)}
              disabled={movingEntry}
              title="关闭"
              aria-label="关闭"
            >
              <X size={16} />
            </button>
            <div className="conflict-icon"><CircleAlert size={20} /></div>
            <div className="dialog-copy">
              <h2 id="move-conflict-title">
                {moveConflict.overwriteRequest
                  ? moveConflict.existingNames.length === 1
                    ? `覆盖“${moveConflict.existingNames[0]}”？`
                    : `覆盖 ${moveConflict.existingNames.length} 个同名文件？`
                  : moveConflict.sourceNames.length === 1
                    ? `无法${moveConflict.operation}“${moveConflict.sourceNames[0]}”`
                    : `无法${moveConflict.operation} ${moveConflict.sourceNames.length} 个项目`}
              </h2>
              <p id="move-conflict-description">
                {moveConflict.overwriteRequest
                  ? `“${moveConflict.destinationName}”中已存在同名文件：${moveConflict.existingNames.join('、')}。继续后，新文件将覆盖旧文件，此操作无法撤销。`
                  : `“${moveConflict.destinationName}”中已存在同名项目：${moveConflict.existingNames.join('、')}。所有项目均未${moveConflict.operation}，请先处理冲突后再试。`}
              </p>
            </div>
            {moveConflictError && <p className="dialog-error" role="alert">{moveConflictError}</p>}
            <div className="dialog-actions">
              {moveConflict.overwriteRequest ? (
                <>
                  <button
                    className="dialog-button"
                    type="button"
                    onClick={() => setMoveConflict(null)}
                    disabled={movingEntry}
                  >
                    取消
                  </button>
                  <button
                    className="dialog-button danger"
                    type="button"
                    onClick={() => void overwriteConflictingFiles()}
                    disabled={movingEntry}
                    autoFocus
                  >
                    {movingEntry ? <RefreshCw className="spin" size={14} /> : <Copy size={14} />}
                    {movingEntry ? '正在覆盖' : '覆盖'}
                  </button>
                </>
              ) : (
                <button
                  className="dialog-button primary"
                  type="button"
                  onClick={() => setMoveConflict(null)}
                  autoFocus
                >
                  知道了
                </button>
              )}
            </div>
          </section>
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
          {entryContextMenu.entry.local && (
            <>
              {contextCanUpload && (
                <>
                  <button
                    type="button"
                    role="menuitem"
                    onClick={() => void uploadEntries(contextMenuEntries)}
                    disabled={uploadPreparing}
                  >
                    {uploadPreparing
                      ? <RefreshCw className="spin" size={15} />
                      : <CloudUpload size={15} />}
                    上传{contextMenuEntries.length > 1
                      ? ` ${contextMenuEntries.length} 个项目`
                      : ''}
                  </button>
                  <div className="context-separator" />
                </>
              )}
              <button
                type="button"
                role="menuitem"
                onClick={() => setClipboardFromEntry(entryContextMenu.entry, 'copy')}
              >
                <Copy size={15} />
                复制{selectedEntryPaths.length > 1 ? ` ${selectedEntryPaths.length} 个项目` : ''}
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => setClipboardFromEntry(entryContextMenu.entry, 'move')}
              >
                <Scissors size={15} />
                剪切{selectedEntryPaths.length > 1 ? ` ${selectedEntryPaths.length} 个项目` : ''}
              </button>
              {entryContextMenu.entry.isDirectory && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => void pasteFromSystemClipboard(entryContextMenu.entry.path, entryContextMenu.entry.name)}
                  disabled={movingEntry || !pasteAvailable}
                  title={!pasteAvailable ? '剪贴板中没有可粘贴的文件' : undefined}
                >
                  <ClipboardPaste size={15} />
                  粘贴到此文件夹
                </button>
              )}
              <div className="context-separator" />
              <button
                type="button"
                role="menuitem"
                onClick={() => void openEntryInFileManager(entryContextMenu.entry)}
              >
                <FolderOpen size={15} />
                在文件管理器中打开
              </button>
              <div className="context-separator" />
              <button type="button" role="menuitem" onClick={() => requestEntryRename(entryContextMenu.entry)}>
                <Pencil size={15} />
                重命名
              </button>
            </>
          )}
          {contextDownloadEntries.length > 0 && (
            <button
              type="button"
              role="menuitem"
              onClick={() => void downloadEntries(contextDownloadEntries)}
              disabled={downloadBusy || serverConnection !== 'online'}
              title={serverConnection === 'online' ? undefined : '服务器当前不可用'}
            >
              {downloadBusy
                ? <RefreshCw className="spin" size={15} />
                : <Download size={15} />}
              {downloadBusy ? '下载队列执行中' : '下载'}
              {contextDownloadEntries.length > 1 ? ` ${contextDownloadEntries.length} 个项目` : ''}
            </button>
          )}
          <button type="button" role="menuitem" onClick={() => void showFileDetails(entryContextMenu.entry)}>
            <Info size={15} />
            查看详情
          </button>
          {contextMenuEntries.length > 0 && contextMenuEntries.every((entry) => entry.local) && (
            <>
              <div className="context-separator" />
              <button
                className="danger"
                type="button"
                role="menuitem"
                onClick={() => requestEntryDeletion(contextMenuEntries)}
              >
                <Trash2 size={15} />
                删除{contextMenuEntries.length > 1 ? ` ${contextMenuEntries.length} 个项目` : ''}
              </button>
            </>
          )}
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
                <div><dt>大小</dt><dd>{formatSize(fileDetails.size)}</dd></div>
                <div><dt>位置</dt><dd>{entryLocationLabel(detailsTarget)}</dd></div>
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

      {entriesPendingDeletion.length > 0 && (
        <div
          className="dialog-backdrop"
          onMouseDown={() => {
            if (!deletingEntry) setEntriesPendingDeletion([])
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
              onClick={() => setEntriesPendingDeletion([])}
              disabled={deletingEntry}
              title="关闭"
              aria-label="关闭"
            >
              <X size={16} />
            </button>
            <div className="dialog-icon"><Trash2 size={20} /></div>
            <div className="dialog-copy">
              <h2 id="delete-entry-title">
                {entriesPendingDeletion.length === 1
                  ? `删除“${entriesPendingDeletion[0].name}”？`
                  : `删除 ${entriesPendingDeletion.length} 个项目？`}
              </h2>
              <p id="delete-entry-description">
                {entriesPendingDeletion.length > 1
                  ? '所选文件和文件夹将从磁盘永久删除，此操作无法撤销。'
                  : entriesPendingDeletion[0].isDirectory
                    ? '该文件夹及其中的所有内容将从磁盘永久删除，此操作无法撤销。'
                    : '该文件将从磁盘永久删除，此操作无法撤销。'}
              </p>
              <span title={entriesPendingDeletion.map((entry) => entry.path).join('\n')}>
                {entriesPendingDeletion.length === 1
                  ? compactPath(entriesPendingDeletion[0].path)
                  : entriesPendingDeletion.map((entry) => entry.name).join('、')}
              </span>
            </div>
            {deleteEntryError && <p className="dialog-error" role="alert">{deleteEntryError}</p>}
            <div className="dialog-actions">
              <button
                className="dialog-button"
                type="button"
                onClick={() => setEntriesPendingDeletion([])}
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
            <div className="detach-icon"><Unplug size={20} /></div>
            <div className="dialog-copy">
              <h2 id="remove-folder-title">从此设备移除“{folderPendingRemoval.name}”？</h2>
              <p id="remove-folder-description">
                只会移除当前设备上的目录关联和本地索引。服务器上的同步文件夹以及磁盘中的文件都会保留。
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
                {removing ? <RefreshCw className="spin" size={14} /> : <Unplug size={14} />}
                {removing ? '正在移除' : '从此设备移除'}
              </button>
            </div>
          </section>
        </div>
      )}

      {folderPendingDeletion && (
        <div
          className="dialog-backdrop"
          onMouseDown={() => {
            if (!deletingFolder) setFolderPendingDeletion(null)
          }}
        >
          <section
            className="confirm-dialog"
            role="alertdialog"
            aria-modal="true"
            aria-labelledby="delete-folder-title"
            aria-describedby="delete-folder-description"
            onMouseDown={(event) => event.stopPropagation()}
          >
            <button
              className="dialog-close"
              type="button"
              onClick={() => setFolderPendingDeletion(null)}
              disabled={deletingFolder}
              title="关闭"
              aria-label="关闭"
            >
              <X size={16} />
            </button>
            <div className="dialog-icon"><Trash2 size={20} /></div>
            <div className="dialog-copy">
              <h2 id="delete-folder-title">删除同步文件夹“{folderPendingDeletion.name}”？</h2>
              <p id="delete-folder-description">
                该同步文件夹会从服务器和所有客户端中移除。各设备磁盘中的本地文件不会被删除。
              </p>
              <span title={folderPendingDeletion.mounted ? folderPendingDeletion.path : undefined}>
                {folderPendingDeletion.mounted ? compactPath(folderPendingDeletion.path) : '当前设备未关联本地目录'}
              </span>
            </div>
            {deleteFolderError && <p className="dialog-error" role="alert">{deleteFolderError}</p>}
            <div className="dialog-actions">
              <button
                className="dialog-button"
                type="button"
                onClick={() => setFolderPendingDeletion(null)}
                disabled={deletingFolder}
              >
                取消
              </button>
              <button
                className="dialog-button danger"
                type="button"
                onClick={() => void deleteFolder()}
                disabled={deletingFolder}
                autoFocus
              >
                {deletingFolder ? <RefreshCw className="spin" size={14} /> : <Trash2 size={14} />}
                {deletingFolder ? '正在删除' : '删除同步文件夹'}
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
              <h2 id="rename-folder-title">修改同步文件夹名称</h2>
              <p>新名称会同步到所有客户端，但不会修改各设备磁盘上的真实目录名称。</p>
            </div>
            <label className="rename-field">
              <span>文件夹名称</span>
              <input
                value={folderAlias}
                onChange={(event) => setFolderAlias(event.target.value)}
                maxLength={100}
                disabled={renamingFolder}
                autoFocus
                onFocus={(event) => event.currentTarget.select()}
              />
            </label>
            <p className="rename-path" title={folderPendingRename.mounted ? folderPendingRename.path : undefined}>
              {folderPendingRename.mounted ? compactPath(folderPendingRename.path) : '未关联本地目录'}
            </p>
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

      {entryPendingRename && (
        <div
          className="dialog-backdrop"
          onMouseDown={() => {
            if (!renamingEntry) setEntryPendingRename(null)
          }}
        >
          <form
            className="rename-dialog"
            role="dialog"
            aria-modal="true"
            aria-labelledby="rename-entry-title"
            onSubmit={(event) => {
              event.preventDefault()
              void renameEntry()
            }}
            onMouseDown={(event) => event.stopPropagation()}
          >
            <button
              className="dialog-close"
              type="button"
              onClick={() => setEntryPendingRename(null)}
              disabled={renamingEntry}
              title="关闭"
              aria-label="关闭"
            >
              <X size={16} />
            </button>
            <div className="rename-icon"><Pencil size={19} /></div>
            <div className="dialog-copy">
              <h2 id="rename-entry-title">重命名{entryPendingRename.isDirectory ? '文件夹' : '文件'}</h2>
              <p>新名称会直接应用到磁盘上的项目，并同步更新本地索引。</p>
            </div>
            <label className="rename-field">
              <span>新名称</span>
              <input
                value={entryName}
                onChange={(event) => setEntryName(event.target.value)}
                maxLength={255}
                disabled={renamingEntry}
                autoFocus
                onFocus={(event) => event.currentTarget.select()}
              />
            </label>
            <p className="rename-path" title={entryPendingRename.path}>{compactPath(entryPendingRename.path)}</p>
            {renameEntryError && <p className="dialog-error" role="alert">{renameEntryError}</p>}
            <div className="dialog-actions">
              <button
                className="dialog-button"
                type="button"
                onClick={() => setEntryPendingRename(null)}
                disabled={renamingEntry}
              >
                取消
              </button>
              <button
                className="dialog-button primary"
                type="submit"
                disabled={renamingEntry || !entryName.trim()}
              >
                {renamingEntry ? <RefreshCw className="spin" size={14} /> : <Pencil size={14} />}
                {renamingEntry ? '正在重命名' : '重命名'}
              </button>
            </div>
          </form>
        </div>
      )}

      {changePasswordOpen && (
        <div
          className="dialog-backdrop"
          onMouseDown={() => {
            if (!changingPassword) setChangePasswordOpen(false)
          }}
        >
          <form
            className="password-dialog"
            role="dialog"
            aria-modal="true"
            aria-labelledby="change-password-title"
            onSubmit={(event) => {
              event.preventDefault()
              void changePassword()
            }}
            onMouseDown={(event) => event.stopPropagation()}
          >
            <button
              className="dialog-close"
              type="button"
              onClick={() => setChangePasswordOpen(false)}
              disabled={changingPassword}
              title="关闭"
              aria-label="关闭"
            >
              <X size={16} />
            </button>
            <div className="password-icon"><LockKeyhole size={19} /></div>
            <div className="dialog-copy">
              <h2 id="change-password-title">修改登录密码</h2>
              <p>保存后会更新当前设备的登录信息，并让其他设备上的会话失效。</p>
            </div>
            <div className="password-fields">
              <label className="rename-field">
                <span>当前密码</span>
                <input
                  type="password"
                  value={currentPassword}
                  onChange={(event) => setCurrentPassword(event.target.value)}
                  disabled={changingPassword}
                  autoComplete="current-password"
                  autoFocus
                />
              </label>
              <label className="rename-field">
                <span>新密码</span>
                <input
                  type="password"
                  value={newPassword}
                  onChange={(event) => setNewPassword(event.target.value)}
                  disabled={changingPassword}
                  autoComplete="new-password"
                />
              </label>
              <label className="rename-field">
                <span>确认新密码</span>
                <input
                  type="password"
                  value={confirmedPassword}
                  onChange={(event) => setConfirmedPassword(event.target.value)}
                  disabled={changingPassword}
                  autoComplete="new-password"
                />
              </label>
            </div>
            {changePasswordError && <p className="dialog-error" role="alert">{changePasswordError}</p>}
            <div className="dialog-actions">
              <button
                className="dialog-button"
                type="button"
                onClick={() => setChangePasswordOpen(false)}
                disabled={changingPassword}
              >
                取消
              </button>
              <button
                className="dialog-button primary"
                type="submit"
                disabled={changingPassword || !currentPassword || !newPassword || !confirmedPassword}
              >
                {changingPassword ? <RefreshCw className="spin" size={14} /> : <Check size={14} />}
                {changingPassword ? '正在保存' : '保存密码'}
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  )
}

export default App
