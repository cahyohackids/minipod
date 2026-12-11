import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { api } from '../../lib/api'
import { clearTopupReturn, readTopupReturn } from '../../lib/topupReturn'
import '../../styles/billing.css'

type PaymentOrder = {
  order_id: string
  amount_idr: number
  credit_amount: number
  status: 'creating' | 'pending' | 'completed' | 'failed' | 'expired'
  payment_link_url?: string
  expires_at?: string
  created_at: string
  credited_at?: string
}

const MIN_IDR = 10000
const MAX_IDR = 100000
const PRESETS = [10000, 25000, 50000, 100000]
const POLL_EVERY_MS = 3000
const POLL_MAX_TRIES = 40 // about 2 minutes

function rupiah(value: number) {
  return `Rp ${value.toLocaleString('id-ID')}`
}

// Only follow https links. The backend already checks the host against
// an allowlist; this is a second check in the browser.
function safeLink(link: string | undefined) {
  if (!link) return null
  try {
    const url = new URL(link)
    return url.protocol === 'https:' ? url.toString() : null
  } catch {
    return null
  }
}

export default function TopupPanel({
  onPaid,
}: {
  onPaid: () => void
}) {
  // Read the return hint from Sumopod once, on first render.
  const [returned] = useState(readTopupReturn)
  const [amount, setAmount] = useState(PRESETS[0])
  const [orders, setOrders] = useState<PaymentOrder[]>([])
  const [ordersVersion, setOrdersVersion] = useState(0)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState(
    returned.result === 'cancel'
      ? 'Payment was cancelled. No credits were added.'
      : returned.result === 'success' && returned.order
        ? 'Waiting for payment confirmation from Sumopod...'
        : '',
  )
  // "success" in the URL proves nothing: anyone can type it. We only
  // trust the order status from our API, which changes only after a
  // verified webhook.
  const [watching, setWatching] = useState<string | null>(
    returned.result === 'success' ? returned.order : null,
  )

  const reloadOrders = () => setOrdersVersion(n => n + 1)

  useEffect(() => {
    clearTopupReturn()
  }, [])

  useEffect(() => {
    let active = true

    api<{ orders: PaymentOrder[] }>('/api/payments')
      .then(data => {
        if (active) setOrders(data.orders)
      })
      .catch(err => {
        if (active) {
          setError(err instanceof Error ? err.message : 'Could not load payments')
        }
      })

    return () => { active = false }
  }, [ordersVersion])

  // Poll our own API until the webhook has updated the order.
  useEffect(() => {
    if (!watching) return

    let active = true
    let tries = 0
    let timer: number | undefined

    async function check(orderID: string) {
      tries++
      try {
        const order = await api<PaymentOrder>(
          `/api/payments/${encodeURIComponent(orderID)}`)
        if (!active) return

        if (order.status === 'completed') {
          setNotice(`Payment confirmed. ${rupiah(order.amount_idr)} added to your wallet.`)
          setWatching(null)
          setOrdersVersion(n => n + 1)
          onPaid()
          return
        }
        if (order.status === 'failed' || order.status === 'expired') {
          setNotice('')
          setError(`Payment ${order.status}. No credits were added.`)
          setWatching(null)
          setOrdersVersion(n => n + 1)
          return
        }
      } catch (err) {
        if (!active) return
        setNotice('')
        setError(err instanceof Error ? err.message : 'Could not check payment')
        setWatching(null)
        return
      }

      if (tries >= POLL_MAX_TRIES) {
        setNotice('Still waiting for confirmation. Refresh this page in a minute.')
        setWatching(null)
        return
      }
      timer = window.setTimeout(() => check(orderID), POLL_EVERY_MS)
    }

    check(watching)

    return () => {
      active = false
      window.clearTimeout(timer)
    }
  }, [watching, onPaid])

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (busy) return

    if (!Number.isInteger(amount) || amount < MIN_IDR || amount > MAX_IDR) {
      setError(`Amount must be between ${rupiah(MIN_IDR)} and ${rupiah(MAX_IDR)}.`)
      return
    }

    setBusy(true)
    setError('')
    setNotice('')

    try {
      const order = await api<PaymentOrder>('/api/payments/topup', {
        method: 'POST',
        body: JSON.stringify({ amount_idr: amount }),
      })

      const link = safeLink(order.payment_link_url)
      if (!link) {
        throw new Error('Payment link is not available. Please try again.')
      }

      setNotice('Redirecting to Sumopod checkout...')
      window.location.assign(link)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Top-up failed')
      setBusy(false)
      reloadOrders()
    }
  }

  return (
    <>
      <section className="ws-panel">
        <h2>Top up credits</h2>
        <p>
          Pay with QRIS through Sumopod (sandbox). 1 rupiah = 1 credit.
          Credits are added only after Sumopod confirms the payment.
        </p>

        {error && <div role="alert" className="ws-error bl-message">{error}</div>}
        {notice && <div role="status" className="ws-notice bl-message">{notice}</div>}

        <form className="bl-form" onSubmit={submit}>
          <fieldset className="bl-presets" disabled={busy}>
            <legend>Amount</legend>
            {PRESETS.map(value => (
              <button
                type="button"
                key={value}
                className={amount === value ? 'bl-preset bl-selected' : 'bl-preset'}
                aria-pressed={amount === value}
                onClick={() => setAmount(value)}
              >
                {rupiah(value)}
              </button>
            ))}
          </fieldset>

          <label htmlFor="topup-amount">Or enter an amount (IDR)</label>
          <input
            id="topup-amount"
            type="number"
            inputMode="numeric"
            min={MIN_IDR}
            max={MAX_IDR}
            step={1000}
            value={Number.isNaN(amount) ? '' : amount}
            onChange={e => setAmount(e.target.valueAsNumber)}
            disabled={busy}
            required
          />

          <button className="ws-primary" disabled={busy}>
            {busy
              ? 'Creating payment...'
              : `Pay ${Number.isInteger(amount) ? rupiah(amount) : ''}`}
          </button>
        </form>
      </section>

      <section className="ws-panel">
        <h2>Payment history</h2>

        {orders.length === 0 && <p>No payments yet.</p>}

        {orders.map(order => {
          const link = safeLink(order.payment_link_url)
          return (
            <div className="ws-data-row" key={order.order_id}>
              <div>
                <strong>{rupiah(order.amount_idr)}</strong>
                <small className="ws-mono">{order.order_id}</small>
                <small>{new Date(order.created_at).toLocaleString()}</small>
              </div>

              <div className="bl-row-end">
                {link && (
                  <a className="ws-secondary bl-pay" href={link}>
                    Continue payment
                  </a>
                )}
                <span className={`ws-status ws-status-${order.status}`}>
                  <span className="ws-dot" /> {order.status}
                </span>
              </div>
            </div>
          )
        })}
      </section>
    </>
  )
}
