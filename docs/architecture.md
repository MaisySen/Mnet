# Mnet architecture

Development design. [STATUS](STATUS.md) separates implementation, test evidence, published builds and open work.

## Three execution boundaries

Mnet networking, Remote Desktop and Synergy-like Shared Desk are distinct tools. The [three-tool engineering map](three-tools.md) owns their current implementation and completion gates. Network membership is not view/control permission, and neither grants raw Shared Desk input. Existing legacy sessions below remain separate from attended view-only/pointer entries and the independent one-run Desk protocol. Enrollment into a Multies workspace's network is wired through the control plane when the operator configures Multies; the other Multies primitives (person-scoped grants, native intents, attended consent) are still inactive. See the [Multies boundary](multies-boundary.md).

## Control plane: `mnet-control`

One process stores networks, identities and policies in a JSON file. Changes use private temporary-file replacement and file sync, with rollback on persistence failure. This is not distributed durable storage or a proven large-fleet design.

- `/api/*`: enrollment, credential-authenticated rejoin, approval polling, map polling, endpoint reports and relay WebSocket.
- `/admin/api/*`: password-session administration of networks, nodes, keys, ACLs, metrics and audit. Explicit membership grant/revoke has a bounded JSON-only same-origin operator route. New source applies JSON/origin checks consistently to login and all admin mutations, method restrictions to all admin routes, and Secure cookies to HTTPS origins. New source caps process-local admin sessions and adds token rotation/server-side logout; see [status](STATUS.md) for verification.
- `/admin`: embedded dashboard.
- `/api/multies/*`, only when the operator sets the Multies address and service secret: a device proves it holds its WireGuard key and presents what Multies gave it; the server asks Multies' service routes, then registers the device approved in one network per Multies workspace, found by workspace ID. Every 60 seconds it asks Multies about each such device and removes those no longer allowed; after 15 minutes without a successful answer those devices are paused until one succeeds. Multies reads presence and reports removals with the same secret. Details in [operations](operations.md#joining-through-multies).
- OIDC: configured issuer and explicit subject/verified-email admission policy, signed-token checks and nonce binding. Verified issuer/subject approval provenance is stored privately, separately from the node display label; it never grants membership. Separate private network/issuer/subject memberships gate an internal own-device query; an operator grant target is not caller authentication. User login/ownership remains unfinished. Tests use a local signed provider; live-issuer certification is not claimed.

Maps contain approved, non-expired peers permitted by the current pair/route policy. Long polls carry changes; local clients cannot learn unseen server policy changes while disconnected. Newer source also enforces known map expiry timestamps locally.

In a workspace network who is connected to whom follows device permissions instead of membership alone. One function, `pairOf` in `internal/control/pairing.go`, decides for the map, the endpoints and every relayed packet; the rule for what a list gives to whom is `internal/access`, which the devices use as well. See [device permissions](operations.md#device-permissions).

## Node: `mnetd` and `mnet`

The daemon owns the WireGuard device, endpoint discovery, path state and map application. The CLI calls a capability-protected local API on a Unix socket or Windows loopback TCP. Private state holds both the WireGuard identity and the control-plane credential, so file permissions/DACLs are a security boundary.

The custom WireGuard bind supports ordinary UDP endpoints and `relay:<pubkey>`. STUN uses the same UDP socket. Discovery reports suitable IPv4 underlay addresses, excluding the node's own overlay address. A new peer is reached over the relay at once; its direct addresses are probed beside it, each probe a WireGuard handshake sent straight to one address while the peer's endpoint stays on the relay, and WireGuard moves the peer to an address only when that address answers. A direct path learned from a peer's own packets, with a recent handshake, is kept when a map is applied. Bounded periodic direct retries must continue even when a relay handshake is healthy. The direct-path Linux regression stops the control/relay process before transfers to prevent fallback from hiding a failed direct path.

The relay scopes connections and packet destinations by network, revalidates current pair authorization and keeps bounded queues. Each frame contains a 32-byte key plus an encrypted WireGuard datagram. Relay encryption does not hide node/traffic metadata from its operator.

Magic DNS serves map-derived `.mnet` A records on the node's mesh address and forwards other queries upstream. Host resolver configuration is still required. Addresses use `100.64.0.0/10`, which may conflict with another VPN or carrier network.

In a workspace network the tunnel device is wrapped in `internal/meshfilter`: WireGuard says which key a packet came from, the filter says whether it may reach this device. It lets in answers to flows this device started, TCP to the session port from devices that may view it, and ICMP errors about its own flows. Traffic for a subnet the device serves passes only from devices that may view it, for approved routes, and never to the device's own addresses. Its table of flows has a fixed size. Until the first map, and while there is none, a workspace device is closed. In any other network the filter passes everything.

`internal/sharing` keeps what only the device itself knows about sharing: the Always allow list, permissions its owner lowered that Multies has not confirmed, and reports still to send. One instance serves the engine and the app's screens in a process.

## Sessions

Desktop/mobile sessions use ordinary OS TCP between mesh IPs, normally port 5909. The [session protocol](session-layer.md) multiplexes screen, input, chat and files. Host authorization binds a claimed node name to the connection's mesh source IP and applies host acceptance/allowlist policy.

There is no second session encryption layer; confidentiality depends on WireGuard and endpoint trust. Session parsing, file reception, capture and input introduce their own attack surfaces and need independent review. The relay may carry encrypted session traffic.

`internal/proofnet` is a small attributed userspace adapter used only by diagnostic proofs. Its classic-SACK setting is not a change to desktop/mobile OS TCP. See [reliability](session-reliability.md).

## Trust and operational boundaries

- The control plane knows device public keys, credentials, addresses, endpoints, approval and topology. Its operator is trusted for mesh admission and peer-key maps.
- With Multies configured, Multies decides who may enroll into a workspace network and whether they still may. The control plane trusts Multies' answers on the service secret, but binds each answer to the device key the device proved and to the workspace and owner recorded at enrollment. Whoever holds the service secret can read which enrolled devices are online, remove enrolled devices here and call Multies' service routes, so it is kept like a password. It cannot add a device without a code a person approved in Multies and the device's own key.
- In a workspace network Multies and the control plane can take access away and can give what a grant covers, up to being asked at the device. They cannot turn on Always allow or add to it: it is decided and kept on the device, for the keys that were there when its owner turned it on. At that moment, and only then, the device takes the map's word for which keys belong to a person, so a control plane in wrong hands could plant a key just then.
- That a viewer's user was confirmed is the viewer app's claim. A changed app could make it; it would still need a key the host's owner allowed.
- A relay cannot decrypt WireGuard payloads, but can observe metadata or disrupt traffic.
- Local administrators/SYSTEM and the private state owner remain trusted. A compromised endpoint can see its own plaintext.
- HTTPS termination must sit in front of the plain HTTP control listener for non-loopback deployment.
- Pair-level ACLs are not per-application-port rules. Known expiry is different from discovering an offline admin revocation.
- Managed Linux RFC1918 subnet routing/serving has bounded route/NAT ownership and separate-LAN kernel proof with operator-enabled forwarding. Non-Linux/IPv6/public subnet routes and exit internet routing remain unsupported. See [operations](operations.md#exit-nodes-and-subnet-routes).
