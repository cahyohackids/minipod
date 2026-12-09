import { useEffect, useState } from 'react'

function App() {
  const [status, setStatus] = useState('checking')

  async function checkHealth() {
    setStatus('checking')

    try {
      const response = await fetch('/health/ready')
      setStatus(response.ok ? 'ready' : 'not_ready')
    } catch {
      setStatus('offline')
    }
  }

  useEffect(() => {
    void checkHealth()
  }, [])

  return (
    <main style={{ padding: '32px' }}>
      <h1>MiniPod</h1>
      <p>Cloud Infrastructure Platform</p>

      <h2>System Status</h2>

      <p>Backend & Database: {status}</p>

      <button onClick={checkHealth}>
        Refresh Status
      </button>
    </main>
  )
}

export default App
