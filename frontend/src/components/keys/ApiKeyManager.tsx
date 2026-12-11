import { useState } from 'react'
import type { FormEvent } from 'react'
import { api } from '../../lib/api'
import '../../styles/keys.css'

export type ApiKey = {
  id: string
  name: string
  prefix: string
  created_at?: string
  last_used_at?: string | null
  revoked_at: string | null
}

type CreatedKey = {
  id: string
  name: string
  api_key: string
  prefix: string
}

function when(value: string | null | undefined) {
  return value ? new Date(value).toLocaleString() : 'Never'
}

export default function ApiKeyManager({
  keys,
  onRefresh,
}: {
  keys: ApiKey[]
  onRefresh: () => void
}) {
  const [name, setName] = useState('')
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  // The full key lives only in this state. It is never stored in
  // localStorage and disappears when the user leaves the page.
  const [created, setCreated] = useState<CreatedKey | null>(null)
  const [copied, setCopied] = useState(false)

  async function create(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()

    const trimmed = name.trim()
    if (!trimmed || busy) return

    setBusy('create')
    setError('')
    setNotice('')
    setCopied(false)

    try {
      const result = await api<CreatedKey>('/api/keys', {
        method: 'POST',
        body: JSON.stringify({ name: trimmed }),
      })
      setCreated(result)
      setName('')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not create key')
    } finally {
      setBusy('')
      onRefresh()
    }
  }

  async function copy() {
    if (!created) return
    try {
      await navigator.clipboard.writeText(created.api_key)
      setCopied(true)
    } catch {
      setError('Copy failed. Select the key and copy it manually.')
    }
  }

  async function revoke(key: ApiKey) {
    if (busy) return
    if (!window.confirm(
      `Revoke "${key.name}"? Apps using this key will stop working immediately.`,
    )) {
      return
    }

    setBusy(key.id)
    setError('')
    setNotice('')

    try {
      await api(`/api/keys/${encodeURIComponent(key.id)}`, { method: 'DELETE' })
      if (created?.id === key.id) setCreated(null)
      setNotice(`"${key.name}" revoked.`)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not revoke key')
    } finally {
      setBusy('')
      onRefresh()
    }
  }

  const active = keys.filter(k => !k.revoked_at)
  const revoked = keys.filter(k => k.revoked_at)

  return (
    <>
      <section className="ws-panel">
        <h2>Create an API key</h2>
        <p>
          Use a key to call the MiniPod AI gateway
          (OpenAI-compatible, <span className="ws-mono">/v1</span>).
        </p>

        {error && <div role="alert" className="ws-error ak-message">{error}</div>}
        {notice && <div role="status" className="ws-notice ak-message">{notice}</div>}

        <form className="ak-form" onSubmit={create}>
          <label htmlFor="key-name">Key name</label>
          <div className="ak-inline">
            <input
              id="key-name"
              value={name}
              onChange={e => setName(e.target.value)}
              maxLength={100}
              placeholder="e.g. my-laptop"
              autoComplete="off"
              disabled={busy !== ''}
              required
            />
            <button className="ws-primary ak-create" disabled={busy !== '' || !name.trim()}>
              {busy === 'create' ? 'Creating...' : 'Create key'}
            </button>
          </div>
        </form>

        {created && (
          <div className="ak-secret" role="region" aria-label="New API key">
            <strong>Copy your new key now.</strong>
            <span>
              It is shown only once. MiniPod stores only a hash, so it
              cannot be displayed again.
            </span>

            <div className="ak-inline">
              <input
                className="ws-mono"
                value={created.api_key}
                readOnly
                aria-label={`API key ${created.name}`}
                onFocus={e => e.currentTarget.select()}
              />
              <button type="button" className="ws-secondary" onClick={copy}>
                {copied ? 'Copied' : 'Copy'}
              </button>
            </div>

            <pre className="ak-example">{`curl ${window.location.origin}/v1/models \\
  -H "Authorization: Bearer ${created.prefix}..."`}</pre>

            <button
              type="button"
              className="ws-link ak-done"
              onClick={() => { setCreated(null); setCopied(false) }}
            >
              I have saved it
            </button>
          </div>
        )}
      </section>

      <section className="ws-panel">
        <h2>Your API keys</h2>
        <p>{active.length} active, {revoked.length} revoked.</p>

        {keys.length === 0 && <p>No API keys yet.</p>}

        {[...active, ...revoked].map(k => (
          <div className="ws-data-row" key={k.id}>
            <div>
              <strong>{k.name}</strong>
              <small className="ws-mono">{k.prefix}••••••••</small>
              <small>
                Created {when(k.created_at)} · Last used {when(k.last_used_at)}
              </small>
            </div>

            <div className="ak-row-end">
              {!k.revoked_at && (
                <button
                  type="button"
                  className="ws-secondary ak-revoke"
                  disabled={busy !== ''}
                  onClick={() => revoke(k)}
                >
                  {busy === k.id ? 'Revoking...' : 'Revoke'}
                </button>
              )}
              <span className={`ws-status ws-status-${k.revoked_at ? 'revoked' : 'active'}`}>
                <span className="ws-dot" /> {k.revoked_at ? 'revoked' : 'active'}
              </span>
            </div>
          </div>
        ))}
      </section>
    </>
  )
}
