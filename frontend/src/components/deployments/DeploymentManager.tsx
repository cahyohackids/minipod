import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { api } from '../../lib/api'
import '../../styles/deployments.css'

type Deployment = {
  id: string
  name: string
  template_id: string
  status: string
  cpu_millicores: number
  memory_mb: number
}

type Template = {
  id: string
  name: string
  description: string
  cpu_millicores: number
  memory_mb: number
  internal_port: number
}

type Action = 'start' | 'stop' | 'restart' | 'delete'

export default function DeploymentManager({
  deployments,
  onRefresh,
}: {
  deployments: Deployment[]
  onRefresh: () => void
}) {
  const [templates, setTemplates] = useState<Template[]>([])
  const [loading, setLoading] = useState(true)
  const [catalogError, setCatalogError] = useState('')
  const [selected, setSelected] = useState('')
  const [name, setName] = useState('')
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  useEffect(() => {
    let active = true

    api<{ templates: Template[] }>('/api/templates')
      .then(data => {
        if (active) {
          setTemplates(data.templates)
          setSelected(data.templates[0]?.id ?? '')
        }
      })
      .catch(err => {
        if (active) setCatalogError(err.message)
      })
      .finally(() => {
        if (active) setLoading(false)
      })

    return () => { active = false }
  }, [])

  async function create(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()

    if (!name.trim() || !selected || busy) return

    setBusy('create')
    setError('')
    setNotice('')

    try {
      const result = await api<Deployment>('/api/deployments', {
        method: 'POST',
        body: JSON.stringify({
          name: name.trim(),
          template_id: selected,
        }),
      })

      setNotice(`${result.name}: ${result.status}`)
      setName('')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Deployment failed')
    } finally {
      onRefresh()
      setBusy('')
    }
  }

  async function action(deployment: Deployment, operation: Action) {
    if (busy) return

    if (operation === 'delete' &&
        !window.confirm(`Permanently delete ${deployment.name}?`)) {
      return
    }

    setBusy(`${deployment.id}:${operation}`)
    setError('')
    setNotice('')

    try {
      const base = `/api/deployments/${encodeURIComponent(deployment.id)}`

      const result = await api<{ status: string }>(
        operation === 'delete' ? base : `${base}/${operation}`,
        {
          method: operation === 'delete' ? 'DELETE' : 'POST',
        },
      )

      setNotice(`${deployment.name}: ${result.status}`)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Operation failed')
    } finally {
      onRefresh()
      setBusy('')
    }
  }

  const running = deployments.filter(d => d.status === 'running').length
  const stopped = deployments.filter(d => d.status === 'stopped').length
  const selectedTemplate = templates.find(t => t.id === selected)

  return (
    <div className="dm-layout">
      <div className="dm-summary">
        <div className="ws-panel dm-stat">
          <span>Total deployments</span>
          <strong>{deployments.length}</strong>
        </div>

        <div className="ws-panel dm-stat">
          <span>Running</span>
          <strong className="dm-green">{running}</strong>
        </div>

        <div className="ws-panel dm-stat">
          <span>Stopped</span>
          <strong>{stopped}</strong>
        </div>
      </div>

      {error && <div className="ws-error" role="alert">{error}</div>}
      {notice && <div className="ws-notice" role="status">{notice}</div>}

      <section className="ws-panel">
        <div className="dm-heading">
          <div>
            <h2>Deploy an application</h2>
            <p>Choose a template from the MiniPod catalog.</p>
          </div>
          <span className="dm-label">MARKETPLACE</span>
        </div>

        {loading && <p role="status">Loading templates...</p>}

        {catalogError && (
          <div className="ws-error" role="alert">
            {catalogError}
          </div>
        )}

        {!loading && !catalogError && templates.length === 0 && (
          <p>No templates available.</p>
        )}

        <form onSubmit={create} className="dm-form">
          <fieldset className="dm-catalog">
            <legend>Application templates</legend>

            {templates.map(template => (
              <label
                key={template.id}
                className={`dm-template ${
                  selected === template.id ? 'dm-selected' : ''
                }`}
              >
                <input
                  type="radio"
                  name="template"
                  value={template.id}
                  checked={selected === template.id}
                  onChange={() => setSelected(template.id)}
                  disabled={Boolean(busy)}
                />

                <div className="dm-template-icon">
                  {template.name.slice(0, 1).toUpperCase()}
                </div>

                <div className="dm-template-info">
                  <strong>{template.name}</strong>
                  <small>{template.description}</small>
                  <div className="dm-resources">
                    <span>{template.cpu_millicores / 1000} vCPU</span>
                    <span>{template.memory_mb} MiB RAM</span>
                    <span>Port {template.internal_port}</span>
                  </div>
                </div>
              </label>
            ))}
          </fieldset>

          <label htmlFor="deployment-name">Application name</label>

          <input
            id="deployment-name"
            placeholder="my-first-website"
            value={name}
            onChange={e => setName(e.target.value)}
            maxLength={100}
            required
            disabled={Boolean(busy)}
          />

          <div className="dm-create-footer">
            <small>
              {deployments.length >= 1
                ? 'Development limit: one deployment per workspace.'
                : 'Container runtime is billed from your wallet.'}
            </small>

            <button
              type="submit"
              className="ws-primary"
              disabled={
                Boolean(busy) ||
                !selectedTemplate ||
                !name.trim() ||
                deployments.length >= 1
              }
            >
              {busy === 'create' ? 'Deploying...' : 'Deploy application'}
            </button>
          </div>
        </form>
      </section>

      <section className="ws-panel">
        <div className="dm-heading">
          <div>
            <h2>Your deployments</h2>
            <p>Manage application lifecycle and access.</p>
          </div>
          <span className="dm-label">{deployments.length} TOTAL</span>
        </div>

        {deployments.length === 0 && (
          <div className="dm-empty">
            <strong>No applications deployed</strong>
            <p>Choose a template above to get started.</p>
          </div>
        )}

        {deployments.map(d => {
          const isBusy = Boolean(busy)
          const isRunning = d.status === 'running'
          const isStopped = d.status === 'stopped'
          const transitioning = ['creating', 'deleting'].includes(d.status)

          return (
            <article className="dm-deployment" key={d.id}>
              <div className="dm-deployment-header">
                <div className="dm-template-icon">
                  {d.template_id.slice(0, 1).toUpperCase()}
                </div>

                <div className="dm-deployment-title">
                  <strong>{d.name}</strong>
                  <small>{d.template_id} / Docker container</small>
                </div>

                <span className={`ws-status ws-status-${d.status}`}>
                  <span className="ws-dot" /> {d.status}
                </span>
              </div>

              <div className="dm-allocation">
                <div>
                  <small>CPU allocation</small>
                  <strong>{d.cpu_millicores / 1000} vCPU</strong>
                </div>
                <div>
                  <small>Memory allocation</small>
                  <strong>{d.memory_mb} MiB</strong>
                </div>
                <div>
                  <small>Deployment ID</small>
                  <code>{d.id.slice(0, 8)}</code>
                </div>
              </div>

              <div className="dm-actions">
                <button
                  className="ws-secondary"
                  disabled={isBusy || !isStopped}
                  onClick={() => action(d, 'start')}
                >
                  {busy === `${d.id}:start` ? 'Starting...' : 'Start'}
                </button>

                <button
                  className="ws-secondary"
                  disabled={isBusy || !isRunning}
                  onClick={() => action(d, 'stop')}
                >
                  {busy === `${d.id}:stop` ? 'Stopping...' : 'Stop'}
                </button>

                <button
                  className="ws-secondary"
                  disabled={isBusy || !isRunning}
                  onClick={() => action(d, 'restart')}
                >
                  {busy === `${d.id}:restart` ? 'Restarting...' : 'Restart'}
                </button>

                {isRunning && !isBusy && (
                  <a
                    className="ws-secondary dm-preview"
                    href={`/api/deployments/${encodeURIComponent(d.id)}/preview`}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    Open application ↗
                  </a>
                )}

                <button
                  className="dm-danger"
                  disabled={isBusy || transitioning}
                  onClick={() => action(d, 'delete')}
                >
                  {busy === `${d.id}:delete` ? 'Deleting...' : 'Delete'}
                </button>
              </div>
            </article>
          )
        })}
      </section>
    </div>
  )
}
