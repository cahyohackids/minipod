import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'

type User = {
  user_id: string
  email: string
}

async function api(path: string, options?: RequestInit) {
  const response = await fetch(`/api/auth/${path}`, {
    ...options,
    credentials: 'same-origin',
  })

  if (!response.ok) {
    throw new Error(await response.text())
  }

  if (!response.headers.get('content-type')?.includes('application/json')) {
    throw new Error('Invalid API response')
  }

  return response.json()
}

function App() {
  const [user, setUser] = useState<User | null>(null)
  const [mode, setMode] = useState<'login' | 'register'>('login')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [message, setMessage] = useState('')

  useEffect(() => {
    async function restoreSession() {
      try {
        const response = await fetch('/api/auth/me')

        if (response.status === 401) return

        if (!response.ok) {
          throw new Error('Session service unavailable')
        }

        const data = await response.json()
        setUser(data)
      } catch {
        setError('Unable to connect to authentication service')
      } finally {
        setLoading(false)
      }
    }

    void restoreSession()
  }, [])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError('')
    setMessage('')

    try {
      await api(mode, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({ email, password }),
      })

      if (mode === 'register') {
        setMode('login')
        setMessage('Account created. Please sign in.')
      } else {
        const currentUser = await api('me')
        setUser(currentUser)
      }

      setPassword('')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Request failed')
    } finally {
      setBusy(false)
    }
  }

  async function logout() {
    setBusy(true)
    setError('')

    try {
      await api('logout', { method: 'POST' })
      setUser(null)
      setPassword('')
      setMode('login')
      setMessage('You have been signed out.')
    } catch {
      setError('Logout failed. Please try again.')
    } finally {
      setBusy(false)
    }
  }

  if (loading) {
    return <p>Checking session...</p>
  }

  if (user) {
    return (
      <main style={{ padding: 32 }}>
        <h1>MiniPod Dashboard</h1>
        <p>Welcome, {user.email}</p>
        <p>User ID: {user.user_id}</p>

        {error && <p role="alert">{error}</p>}

        <button onClick={logout} disabled={busy}>
          {busy ? 'Signing out...' : 'Sign out'}
        </button>
      </main>
    )
  }

  return (
    <main style={{
      maxWidth: 400,
      margin: '80px auto',
      padding: 24,
    }}>
      <h1>MiniPod</h1>
      <p>Cloud Infrastructure Platform</p>

      <h2>
        {mode === 'login' ? 'Welcome back' : 'Create account'}
      </h2>

      <form
        onSubmit={handleSubmit}
        style={{ display: 'grid', gap: 12 }}
      >
        <label htmlFor="email">Email</label>
        <input
          id="email"
          type="email"
          autoComplete="email"
          value={email}
          onChange={e => setEmail(e.target.value)}
          required
        />

        <label htmlFor="password">Password</label>
        <input
          id="password"
          type="password"
          autoComplete={
            mode === 'login'
              ? 'current-password'
              : 'new-password'
          }
          value={password}
          onChange={e => setPassword(e.target.value)}
          required
        />

        <button type="submit" disabled={busy}>
          {busy
            ? 'Please wait...'
            : mode === 'login'
              ? 'Sign in'
              : 'Create account'}
        </button>
      </form>

      {error && <p role="alert" style={{ color: '#ef4444' }}>{error}</p>}
      {message && <p role="status" style={{ color: '#16a34a' }}>{message}</p>}

      <button
        disabled={busy}
        onClick={() => {
          setMode(mode === 'login' ? 'register' : 'login')
          setError('')
          setMessage('')
          setPassword('')
        }}
      >
        {mode === 'login'
          ? 'Create an account'
          : 'Already have an account? Sign in'}
      </button>
    </main>
  )
}

export default App
