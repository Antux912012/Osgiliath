# Telephony and Plugins

Osgiliath includes native WebRTC and SIP telephony plus a sandboxed WebAssembly plugin runtime.

## WebRTC and SIP Calling

Osgiliath uses `pion/webrtc/v4` for browser-to-server audio without external media servers.

- Agents answer calls directly inside the Nord UI workspace.
- SIP trunks bridge external PSTN numbers into tenant skill queues.
- NATS subjects route incoming call events to available agents by `skill_tag` and `language`.

## E911 and 112 Emergency Routing

Emergency calls bypass normal queue holds and SLA timers.

1. Osgiliath detects emergency dial patterns (`911`, `112`, `999`, `000`).
2. The router attaches the registered site dispatchable location.
3. Osgiliath prioritizes the SIP invite and logs the emergency call in `audit_ledger`.

## Auto-Catch Call Recovery

Network drops do not lose active customer or patient calls.

- Auto-Catch monitors ICE connection state and SIP session timers.
- When a browser disconnects, Auto-Catch holds the media leg and prompts the agent to rejoin.
- If the agent stays offline, Auto-Catch transfers the call to the fallback skill queue.

## Wazero WASM Plugins

Osgiliath runs third-party extensions inside `wazero` with zero CGo dependencies.

- **Strict Sandbox**: Plugins cannot access host filesystems, raw sockets, or other tenants.
- **Memory Caps**: Each WASM instance runs with bounded linear memory pages.
- **Hot Reload**: Operators upload compiled `.wasm` modules without restarting the Osgiliath server.
