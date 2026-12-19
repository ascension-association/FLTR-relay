# FLTR-relay

FLTR's relay lets a parent's phone reach the family's FLTR appliance from anywhere, when neither can reach the other directly. It's a [libp2p](https://libp2p.io) circuit relay v2: the appliance keeps a reservation on the relay, and the phone connects to the appliance through it. Where the two networks allow it, the phone and the appliance then try to connect directly (hole punching), and the relay drops out.

The relay only forwards encrypted streams. It can't read them, holds no family data and keeps no logs; its only state is its key and some counters in memory.

This repository is at phase 2 of the relay test. Phase 1 ran the relay and a test client as plain programs. Phase 2 packages the relay with [Ramekin](https://github.com/ascension-association/ramekin) on gokrazy, so a relay runs a read-only OS and updates itself from signed releases.

## The relays

FLTR runs two relays, on RackNerd VPSes:

| Relay           | Where       | Peer ID                                                | Addresses                                 |
| --------------- | ----------- | ------------------------------------------------------ | ----------------------------------------- |
| `relay`         | Los Angeles | `12D3KooWR7gedpitda16WRhgbLBWqM5XHrmz8EzBLScJSSrrxo8V` | 192.3.216.149, 2607:5dc0:0:23::358a:4724  |
| `relay-toronto` | Toronto     | `12D3KooWPeCxdWa4STFL8ai3vzScakiaJ32BjAreLrHg4YLH5YjL` | 96.44.136.39, 2605:6f08:2000:b::7350:85e5 |

`relay.fltr.us` (A and AAAA) names the Los Angeles relay. Every relay is listed in `_dnsaddr.relay.fltr.us` TXT records, one per address, so clients can find them all with `/dnsaddr/relay.fltr.us`:

```
dnsaddr=/ip4/96.44.136.39/udp/4001/quic-v1/p2p/12D3KooWPeCxdWa4STFL8ai3vzScakiaJ32BjAreLrHg4YLH5YjL
```

with QUIC and TCP over IPv4 and IPv6 for each relay. Both relays run the same releases and firmware; each keeps its own addresses, identity and key on its `/perm`.

## What's here

| Path            | What it is                                                                                                                             |
| --------------- | -------------------------------------------------------------------------------------------------------------------------------------- |
| `cmd/relay`     | The relay server.                                                                                                                      |
| `cmd/relaytest` | The test client: a home side that stands in for the appliance, an away side that stands in for a phone, and a check of the live relay. |
| `cmd/staticv6`  | Sets a static IPv6 address and route, for VPSes without router advertisements. The relay does the same itself with `-ipv6-config`.     |
| `internal/`     | The relay, the probe protocol, key files and the libp2p options both programs share.                                                   |
| `ramekin.yaml`  | The Ramekin project: platform, CVE policy, keys and where releases are published.                                                      |
| `relay.def`     | The container image Ramekin builds: the static relay and Chainguard's base files, no shell or libc.                                    |
| `keys/`         | The project's public signing key and release recipients. The secret keys stay out of git.                                              |
| `relay/`        | The channel manifests relays poll, written by `ramekin publish` and `ramekin promote`. Don't edit them by hand.                        |

## How it's built

- **Only what FLTR needs.** QUIC and TCP, TLS 1.3, yamux, the relay service, identify and ping. No WebSocket, WebTransport, WebRTC, Noise, DHT, UPnP or metrics endpoint.
- **Post-quantum key exchange.** Connections use TLS 1.3, and Go's TLS offers the hybrid X25519 + ML-KEM-768 key exchange by default, so traffic recorded today can't be decrypted later with a quantum computer. Noise, libp2p's other handshake, is X25519 only, so it's left out. Peer IDs are still Ed25519.
- **Limits.** By default a relayed connection lasts at most 10 minutes and carries at most 1 MiB each way before it's reset, enough for a session of API calls; the client then connects again. libp2p's own defaults (2 minutes, 128 KiB) suit only a hole-punching handshake. The relay holds up to 128 reservations, 8 per IP address, with 16 relayed connections per peer.
- **No logs.** The relay prints its addresses at startup, then its counters every 10 minutes and on `SIGUSR1`, to standard output only.

## Run the relay

Build it for the server:

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o fltr-relay ./cmd/relay
```

On a Debian server, as root, give it its own user and directory, and copy the binary to `/usr/local/bin/fltr-relay`:

```sh
useradd --system --home-dir /var/lib/fltr-relay --create-home --shell /usr/sbin/nologin fltr-relay
install -m 0755 fltr-relay /usr/local/bin/fltr-relay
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

| Flag                       | Default     | What it does                                                                 |
| -------------------------- | ----------- | ---------------------------------------------------------------------------- |
| `-key`                     | `relay.key` | Identity key file, created if missing. It fixes the relay's peer ID.         |
| `-port`                    | `4001`      | Port for QUIC (UDP) and TCP, on every IPv4 and IPv6 address.                 |
| `-listen`                  |             | Comma-separated multiaddrs to listen on, in place of `-port`.                |
| `-announce`                |             | Comma-separated multiaddrs to tell peers, in place of the listening ones.    |
| `-circuit-duration`        | `10m`       | Longest a relayed connection lasts before it's reset.                        |
| `-circuit-data`            | `1048576`   | Most bytes relayed each way on one connection before it's reset.             |
| `-max-reservations`        | `128`       | Most peers holding a reservation at once.                                    |
| `-max-reservations-per-ip` | `8`         | Most reservations from one IP address.                                       |
| `-max-circuits`            | `16`        | Most relayed connections open to one peer.                                   |
| `-ipv6-config`             |             | JSON file with a static IPv6 address to set (see below); missing: no change. |
| `-ipv4-config`             |             | JSON file gokrazy reads its static IPv4 setup from at boot (see below).      |
| `-ipv4-iface`              | `eth0`      | Interface whose IPv4 setup `-ipv4-config` saves.                             |
| `-stats`                   | `10m`       | How often to print counters; `0` prints them only on `SIGUSR1`.              |
| `-version`                 |             | Print the version and exit.                                                  |

## Run on gokrazy with Ramekin

The relay's own Ramekin keys sign and encrypt its releases. They're separate from the appliance's, so a compromised relay can't decrypt appliance releases. Keep `keys/ramekin-sign.key` and `keys/fleet.agekey` backed up offline: without them no relay can be updated again.

Build the image and scan it (`ramekin build` needs [Apptainer](https://apptainer.org), `syft` and `grype`):

```sh
ramekin build
```

Make the relay's gokrazy instance once, with a health check on the relay's port so a release that doesn't start the relay is rolled back:

```sh
ramekin device init -target amd64 -health-tcp 127.0.0.1:4001 relay
```

This writes `~/gokrazy/relay/config.json`, which holds secrets and stays out of git. Edit it before building a disk image:

- **Close the device API.** In the ramekind package's `/etc/ramekin/device.json`, set `"listen": "127.0.0.1:8095"`. A relay has only public addresses and never needs `ramekin push`; it takes updates by polling its channel. gokrazy's own web interface listens only on private addresses, so on a relay it isn't reachable at all.
- **Static IPv4.** VPSes often have a static address rather than DHCP. gokrazy's DHCP client takes a static setup instead, as JSON or as a file holding the JSON. Relays point it at a file on `/perm`, so each relay keeps its own address while running the same firmware:

  ```json
  "github.com/gokrazy/gokrazy/cmd/dhcp": {
    "CommandLineFlags": ["-static_network_config=/perm/ramekin/data/ipv4.json"]
  }
  ```

  The file is `/data/ipv4.json` to the relay, with the netmask base64-encoded (`////gA==` is /25, `////AA==` is /24):

  ```json
  {
    "IP": "192.0.2.10",
    "Netmask": "////gA==",
    "Router": "192.0.2.1",
    "DNS": ["4.150.168.57", "104.197.28.121"]
  }
  ```

  The DNS servers are [Safe Surfer](https://safesurfer.io/)'s, as on the appliance. gokrazy mounts `/perm` before it starts the network, but if the file is missing or invalid the relay has no IPv4 at all, so the relay looks after it: at startup, if the file is missing or invalid, it saves the setup it's running with. Its user agent ends `ipv4-config/ok` once the file is good, or `ipv4-config/missing` if it couldn't save it. Firmware that reads the file must only reach relays that report `ok`. On a new relay, write the file to `/perm` with its identity (see below).

- **Static IPv6.** gokrazy sets up IPv6 only from router advertisements, and hosts that assign static IPv6 (RackNerd among them) don't send usable ones. The relay sets the address itself, from `/data/ipv6.json` on the device (`/perm/ramekin/data/ipv6.json`), so each relay keeps its own address while running the same release and firmware:

  ```json
  {
    "iface": "eth0",
    "address": "2001:db8:0:23::2/64",
    "gateway": "2001:db8:0:23::1"
  }
  ```

  It turns off router advertisements and autoconfiguration on the interface, adds the address and default route as soon as the link is up, and checks them every 30 seconds. ramekind runs the relay as root with the host's network, which is what lets it. Without the file, the relay leaves IPv6 alone.

- **gokrazy fork.** Like the firmware, pin gokrazy to the fork with the test-boot fix, in `~/gokrazy/relay/builddir/github.com/gokrazy/gokrazy/go.mod`:

  ```
  replace github.com/gokrazy/gokrazy => github.com/ben-auo/gokrazy v0.0.0-20261207165830-b962ba05b587
  ```

Build a disk image and format its `/perm` partition, where ramekind keeps releases and the relay keeps its key. `gok` prints the `mkfs.ext4` command with the right offset:

```sh
gok --parent_dir ~/gokrazy -i relay overwrite --full relay.img --target_storage_bytes=4294967296
mkfs.ext4 -F -E offset=<offset> relay.img <blocks>
```

gok prints the block count in KiB, and for a large `--target_storage_bytes` it can print a count that doesn't fill `/perm`: check the partition with `fdisk -l` and give `mkfs.ext4` half its sector count.

gokrazy's `mkfs` package would format `/perm` on first boot instead, but it also formats it whenever `/perm` fails to mount, so it's left out.

To try it locally, boot the image in QEMU with a virtio disk and network, as on a KVM VPS. The static address must then match QEMU's network (`10.0.2.15/24`, router `10.0.2.2`):

```sh
qemu-system-x86_64 -enable-kvm -cpu host -m 1024 -display none \
  -drive file=relay.img,format=raw,if=virtio \
  -netdev user,id=n0,hostfwd=tcp:127.0.0.1:18181-:8181,hostfwd=udp:127.0.0.1:14001-:4001,hostfwd=tcp:127.0.0.1:14001-:4001 \
  -device virtio-net-pci,netdev=n0
```

Give it `-cpu host`: Go builds the relay for x86-64-v2, which QEMU's default CPU model lacks, so the relay would exit at once and ramekind would mark the release bad. A VPS's CPU needs `sse4_2` and `popcnt` in `/proc/cpuinfo` for the same reason. In QEMU the gokrazy web interface is at `http://127.0.0.1:18181/`, with the password in `config.json`.

### Firmware updates

With firmware updates, a relay pulls new OS images (kernel, gokrazy, ramekind and its settings) from the `relay-firmware` channel, as it pulls releases, so a VPS's rescue mode is needed only for its first install. ramekind takes firmware only on a claimed device, and claiming goes over the device API, which a relay keeps on loopback. So the claim happens in QEMU, posing as the VPS, and only the identity it creates goes to the VPS:

1. Read the VPS's hardware UUID: `cat /sys/class/dmi/id/product_uuid`, from its preinstalled OS or rescue mode. A claimed device's identity is bound to it.
2. Boot the relay's image in QEMU with `-uuid <that UUID>` and `"listen": ":8095"`, forward port 8095, and claim it with its own name: `ramekin device claim <name> http://127.0.0.1:18095` (the LA relay is `relay`, Toronto `relay-toronto`). The pairing code is on the QEMU console. Commit the new line in `keys/recipients.txt`. The claim also gives the relay the fleet key, so it can install releases published before it.
3. From the claimed disk's `/perm`, keep `ramekin/identity/` and `gokr-pw.txt` (`debugfs -R "rdump /ramekin/identity out"` reads them without mounting). Keep them somewhere that survives a reboot, not `/tmp`: the identity's private keys exist nowhere else, and losing them means claiming again.
4. The fleet instance, made once with `ramekin firmware init --from relay`, keeps the relay's settings, including the loopback `listen`, and runs only ramekind, so static IPv4 and IPv6 come from each relay's own `/perm`.
5. Install it on the VPS, one of two ways:
   - **A new VPS.** Build the fleet image at the VPS's disk size (`lsblk -b`), format its `/perm`, and write the identity, `gokr-pw.txt` and `ramekin/data/` (`ipv4.json`, `ipv6.json` and, to fix the relay's peer ID in advance, `relay.key`) with `debugfs -w` on the workstation. Boot it in QEMU with `-snapshot` and the VPS's UUID: a console without a pairing code means ramekind took the identity. Then in rescue mode, after checking with `lsblk` that `vda` is the VPS's disk, stream it over: `ssh root@<ip> 'gunzip -c | dd of=/dev/vda bs=4M conv=fsync' < relay.img.gz`.
   - **A VPS already running a relay image**, keeping its `/perm`. Write the boot and root partitions one by one (`dd` the image's partitions 1 to 3 to `/dev/vda1`–`vda3`), never the image's first 1104 MiB whole: that includes its partition table, which shrinks `/perm` back to the image's size. Rescue mode's e2fsprogs and kernel are too old for `/perm` (made with `orphan_file`), so bring static e2fsprogs 1.47 and write the identity with `debugfs -w`: remove the old files in one session, run `e2fsck -fy`, then write the new ones in another (one session doing both can leave two files sharing a block).
6. `ramekin firmware publish --version <n>` publishes firmware to every relay; each installs it with a test boot and goes back to the old image if it doesn't come up healthy. The kernel has no second copy, so try each firmware in QEMU first.

If the host ever changes the VPS's UUID, ramekind refuses the identity: the relay keeps running its release but takes no updates until it's claimed again.

## Measure with relaytest

Build `relaytest` for each machine that runs a side (`go build ./cmd/relaytest`).

At home, on a computer on the home network:

```sh
relaytest home -relay /dnsaddr/relay.fltr.us
```

`/dnsaddr/relay.fltr.us` names every FLTR relay: relaytest reads the `_dnsaddr.relay.fltr.us` TXT records and uses each relay's IP addresses. `-relay` also takes one relay's address, ending in `/p2p/<peer ID>` (`/dnsaddr/relay.fltr.us/p2p/<peer ID>` picks one relay from the list), and can be given more than once. `-transport quic` or `tcp` and `-ip 4` or `6` keep only the addresses of one transport and IP version.

It reserves a slot on every relay, as the appliance would, prints its own peer ID and the command to run on the away side, and answers probes until stopped. Its key goes in `relaytest-home.key`, so its peer ID stays the same between runs.

Away, for example on a laptop tethered to a phone's mobile data:

```sh
relaytest away -relay /dnsaddr/relay.fltr.us -home <home peer ID>
```

It connects to the relays it can reach, then to home through any of them, then sends a probe every 5 seconds for 2 minutes: a 512-byte request answered with 4 KiB, about the size of one of the appliance's API calls. Each line says how long the probe took and whether it went through the relay or directly, over QUIC or TCP, IPv4 or IPv6. At the end it prints a summary: how long connecting took, whether and when a direct connection appeared, and the median round trip each way. `-json` prints the summary as JSON instead, with times in milliseconds, for collecting runs.

| Flag            | Side | Default              | What it does                                                                       |
| --------------- | ---- | -------------------- | ---------------------------------------------------------------------------------- |
| `-relay`        | both |                      | Relay address ending in `/p2p/<peer ID>`, or `/dnsaddr/relay.fltr.us`; repeatable. |
| `-transport`    | both |                      | Use only the relays' `quic` or `tcp` addresses.                                    |
| `-ip`           | both |                      | Use only the relays' IPv4 (`4`) or IPv6 (`6`) addresses.                           |
| `-home`         | away |                      | The home side's peer ID.                                                           |
| `-duration`     | away | `2m`                 | How long to keep probing.                                                          |
| `-interval`     | away | `5s`                 | Time between probes.                                                               |
| `-json`         | away |                      | Print the report as JSON.                                                          |
| `-key`          | home | `relaytest-home.key` | Identity key file, created if missing.                                             |
| `-port`         | both | `0` (any free port)  | Port to listen on.                                                                 |
| `-no-holepunch` | both |                      | Never try a direct connection.                                                     |

### Check the live relays

`relaytest check` checks each relay in turn, running both sides in one process: it reserves a slot on the relay with a fresh key, then sends 3 probes to itself through the relay, with hole punching off. It exits non-zero if any relay fails, or if the addresses name fewer relays than `-min-relays`, so it works as a monitor:

```sh
relaytest check -relay /dnsaddr/relay.fltr.us -min-relays 2 -transport quic -ip 6
```

It also prints what each relay runs, from the relay's libp2p user agent: `relay runs fltr-relay/0.2.2 firmware/1.0.2 ramekind/v0.4.6 ipv4-config/ok`. The relay asks ramekind for the firmware and ramekind versions at startup over the agent socket in its container (ramekind v0.4.6 and later), since its device API is on loopback only; a firmware update reboots it, so the line is always current. `firmware-pending/<version>` shows firmware waiting for its test boot. Anyone who connects to the relay can read this line, as they could its release version before.

The `relay-check` workflow runs it every 15 minutes against every relay in `/dnsaddr/relay.fltr.us`, over QUIC and over TCP, wanting at least 2 relays, and GitHub emails whoever last changed its schedule when a run fails. GitHub's runners have no IPv6, so the workflow checks IPv4 only. GitHub turns off scheduled workflows in a repository with no activity for 60 days; Renovate's updates keep this one active.

### On an Android phone

The away side can run on the phone itself, in [Termux](https://termux.dev). Build it for Android on the workstation. go-libp2p's wlynxg/anet library, which works around Android's network restrictions, only links with `-checklinkname=0`:

```sh
GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -ldflags=-checklinkname=0 -o relaytest-android ./cmd/relaytest
```

Copy it to the phone, then into Termux's home directory and run it from there. Android won't run programs from shared storage such as Downloads:

```sh
cp ~/storage/downloads/relaytest-android ~/   # after termux-setup-storage
chmod +x ~/relaytest-android
```

For a mobile-data run, turn Wi-Fi off first. Android doesn't let apps list the phone's addresses, so go-libp2p would log `failed to resolve local interface addresses` every minute. The Android build drops that one message: the phone learns its public address from the relay, which is all hole punching needs.

Android also has no `/etc/resolv.conf`, which Go's own resolver needs, so the Android build sends DNS lookups to Safe Surfer's resolvers. That's what lets `-relay /dnsaddr/relay.fltr.us` and `/dns/relay.fltr.us/...` work on the phone. With mobile data on and Wi-Fi off, `./relaytest-android check -relay /dnsaddr/relay.fltr.us -ip 6` checks every relay over IPv6.

## Develop

```sh
go vet ./...
go test -race ./...
```

The tests run a relay, a home side and an away side on loopback, over QUIC and TCP, and check that a relayed connection is cut at its data limit. On loopback the connections always stay relayed: libp2p only tries a direct connection between public addresses.

## License

[MPL-2.0](LICENSE)
