# FLTR-relay

FLTR's relay lets a parent's phone reach the family's FLTR appliance from anywhere, when neither can reach the other directly. It's a [libp2p](https://libp2p.io) circuit relay v2: the appliance keeps a reservation on the relay, and the phone connects to the appliance through it. Where the two networks allow it, the phone and the appliance then try to connect directly (hole punching), and the relay drops out.

The relay only forwards encrypted streams. It can't read them, holds no family data and keeps no logs; its only state is its key and some counters in memory.

This repository is at phase 1 of the relay test: the relay and a test client, run as plain programs. Phase 2 packages the relay with [Ramekin](https://github.com/ascension-association/ramekin) on gokrazy.

## What's here

| Path            | What it is                                                                                                  |
| --------------- | ----------------------------------------------------------------------------------------------------------- |
| `cmd/relay`     | The relay server.                                                                                           |
| `cmd/relaytest` | The test client: a home side that stands in for the appliance, and an away side that stands in for a phone. |
| `internal/`     | The relay, the probe protocol, key files and the libp2p options both programs share.                        |

## How it's built

- **Only what FLTR needs.** QUIC and TCP, TLS 1.3, yamux, the relay service, identify and ping. No WebSocket, WebTransport, WebRTC, Noise, DHT, UPnP or metrics endpoint.
- **Post-quantum key exchange.** Connections use TLS 1.3, and Go's TLS offers the hybrid X25519 + ML-KEM-768 key exchange by default, so traffic recorded today can't be decrypted later with a quantum computer. Noise, libp2p's other handshake, is X25519 only, so it's left out. Peer IDs are still Ed25519.
- **Limits.** By default a relayed connection lasts at most 10 minutes and carries at most 1 MiB each way before it's reset, enough for a session of API calls; the client then connects again. libp2p's own defaults (2 minutes, 128 KiB) suit only a hole-punching handshake. The relay holds up to 128 reservations, 8 per IP address, with 16 relayed connections per peer.
- **No logs.** The relay prints its addresses at startup, then its counters every 10 minutes and on `SIGUSR1`, to standard output only.

## Run the relay

Build it for the server:

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o relay ./cmd/relay
```

On a Debian server, as root, give it its own user and directory, and copy the binary to `/usr/local/bin/fltr-relay`:

```sh
useradd --system --home-dir /var/lib/fltr-relay --create-home --shell /usr/sbin/nologin fltr-relay
install -m 0755 relay /usr/local/bin/fltr-relay
```

QUIC wants larger UDP buffers than Linux's defaults:

```sh
printf 'net.core.rmem_max=7500000\nnet.core.wmem_max=7500000\n' > /etc/sysctl.d/90-fltr-relay.conf
sysctl --system
```

Then `/etc/systemd/system/fltr-relay.service`:

```ini
[Unit]
Description=FLTR relay
After=network-online.target
Wants=network-online.target

[Service]
User=fltr-relay
WorkingDirectory=/var/lib/fltr-relay
ExecStart=/usr/local/bin/fltr-relay -key /var/lib/fltr-relay/relay.key
Restart=always
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
ReadWritePaths=/var/lib/fltr-relay
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
```

```sh
systemctl daemon-reload
systemctl enable --now fltr-relay
journalctl -u fltr-relay
```

The journal shows the relay's peer ID and addresses, each ending in `/p2p/<peer ID>`. Those are what `relaytest` needs. The relay listens on port 4001, UDP and TCP; if the server has a firewall, open both. `systemctl kill -s USR1 fltr-relay` prints the counters to the journal.

### Relay flags

| Flag                       | Default     | What it does                                                              |
| -------------------------- | ----------- | ------------------------------------------------------------------------- |
| `-key`                     | `relay.key` | Identity key file, created if missing. It fixes the relay's peer ID.      |
| `-port`                    | `4001`      | Port for QUIC (UDP) and TCP, on every IPv4 and IPv6 address.              |
| `-listen`                  |             | Comma-separated multiaddrs to listen on, in place of `-port`.             |
| `-announce`                |             | Comma-separated multiaddrs to tell peers, in place of the listening ones. |
| `-circuit-duration`        | `10m`       | Longest a relayed connection lasts before it's reset.                     |
| `-circuit-data`            | `1048576`   | Most bytes relayed each way on one connection before it's reset.          |
| `-max-reservations`        | `128`       | Most peers holding a reservation at once.                                 |
| `-max-reservations-per-ip` | `8`         | Most reservations from one IP address.                                    |
| `-max-circuits`            | `16`        | Most relayed connections open to one peer.                                |
| `-stats`                   | `10m`       | How often to print counters; `0` prints them only on `SIGUSR1`.           |
| `-version`                 |             | Print the version and exit.                                               |

## Measure with relaytest

Build `relaytest` for each machine that runs a side (`go build ./cmd/relaytest`).

At home, on a computer on the home network:

```sh
relaytest home -relay /ip4/<relay IPv4>/udp/4001/quic-v1/p2p/<relay peer ID>
```

It reserves a slot on the relay, prints its own peer ID and the command to run on the away side, and answers probes until stopped. Its key goes in `relaytest-home.key`, so its peer ID stays the same between runs. Give `-relay` once for each of the relay's addresses (IPv4 and IPv6, QUIC and TCP) to let libp2p pick.

Away, for example on a laptop tethered to a phone's mobile data:

```sh
relaytest away -relay /ip4/<relay IPv4>/udp/4001/quic-v1/p2p/<relay peer ID> -home <home peer ID>
```

It connects to home through the relay, then sends a probe every 5 seconds for 2 minutes: a 512-byte request answered with 4 KiB, about the size of one of the appliance's API calls. Each line says how long the probe took and whether it went through the relay or directly, over QUIC or TCP, IPv4 or IPv6. At the end it prints a summary: how long connecting took, whether and when a direct connection appeared, and the median round trip each way. `-json` prints the summary as JSON instead, with times in milliseconds, for collecting runs.

| Flag            | Side | Default              | What it does                                          |
| --------------- | ---- | -------------------- | ----------------------------------------------------- |
| `-relay`        | both |                      | Relay address ending in `/p2p/<peer ID>`; repeatable. |
| `-home`         | away |                      | The home side's peer ID.                              |
| `-duration`     | away | `2m`                 | How long to keep probing.                             |
| `-interval`     | away | `5s`                 | Time between probes.                                  |
| `-json`         | away |                      | Print the report as JSON.                             |
| `-key`          | home | `relaytest-home.key` | Identity key file, created if missing.                |
| `-port`         | both | `0` (any free port)  | Port to listen on.                                    |
| `-no-holepunch` | both |                      | Never try a direct connection.                        |

## Develop

```sh
go vet ./...
go test -race ./...
```

The tests run a relay, a home side and an away side on loopback, over QUIC and TCP, and check that a relayed connection is cut at its data limit. On loopback the connections always stay relayed: libp2p only tries a direct connection between public addresses.

## License

[MPL-2.0](LICENSE)
