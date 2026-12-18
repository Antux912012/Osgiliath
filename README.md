# Osgiliath

Osgiliath is an agentic CRM and clinical platform. It runs on low-RAM hardware with 8 GB memory or less.

## Core Capabilities

- **Dual-Mode Engine**: Switch between Standard CRM and Clinical FHIR R4 modes per tenant.
- **Low-RAM Runtime**: Run the static Go server inside a 256 MiB memory limit.
- **Agentic AI and MCP**: Connect local AI harnesses or cloud SSO providers with PII scrubbing.
- **Zero-Trust Security**: Encrypt payloads per subject with envelope keys and PostgreSQL Row-Level Security.
- **Built-In Telephony**: Handle WebRTC and SIP calls with E911/112 dispatch and Auto-Catch.
- **WASM Plugins**: Run sandboxed extensions with Wazero at near-native speed.

## Quick Start with Compose

1. Clone this repository.
2. Open the compose directory:

```bash
cd deploy/compose
```

3. Set strong passwords in your environment or `.env` file.
4. Start the core stack with Podman or Docker:

```bash
podman compose up -d
```

5. Add Redis caching and distributed locks if needed:

```bash
podman compose --profile redis up -d
```

6. Add local Ollama inference if your host has enough RAM:

```bash
podman compose --profile local-ai up -d
```

## Documentation Wiki

Read the [Documentation Index](docs/README.md) for architecture, deployment, compliance, and operator guides.

## License

Osgiliath uses the MIT License. See [LICENSE](LICENSE) for full terms.

---

<p align="center">
  <a href="https://lounge.ai/@antux912012"><img src="https://lounge.ai/api/badge/antux912012" alt="Antonio De Gaetano on AI Lounge" height="28"></a>
</p>
