import { useState } from 'react'
import {
  CircleAlert,
  LockKeyhole,
  LogIn,
  RefreshCw,
  Server,
  UserRound,
} from 'lucide-react'
import { System } from '@wailsio/runtime'
import {
  AuthService,
  type AuthSession,
} from '../../../bindings/github.com/syncnest-io/syncnest-desktop/internal/transport'

type LoginViewProps = {
  initialError: string
  defaultServerURL: string
  serverURLStorageKey: string
  onLogin: (session: AuthSession) => void
}

export function LoginView({
  initialError,
  defaultServerURL,
  serverURLStorageKey,
  onLogin,
}: LoginViewProps) {
  const [serverURL, setServerURL] = useState(() => (
    window.localStorage.getItem(serverURLStorageKey) ?? defaultServerURL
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
      window.localStorage.setItem(serverURLStorageKey, session.serverUrl)
      setPassword('')
      onLogin(session)
    } catch (reason) {
      setLoginError(reason instanceof Error ? reason.message : '登录失败')
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <main className={`login-shell${System.IsMac() ? ' platform-mac' : ''}`}>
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
