# MiniPod

**Deploy applications. Access AI. Manage infrastructure.**

MiniPod is a proof-of-concept developer infrastructure
platform combining container hosting, an AI gateway,
and unified prepaid billing.

Developed by Ahmad Putra Cahyo as an engineering
project for the Sumopod internship selection.

## Project Status

Active development - functional local proof of concept.

Core backend features have been implemented and tested
locally. Frontend integration is in progress.

Online deployment and Sumopod managed payment integration
are upcoming milestones.

## Technology Stack

| Layer | Technology |
|---|---|
| Backend | Go |
| Frontend | React, TypeScript, Vite |
| Database | PostgreSQL |
| Cache and sessions | Redis |
| Infrastructure | Docker, Docker Compose |
| Container management | Moby Go SDK |
| AI Gateway | OpenAI-compatible API |
| AI upstream | Ezkielyna API |
| Version control | Git and GitHub |

## Development Progress

### Project Foundation

- [x] Local development environment
- [x] Go HTTP server
- [x] Health check endpoints
- [x] PostgreSQL connection pooling
- [x] Redis integration
- [x] Docker Compose infrastructure
- [x] React and TypeScript integration

### Authentication

- [x] User registration
- [x] User login and logout
- [x] Bcrypt password hashing
- [x] Redis-backed sessions
- [x] HttpOnly session cookies
- [x] Protected API endpoints
- [ ] Production security hardening

### Wallet and Billing

- [x] Wallet balance management
- [x] Atomic transaction processing
- [x] Transaction ledger
- [x] Integer-based credit accounting
- [x] Balance reservation
- [x] Billing settlement
- [x] Insufficient balance protection
- [x] Duplicate transaction protection
- [ ] Automated reservation reconciliation

### AI Gateway

- [x] OpenAI-compatible model endpoint
- [x] Chat completions endpoint
- [x] Upstream AI integration
- [x] API key generation
- [x] API key hashing
- [x] API key authentication
- [x] API key listing and revocation
- [x] Token-based pricing engine
- [x] Atomic usage billing
- [x] Redis rate limiting
- [x] AI billing history
- [ ] AI Playground interface
- [ ] Production pricing configuration

### Container Platform

- [x] Docker Engine SDK integration
- [x] Application template catalog
- [x] Docker image digest configuration
- [x] Container provisioning
- [x] Deployment ownership validation
- [x] Container start and stop
- [x] Container restart and deletion
- [x] CPU and memory limits
- [x] Process limits
- [x] Container logs
- [x] Resource monitoring
- [x] Automatic runtime billing
- [x] Auto-stop on insufficient balance
- [x] Authenticated application preview
- [ ] Production network isolation
- [ ] Automated state reconciliation

### Frontend

- [x] MiniPod visual identity
- [x] Landing page
- [x] Design system
- [x] Reusable API client
- [ ] Final authentication interface testing
- [ ] Complete dashboard integration testing
- [ ] Deployment management interface testing
- [ ] Container monitoring interface
- [ ] API key management interface
- [ ] AI Playground
- [ ] Billing interface completion
- [ ] Responsive and accessibility testing

### Sumopod Payment Integration

- [x] Initial sandbox payment API test
- [ ] Payment order management
- [ ] Payment checkout integration
- [ ] Webhook signature verification
- [ ] Automated wallet top-up
- [ ] Payment reconciliation
- [ ] End-to-end sandbox testing

### Deployment and Documentation

- [x] GitHub feature branch workflow
- [x] Pull request workflow
- [x] Local automated testing
- [ ] Online deployment
- [ ] Domain and HTTPS configuration
- [ ] Complete API documentation
- [ ] Public demonstration
- [ ] Final security testing

## System Architecture

~~~mermaid
flowchart TD
    UI[React TypeScript Vite] --> API[Go HTTP Backend]

    API --> AUTH[Authentication]
    API --> AI[AI Gateway]
    API --> CONTAINER[Container Management]
    API --> WALLET[Wallet and Billing]

    AUTH --> REDIS[Redis]
    AUTH --> DB[PostgreSQL]

    AI --> REDIS
    AI --> UPSTREAM[Ezkielyna API]
    AI --> WALLET

    CONTAINER --> DOCKER[Docker Engine]
    CONTAINER --> DB

    DOCKER --> APP[Managed Containers]

    WALLET --> DB

    WORKER[Container Billing Worker] --> WALLET
    WORKER --> DOCKER

    PAYMENT[Sumopod Payment - Planned] -.-> WALLET
~~~

## Engineering Highlights

### Financial Integrity

- Integer-based monetary accounting using microcredits.
- Atomic wallet updates and transaction ledger entries.
- PostgreSQL row locking for concurrent billing operations.
- Idempotent transaction processing.
- AI balance reservation before upstream requests.
- Settlement based on reported token usage.

### AI Gateway

- OpenAI-compatible API protocol.
- Hashed API credentials.
- Model allowlisting.
- Redis-based per-user rate limiting.
- Token-based usage accounting.

### Container Orchestration

- Docker Engine SDK integration.
- Restricted application templates.
- CPU, memory, and process limits.
- Deployment ownership validation.
- Container lifecycle management.
- Runtime billing and automatic stop.

### Security

- Bcrypt password hashing.
- Server-side session management.
- HttpOnly cookies.
- API key revocation.
- Backend-only upstream credentials.
- Restricted Docker configuration.
- Authenticated application preview.

## API Reference

### Authentication

| Method | Endpoint |
|---|---|
| POST | /api/auth/register |
| POST | /api/auth/login |
| GET | /api/auth/me |
| POST | /api/auth/logout |

### Wallet

| Method | Endpoint |
|---|---|
| GET | /api/wallet/balance |
| GET | /api/wallet/transactions |

### AI Gateway

| Method | Endpoint |
|---|---|
| GET | /v1/models |
| POST | /v1/chat/completions |
| GET | /api/keys |
| POST | /api/keys |
| DELETE | /api/keys/{id} |
| GET | /api/ai/usage |

### Container Platform

| Method | Endpoint |
|---|---|
| GET | /api/templates |
| GET | /api/deployments |
| POST | /api/deployments |
| GET | /api/deployments/{id} |
| POST | /api/deployments/{id}/start |
| POST | /api/deployments/{id}/stop |
| POST | /api/deployments/{id}/restart |
| DELETE | /api/deployments/{id} |
| GET | /api/deployments/{id}/logs |
| GET | /api/deployments/{id}/stats |
| GET | /api/deployments/{id}/preview |

## Testing

The project includes local tests for:

- Atomic wallet transactions
- Concurrent billing protection
- AI upstream integration using a mock server
- Token pricing and integer overflow protection
- Balance reservation and settlement
- Docker Engine connectivity
- Container provisioning and resource limits
- CPU usage calculation
- Container billing and duplicate charge protection

Manual local integration testing is also used for
authentication, API endpoints, and container lifecycle.

## Known Limitations

- Managed payment integration is not yet complete.
- AI and container pricing currently use development rates.
- Production container isolation requires additional work.
- Application preview currently supports a restricted
  Nginx template.
- Billing and container state reconciliation require
  further development.
- Frontend integration testing is ongoing.
- The platform is not ready for unrestricted production use.

## Roadmap

1. Complete frontend integration.
2. Complete security hardening and integration testing.
3. Deploy MiniPod online.
4. Integrate Sumopod managed payment sandbox.
5. Complete documentation and demonstration.

## Author

Ahmad Putra Cahyo

Computer Engineering Student

GitHub: https://github.com/cahyohackids
