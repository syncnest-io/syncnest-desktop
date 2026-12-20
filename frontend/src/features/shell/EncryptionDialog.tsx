import { useState } from 'react'
import { LockKeyhole, FolderPlus } from 'lucide-react'
import { FolderService } from '../../../bindings/github.com/syncnest-io/syncnest-desktop/internal/wails'

type Props = {
  unlock: boolean
  onCancel: () => void
  onConfirm: (code?: string) => Promise<void>
}

export function EncryptionDialog({ unlock, onCancel, onConfirm }: Props) {
  const [encrypted, setEncrypted] = useState(unlock)
  const [backup, setBackup] = useState<string | null>(null)
  const [saved, setSaved] = useState(false)
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function submit() {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      if (encrypted && !unlock && backup === null) {
        const recovery = await FolderService.PrepareEncryption()
        setBackup(recovery)
        if (recovery) return
      }
      await onConfirm(unlock ? code.trim() : encrypted ? backup ?? '' : undefined)
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '操作失败，请重试')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="dialog-backdrop" onMouseDown={() => !busy && onCancel()}>
      <form className="rename-dialog" role="dialog" aria-modal="true" aria-labelledby="encryption-title"
        onMouseDown={(event) => event.stopPropagation()}
        onKeyDown={(event) => { if (event.key === 'Escape' && !busy) onCancel() }}
        onSubmit={(event) => { event.preventDefault(); void submit() }}>
        <div className="rename-icon">{encrypted ? <LockKeyhole size={19} /> : <FolderPlus size={19} />}</div>
        <div className="dialog-copy">
          <h2 id="encryption-title">{unlock ? '解锁加密文件夹' : backup ? '备份恢复密钥' : '添加同步文件夹'}</h2>
          {backup && <p>请将密钥保存在同步目录之外。所有已授权设备和密钥都丢失后，服务器无法恢复文件。</p>}
          {unlock && <p>解锁后，主密钥将保存在此设备的系统钥匙串中。</p>}
        </div>
        {unlock ? (
          <label className="rename-field">
            <span>恢复密钥</span>
            <input autoFocus type="password" autoComplete="off" value={code} disabled={busy}
              onChange={(event) => setCode(event.target.value)} />
          </label>
        ) : backup ? (
          <>
            <label className="rename-field">
              <span>账户恢复密钥（仅显示一次）</span>
              <input autoFocus readOnly value={backup} onFocus={(event) => event.currentTarget.select()} />
            </label>
            <label className="encryption-option">
              <span><input type="checkbox" checked={saved} onChange={(event) => setSaved(event.target.checked)} /> 我已安全备份恢复密钥</span>
            </label>
          </>
        ) : (
          <label className="encryption-option">
            <span><input autoFocus type="checkbox" checked={encrypted} disabled={busy}
              onChange={(event) => { setEncrypted(event.target.checked); setError('') }} /> 启用端到端加密</span>
            <span>{encrypted ? '所有文件、名称和缩略图将在本机加密后上传。' : '普通同步，服务器可以读取文件。'}</span>
          </label>
        )}
        {error && <p className="dialog-error" role="alert">{error}</p>}
        <div className="dialog-actions">
          <button type="button" className="dialog-button" disabled={busy} onClick={onCancel}>取消</button>
          <button className="dialog-button primary" type="submit"
            disabled={busy || (unlock && !code.trim()) || (!!backup && !saved)}>
            {busy ? '处理中…' : unlock ? '解锁' : encrypted && backup === null ? '继续' : '选择文件夹'}
          </button>
        </div>
      </form>
    </div>
  )
}
