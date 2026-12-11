import DeploymentManager from './components/deployments/DeploymentManager'
import TopupPanel from './components/billing/TopupPanel'
import { readTopupReturn } from './lib/topupReturn'
import { useCallback, useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { api, ApiError } from './lib/api'
import './styles/workspace.css'

type User = {
  email: string
}

type Deployment = {
  id: string
  name: string
  template_id: string
  status: string
  cpu_millicores: number
  memory_mb: number
}

type Wallet = {
  balance: number | string
}

type Key = {
  id: string
  name: string
  prefix: string
  revoked_at: string | null
}

type Transaction = {
  id: string
  amount: number | string
  type: string
  created_at: string
}

type Usage = {
  id: string
  status: string
  actual_amount: string | null
}

type Page = 'Overview' | 'Deployments' | 'API Keys' | 'Usage' | 'Billing'

type DashboardData = {
  wallet: Wallet
  deployments: Deployment[]
  keys: Key[]
  transactions: Transaction[]
  usage: Usage[]
}

function credits(value: number | string) {
  if (typeof value === 'number' && !Number.isSafeInteger(value)) {
    return 'Unavailable'
  }

  try {
    const n = BigInt(value)
    const positive = n < 0n ? -n : n
    const whole = positive / 1000000n
    const fraction = String(positive % 1000000n)
      .padStart(6, '0')
      .replace(/0+$/, '')

    return `${n < 0n ? '-' : ''}${whole.toLocaleString('en-US')}${fraction ? '.' + fraction : ''} CR`
  } catch {
    return 'Unavailable'
  }
}

function errorMessage(error: unknown) {
  return error instanceof Error
    ? error.message
    : 'Something went wrong'
}

async function authRequest(path: string, body?: object) {
  const response = await fetch(path, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: body ? JSON.stringify(body) : undefined,
  })

  if (!response.ok) {
    throw new Error(`Request failed (${response.status})`)
  }
}

function Brand() {
  return (
    <a className="ws-brand" href="/">
      <svg width="32" height="32" viewBox="0 0 48 48"
        aria-hidden="true">
        <rect width="48" height="48" rx="12" fill="#a78bfa" />
        <path
          d="M24 9L38 17V31L24 39L10 31V17Z
             M10 17L24 25L38 17M24 25V39"
          stroke="#171221"
          strokeWidth="2.6"
          strokeLinejoin="round"
          fill="none"
        />
      </svg>
      minipod.
    </a>
  )
}

function AuthScreen({
  onLogin,
}: {
  onLogin: (user: User) => void
}) {
  const [register, setRegister] = useState(false)
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setBusy(true)
    setError('')
    setNotice('')

    try {
      await authRequest(
        register ? '/api/auth/register' : '/api/auth/login',
        { email, password },
      )

      if (register) {
        setRegister(false)
        setPassword('')
        setNotice('Account created. Sign in to continue.')
      } else {
        onLogin(await api<User>('/api/auth/me'))
      }
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="ws-auth">
      <Brand />

      <div className="ws-auth-grid">
        <section className="ws-auth-intro">
          <div className="ws-eyebrow">DEVELOPER INFRASTRUCTURE</div>
          <h1>Your next project starts here.</h1>
          <p>
            Deploy applications, access AI models, and manage
            your infrastructure from one workspace.
          </p>
          <div className="ws-auth-features">
            <span>01 / Container hosting</span>
            <span>02 / AI Gateway</span>
            <span>03 / Unified billing</span>
          </div>
        </section>

        <form className="ws-panel ws-auth-form" onSubmit={submit}>
          <h2>{register ? 'Create an account' : 'Welcome back'}</h2>
          <p>{register ? 'Start your MiniPod workspace.' : 'Sign in to your workspace.'}</p>

          {error && <div role="alert" className="ws-error">{error}</div>}
          {notice && <div role="status" className="ws-notice">{notice}</div>}

          <label htmlFor="email">Email address</label>
          <input
            id="email"
            type="email"
            value={email}
            onChange={e => setEmail(e.target.value)}
            autoComplete="email"
            placeholder="you@example.com"
            required
          />

          <label htmlFor="password">Password</label>
          <input
            id="password"
            type="password"
            value={password}
            onChange={e => setPassword(e.target.value)}
            autoComplete={register ? 'new-password' : 'current-password'}
            minLength={register ? 12 : undefined}
            required
          />

          <button className="ws-primary" disabled={busy}>
            {busy ? 'Please wait...' : register ? 'Create account' : 'Sign in'}
          </button>

          <button
            className="ws-link"
            type="button"
            disabled={busy}
            onClick={() => {
              setRegister(!register)
              setError('')
              setNotice('')
            }}
          >
            {register ? 'Already have an account? Sign in' : 'New to MiniPod? Create an account'}
          </button>
        </form>
      </div>
    </div>
  )
}

