import './styles/landing.css'

const features = [
  {
    number: '01',
    title: 'Container hosting',
    description:
      'Deploy applications from a curated catalog with resource limits, lifecycle controls, and application logs.',
    tag: 'Docker powered',
  },
  {
    number: '02',
    title: 'AI Gateway',
    description:
      'Access supported AI models through an OpenAI-compatible API with secure API keys and usage-based billing.',
    tag: 'Developer API',
  },
  {
    number: '03',
    title: 'Unified wallet',
    description:
      'Manage prepaid credits and inspect transaction history across container hosting and AI services.',
    tag: 'Usage based',
  },
]

export default function Landing() {
  return (
    <div className="mp-landing">
      <header className="mp-header">
        <div className="mp-container mp-nav">
          <a href="/" className="mp-brand">
            <svg
              width="32"
              height="32"
              viewBox="0 0 48 48"
              aria-hidden="true"
            >
              <rect width="48" height="48" rx="12" fill="#a78bfa" />
              <path
                d="M24 9L38 17V31L24 39L10 31V17Z
                   M10 17L24 25L38 17M24 25V39"
                fill="none"
                stroke="#171221"
                strokeWidth="2.6"
                strokeLinejoin="round"
              />
            </svg>
            minipod.
          </a>

          <nav className="mp-nav-links" aria-label="Main navigation">
            <a href="#platform">Platform</a>
            <a href="#developers">Developers</a>
            <a href="#billing">Billing</a>
          </nav>

          <a href="/app" className="mp-button mp-button-small">
            Dashboard →
          </a>
        </div>
      </header>

      <main>
        <section className="mp-container mp-hero">
          <div className="mp-hero-content">
            <div className="mp-eyebrow">
              <span className="mp-dot" />
              DEVELOPER INFRASTRUCTURE
            </div>

            <h1>
              Ship more.
              <br />
              Manage <span>less.</span>
            </h1>

            <p>
              Deploy containerized applications, access AI models,
              and manage infrastructure spending from one
              developer platform.
            </p>

            <div className="mp-actions">
              <a href="/app" className="mp-button">
                Open dashboard →
              </a>
              <a href="#developers" className="mp-button-secondary">
                Explore the API
              </a>
            </div>

            <div className="mp-meta">
              Docker · OpenAI-compatible API · Prepaid credits
            </div>
          </div>

          <div className="mp-console">
            <div className="mp-console-header">
              <span className="mp-console-dots">● ● ●</span>
              <span>minipod / platform</span>
              <span>POC</span>
            </div>

            <div className="mp-console-content">
              <div className="mp-console-label">
                PLATFORM ARCHITECTURE
              </div>

              <div className="mp-service">
                <div className="mp-service-icon">01</div>
                <div>
                  <strong>Container Engine</strong>
                  <small>Docker provisioning & lifecycle</small>
                </div>
              </div>

              <div className="mp-connector" />

              <div className="mp-service">
                <div className="mp-service-icon">02</div>
                <div>
                  <strong>AI Gateway</strong>
                  <small>Authentication & token billing</small>
                </div>
              </div>

              <div className="mp-connector" />

              <div className="mp-service">
                <div className="mp-service-icon">03</div>
                <div>
                  <strong>Billing Engine</strong>
                  <small>PostgreSQL transaction ledger</small>
                </div>
              </div>

              <div className="mp-console-footer">
                Go · PostgreSQL · Redis · Docker
              </div>
            </div>
          </div>
        </section>

        <section id="platform" className="mp-section">
          <div className="mp-container">
            <div className="mp-eyebrow">THE PLATFORM</div>

            <h2>Everything you need to get started.</h2>

            <p className="mp-section-description">
              A focused infrastructure platform built around
              application deployment, AI access, and transparent
              usage tracking.
            </p>

            <div className="mp-feature-grid">
              {features.map((feature) => (
                <article className="mp-feature" key={feature.number}>
                  <div className="mp-feature-number">
                    {feature.number}
                  </div>
                  <h3>{feature.title}</h3>
                  <p>{feature.description}</p>
                  <div className="mp-feature-tag">
                    {feature.tag}
                  </div>
                </article>
              ))}
            </div>
          </div>
        </section>

        <section id="developers" className="mp-section">
          <div className="mp-container mp-developer-grid">
            <div>
              <div className="mp-eyebrow">FOR DEVELOPERS</div>
              <h2>Designed to fit your workflow.</h2>
              <p className="mp-section-description">
                Integrate MiniPod using familiar HTTP requests.
                Generate an API key from your dashboard and
                start exploring available models.
              </p>

              <a href="/app" className="mp-text-link">
                Manage your API keys →
              </a>
            </div>

            <div className="mp-code">
              <div className="mp-code-header">BASH / QUICKSTART</div>
              <pre>{`curl http://127.0.0.1:8080/v1/models \\
  -H "Authorization: Bearer $MINIPOD_API_KEY"`}</pre>
              <div className="mp-code-footer">
                Local development example
              </div>
            </div>
          </div>
        </section>

        <section id="billing" className="mp-section">
          <div className="mp-container mp-cta">
            <div className="mp-eyebrow">USAGE BASED</div>
            <h2>One wallet. Two services.</h2>

            <p>
              Track application runtime and AI usage with a
              unified prepaid wallet and transaction history.
            </p>

            <a href="/app" className="mp-button">
              Get started →
            </a>

            <small>
              Development preview. Payment integration is planned.
            </small>
          </div>
        </section>
      </main>

      <footer className="mp-footer">
        <div className="mp-container mp-footer-content">
          <strong>minipod.</strong>
          <span>Developer infrastructure platform</span>
          <span>Development preview</span>
        </div>
      </footer>
    </div>
  )
}
