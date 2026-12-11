// Sumopod sends the browser back to /app?topup=success|cancel&order=...
// These values are only hints for the UI: anyone can type them, so the
// real payment status always comes from our API.

export type TopupReturn = {
  result: 'success' | 'cancel' | null
  order: string | null
}

export function readTopupReturn(): TopupReturn {
  const params = new URLSearchParams(window.location.search)
  const raw = params.get('topup')
  const result = raw === 'success' || raw === 'cancel' ? raw : null
  const order = params.get('order')

  return {
    result,
    order: order && order.length <= 100 ? order : null,
  }
}

// Remove the hint from the address bar so a reload does not repeat it.
export function clearTopupReturn() {
  const params = new URLSearchParams(window.location.search)
  if (!params.has('topup') && !params.has('order')) return

  params.delete('topup')
  params.delete('order')
  const query = params.toString()
  window.history.replaceState(null, '',
    window.location.pathname + (query ? `?${query}` : ''))
}
