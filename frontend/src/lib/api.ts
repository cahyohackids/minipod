export class ApiError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

export async function api<T>(
  path: string,
  options: RequestInit = {},
): Promise<T> {
  if (!path.startsWith('/api/')) {
    throw new Error('Invalid API path')
  }

  const headers = new Headers(options.headers)

  headers.set('Accept', 'application/json')

  if (typeof options.body === 'string') {
    headers.set('Content-Type', 'application/json')
  }

  const response = await fetch(path, {
    ...options,
    headers,
    credentials: 'same-origin',
    cache: 'no-store',
  })

  if (!response.ok) {
    let message = `Request failed (${response.status})`

    const body = await response.text()

    try {
      const data = JSON.parse(body)

      if (typeof data.error === 'string') {
        message = data.error
      } else if (typeof data.error?.message === 'string') {
        message = data.error.message
      } else if (typeof data.message === 'string') {
        message = data.message
      }
    } catch {
      if (body.trim()) {
        message = body.trim().slice(0, 200)
      }
    }

    throw new ApiError(response.status, message)
  }

  if (response.status === 204) {
    return undefined as T
  }

  return response.json() as Promise<T>
}