function Status({ value }: { value: string }) {
  return (
    <span className={`ws-status ws-status-${value}`}>
      <span className="ws-dot" /> {value}
    </span>
  )
}

function Dashboard({
  user,
  onLogout,
}: {
  user: User
  onLogout: () => void
}) {
  // Coming back from Sumopod checkout lands on Billing.
  const [page, setPage] = useState<Page>(
    () => readTopupReturn().result ? 'Billing' : 'Overview',
  )
  const [data, setData] = useState<DashboardData | null>(null)
  const [error, setError] = useState('')
  const [refresh, setRefresh] = useState(0)
  const [logoutBusy, setLogoutBusy] = useState(false)
  const reload = useCallback(() => setRefresh(n => n + 1), [])

  const pages: Page[] = [
    'Overview', 'Deployments', 'API Keys', 'Usage', 'Billing',
  ]

  useEffect(() => {
    let active = true

    Promise.all([
      api<Wallet>('/api/wallet/balance'),
      api<{ deployments: Deployment[] }>('/api/deployments'),
      api<{ keys: Key[] }>('/api/keys'),
      api<{ transactions: Transaction[] }>('/api/wallet/transactions'),
      api<{ usage: Usage[] }>('/api/ai/usage'),
    ]).then(([wallet, deployments, keys, transactions, usage]) => {
      if (!active) return

      setData({
        wallet,
        deployments: deployments.deployments,
        keys: keys.keys,
        transactions: transactions.transactions,
        usage: usage.usage,
      })

      setError('')
    }).catch(err => {
      if (!active) return

      if (err instanceof ApiError && err.status === 401) {
        onLogout()
      } else {
        setError(errorMessage(err))
      }
    })

    return () => { active = false }
  }, [refresh, onLogout])

  async function logout() {
    setLogoutBusy(true)

    try {
      await authRequest('/api/auth/logout')
      onLogout()
    } catch (err) {
      setError(errorMessage(err))
      setLogoutBusy(false)
    }
  }

  return (
    <div className="ws-layout">
      <aside className="ws-sidebar">
        <Brand />

        <div className="ws-sidebar-label">WORKSPACE</div>

        <nav aria-label="Workspace navigation">
          {pages.map((item, index) => (
            <button
              key={item}
              className={page === item ? 'ws-nav active' : 'ws-nav'}
              aria-current={page === item ? 'page' : undefined}
              onClick={() => setPage(item)}
            >
              <span className="ws-nav-number">0{index + 1}</span>
              {item}
            </button>
          ))}
        </nav>

        <div className="ws-sidebar-bottom">
          <small>Development preview</small>
          <button className="ws-nav" onClick={logout} disabled={logoutBusy}>
            {logoutBusy ? 'Signing out...' : 'Sign out'}
          </button>
        </div>
      </aside>

      <div className="ws-content">
        <header className="ws-topbar">
          <span>Personal workspace / {page}</span>
          <span className="ws-user">{user.email}</span>
        </header>

        <main className="ws-main">
          <div className="ws-page-heading">
            <div>
              <h1>{page}</h1>
              <p>Manage your MiniPod infrastructure.</p>
            </div>

            <button
              className="ws-secondary"
              onClick={() => setRefresh(n => n + 1)}
            >
              Refresh
            </button>
          </div>

          {error && <div role="alert" className="ws-error">{error}</div>}

          {!data && !error && (
            <div role="status" className="ws-panel">Loading workspace...</div>
          )}

          {data && (
            <>
              {page === 'Overview' && (
                <div className="ws-metrics">
                  {[
                    ['Wallet balance', credits(data.wallet.balance)],
                    ['Running deployments', String(data.deployments.filter(d => d.status === 'running').length)],
                    ['Active API keys', String(data.keys.filter(k => !k.revoked_at).length)],
                    ['Recent AI records', String(data.usage.length)],
                  ].map(([label, value]) => (
                    <div className="ws-panel ws-metric" key={label}>
                      <span>{label}</span>
                      <strong>{value}</strong>
                    </div>
                  ))}
                </div>
              )}

              {page === 'Overview' && (
                <section className="ws-panel">
                  <h2>Deployments</h2>
                  <p>Applications in your workspace.</p>

                  {data.deployments.length === 0 && <p>No deployments yet.</p>}

                  {data.deployments.map(d => (
                    <div className="ws-data-row" key={d.id}>
                      <div>
                        <strong>{d.name}</strong>
                        <small>{d.template_id} · {d.cpu_millicores / 1000} vCPU · {d.memory_mb} MiB</small>
                      </div>

                      <Status value={d.status} />
                    </div>
                  ))}
                </section>
              )}

              {page === 'Deployments' && (
                <DeploymentManager
                  deployments={data.deployments}
                  onRefresh={() => setRefresh(n => n + 1)}
                />
              )}

              {page === 'API Keys' && (
                <section className="ws-panel">
                  <h2>Your API keys</h2>
                  <p>Manage access to MiniPod AI services.</p>

                  {data.keys.length === 0 && <p>No API keys yet.</p>}

                  {data.keys.map(k => (
                    <div className="ws-data-row" key={k.id}>
                      <div>
                        <strong>{k.name}</strong>
                        <small className="ws-mono">{k.prefix}••••••••</small>
                      </div>

                      <Status value={k.revoked_at ? 'revoked' : 'active'} />
                    </div>
                  ))}
                </section>
              )}

              {page === 'Usage' && (
                <section className="ws-panel">
                  <h2>AI usage history</h2>
                  <p>Recent AI billing records.</p>

                  {data.usage.length === 0 && <p>No AI usage recorded.</p>}

                  {data.usage.map(u => (
                    <div className="ws-data-row" key={u.id}>
                      <div>
                        <strong>AI request</strong>
                        <small>{u.actual_amount === null ? 'Not finalized' : credits(u.actual_amount)}</small>
                      </div>

                      <Status value={u.status} />
                    </div>
                  ))}
                </section>
              )}

              {page === 'Billing' && (
                <>
                  <div className="ws-panel ws-metric">
                    <span>Wallet balance</span>
                    <strong>{credits(data.wallet.balance)}</strong>
                  </div>

                  <TopupPanel onPaid={reload} />
                </>
              )}

              {(page === 'Overview' || page === 'Billing') && (
                <section className="ws-panel">
                  <h2>Recent transactions</h2>

                  {data.transactions.length === 0 && <p>No transactions yet.</p>}

                  {data.transactions
                    .slice(0, page === 'Overview' ? 5 : 50)
                    .map(t => (
                      <div className="ws-data-row" key={t.id}>
                        <div>
                          <strong>{t.type.replaceAll('_', ' ')}</strong>
                          <small>{new Date(t.created_at).toLocaleString()}</small>
                        </div>

                        <span className="ws-mono">{credits(t.amount)}</span>
                      </div>
                    ))}
                </section>
              )}
            </>
          )}
        </main>
      </div>
    </div>
  )
}

export default function Workspace() {
  const [user, setUser] = useState<User | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true

    api<User>('/api/auth/me')
      .then(result => {
        if (active) setUser(result)
      })
      .catch(err => {
        if (active && !(err instanceof ApiError && err.status === 401)) {
          setError(errorMessage(err))
        }
      })
      .finally(() => {
        if (active) setLoading(false)
      })

    return () => { active = false }
  }, [])

  return (
    <div className="mp-workspace">
      {loading ? (
        <div className="ws-loading">Loading MiniPod...</div>
      ) : error ? (
        <div className="ws-loading">
          <p role="alert">{error}</p>
          <button className="ws-secondary" onClick={() => window.location.reload()}>
            Retry
          </button>
        </div>
      ) : user ? (
        <Dashboard user={user} onLogout={() => setUser(null)} />
      ) : (
        <AuthScreen onLogin={setUser} />
      )}
    </div>
  )
}
