# 2026-11-26 RK3566 board acceptance — baseline and guarded smoke

Overall result: the candidate passed staged observation and a guarded physical-board runtime smoke measured at 396 seconds, with one authenticated Ethernet SSH connection preserved through candidate start and original-binary restoration. The original daemon was restored afterwards. Full DHCP, AP-client, failure-injection, and reboot acceptance remain untested; details and limits are recorded under Phase B below.

## Phase A scope and result

Worktree `D:/workspace/exp-AIoT-rk3566-kimi-refactor`, branch `refactor/native-unix-raii`, HEAD `08fb82723ec6cab649e34459c04f408bded66df8`; it was clean before this report. Phase A performed read-only board inspection only: no candidate deployment/execution, service stop/start, network/AP/STA change, reboot, credential change, or host network change. Raw logs/scripts are in ignored `out/board-acceptance/`.

**All running-daemon, DHCP-state, AP, firewall, and session observations in the Phase A sections are from the installed old binary, not the candidate.** Candidate board behavior was untested at the end of Phase A; the executed Phase B results follow below.

| Check | Result | Evidence |
|---|---|---|
| Serial Android shell and root | **PASS** | COM6, 1,500,000 baud 8N1; sentinel replies; `su 0 id` returned UID 0 |
| Trusted Ethernet SSH | **PASS** | Authenticated `root@192.168.137.94`, same boot ID as serial |
| ADB | **FAIL / unavailable** | Host `adb devices -l` started normally but listed no device |
| Installed `--observe` | **PASS (old binary only)** | Exit 0 and coherent observation JSON |
| Active and idle session observation | **PASS (old binary only)** | `active` with `root@notty`; bounded SSH exit 0; later `idle` |
| Candidate deployment/runtime/DHCP renewal/AP client/STA/AP continuity | **UNTESTED** | No such operation was performed |

## Access, identity, and trusted command

- Board: model `3566X`, device `rk3566`, Android 11/API 30, ARM64, kernel `4.19.232`; `userdebug`, SELinux **Permissive**. Boot ID: `40a625d9-ed21-4463-a6a4-062aace8025f`.
- Serial initially was `uid=2000(shell)`; non-interactive `su 0` gave `uid=0(root)`, context `u:r:su:s0`. DTR/RTS were untouched and every serial helper logged `CLOSED`.
- Ethernet: board `eth0=192.168.137.94/24`, MAC `8c:fc:a0:2c:17:1b`; host adapter remains `192.168.137.1/24`, Up 100 Mbps. Configured fallback `192.168.137.203/24` was not the active address.
- Host ED25519 fingerprint: `SHA256:TWwmvh5PGTHoFb9dB5VEcS5Cl3s2MwEyjV4dkg4ORv4`; it exactly matched the serial-read **public** host key and the existing `known_hosts` entry.
- Working enrolled identity: `C:/Users/Cosine16/.ssh/nanokernel2-rk3366Serv-root`; public fingerprint `SHA256:z6eNcZZDJgfHxR5R6MUexK4pqRlKxXIa+zFOpVqKx+A`. No private key contents or credentials were logged/changed. Codex independently verified this identity; `ubuntu-recovery` was rejected and must not be substituted.

Use this command shape for subsequent supervised read-only SSH (and the same options for `scp` staging in Phase B):

```text
C:/Windows/System32/OpenSSH/ssh.exe -T \
  -o BatchMode=yes -o IdentitiesOnly=yes \
  -o StrictHostKeyChecking=yes -o UpdateHostKeys=no \
  -o UserKnownHostsFile=D:/workspace/exp-AIoT-rk3566/state/known_hosts \
  -o GlobalKnownHostsFile=none -o HostKeyAlgorithms=ssh-ed25519 \
  -o HostKeyAlias=192.168.137.203 -o ConnectTimeout=6 \
  -o ConnectionAttempts=1 -o PreferredAuthentications=publickey \
  -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no \
  -o NumberOfPasswordPrompts=0 \
  -i C:/Users/Cosine16/.ssh/nanokernel2-rk3366Serv-root \
  root@192.168.137.94 '<bounded read-only command>'
```

The successful command returned Ubuntu `uid=0(root)`, `aarch64`, and the serial boot ID. The 15-second active-session probe emitted both end markers and `ssh_exit=0`; Codex also had no ongoing session. Final serial status was idle and its helper closed normally.

## Installed old-binary baseline

- Init states at `2026-11-26T13:35:14+08:00`: `rk3566_field_network`, `rk3566_sshd`, `fieldnet_config`, and `rk3566_tailscale` were `running`; status reported `tailnetState=NoState`. No lifecycle changes were made.
- Daemon PID 1176 (snapshot), PPID 1, root, one thread, VmRSS 3072 KiB; executable `/data/vendor/field-network/bin/field-networkd`.
- Installed SHA256: `add47f1f38ac4a1bf9e4b4ec1e32db085af4c3416e10cc2f550f5625c7cbafda`. There is no version subcommand; this hash is the build identity.
- `config.json` and `applied.json` matched at revision 1; runtime `appliedRevision=1`. Interfaces `eth0`/`wlan0`, DHCP wait 45 s, hotspot idle 300 s, STA retry 30 s, link failure 30 s.
- `wired.offer` and `wired.owned` recorded `eth0`, `192.168.137.94/24`, router/DNS `192.168.137.1`; main default route was `proto 186`, `metric 42700`. This is old-daemon owned-state evidence only; no renewal was induced or proved.
- `wlan0` was type AP, Wi-Fi STA disabled/not connected. Initial status: hotspot active at `192.168.241.219/24`, reason `hotspot has externally managed address`; later active/final-idle samples showed `192.168.91.182/24`. Configured hotspot CIDR was `192.168.86.1/24`; `wireless.owned` and `healthy.boot` were absent. Do not adopt/delete this external address based on equality or assumption.
- Both IPv4 and IPv6 `FORWARD` had `-i wlan0` and `-o wlan0` `rk3566-field-ap` DROP rules, followed by Android chains. No ownership journal existed, so Phase B must preserve these rules and must not infer candidate ownership.
- SSH listened on `0.0.0.0:22`. Initial and final samples were idle. During the bounded authenticated session, old-daemon status was `sessionState=active`, local address `192.168.137.94`, with one established TCP/22 socket and `sshd: root@notty`; Ethernet stayed `.94`.
- Tools: `ip`, `iw`, `iptables`, `ip6tables`, `dnsmasq`, `arping`, `cmd`, `wpa_cli`, and BusyBox are present. BusyBox lists `udhcpc` and `arping`; standalone `udhcpc` is absent. `iw phy` advertises managed+AP combinations, but real client/concurrency behavior is unproved.

## Candidate artifacts (host verification only)

| Artifact | SHA256 | Format |
|---|---|---|
| `out/android-codex-wireless-final/field-networkd` (**only Phase B candidate**) | `282f9434e6f8cc584a542f70e740c2580528f2b7a1d9a6988a2e4d280b1f1137` | ELF64 LSB PIE, ARM aarch64, Android 30, `/system/bin/linker64`, NDK r28c |
| `out/android-wireless-fixed/field-networkd` (alternate build, not selected) | `62972ed71fba310e00d5dc8b7f6e486264ade62e60088b45d830befc7a7d4c50` | ELF64 ARM aarch64 Android 30; different BuildID/hash |

At the end of Phase A, neither candidate had been copied to or executed on the board. Host mocks/builds are not evidence of real DHCP, hotspot continuity, firewall behavior, or SSH continuity.

## Raw evidence index

- `serial-probe-20261126T132721+0800.log`, `serial-root-20261126T132949+0800.log`
- `serial-baseline-20261126T133513+0800.log` (identity, services, hash, revisions, network, tools, Wi-Fi, rules, old `--observe`)
- `ssh-access-20261126T134133+0800.log`, `codex-access-notes.md` (trusted authentication)
- `serial-active-20261126T134257+0800.log`, `ssh-active-20261126T134257+0800.log`
- `serial-idle-20261126T134454+0800.log` (post-session idle; all commands complete and `CLOSED`)
- `candidate-file.txt`, `candidate-sha256.txt`, `host-network-20261126T133015+0800.json`, `adb-inventory-20261126T133015+0800.log`

## Phase B executed result — guarded runtime smoke PASS

The selected candidate executed on the physical board on 2026-11-26, approximately 14:55–15:02 Asia/Shanghai. This was a temporary native-daemon replacement followed by mandatory restoration of the original executable. It did not exercise deliberate outages, AP-client traffic, or DHCP/failure injection.

Kimi performed the baseline/staging/observation checks and wrote the board-side supervisor, watchdog and shared restore scripts. Codex reviewed them, required Kimi to correct invalid shell failure flow and verify six offline cases, and independently reran those cases. A later Kimi CLI call stalled on a host-only probe and was stopped before board mutation. Codex then executed the reviewed Kimi scripts through a bounded Windows wrapper and independently checked the captured evidence. No product code was changed during acceptance.

| Check | Result and measured evidence |
|---|---|
| Candidate staged `--observe` | **PASS**; exit 0, exact before/after address, route, AP, listener, rule and relevant file-hash snapshots matched |
| Candidate live identity | **PASS**; one init-managed process, PID **27762**, start ticks **644036**; both installed file and `/proc/27762/exe` matched `282f9434e6f8cc584a542f70e740c2580528f2b7a1d9a6988a2e4d280b1f1137` |
| Candidate measured runtime | **PASS**; supervisor monotonic counter **396 seconds**, stable PID, no restart; crosses configured 30/45/300-second windows |
| One authenticated Ethernet SSH connection | **PASS**; heartbeat covered approximately **431 seconds**, start/end markers, process exit **0**; the same remote SSH PID **27001** and socket inode **895028** appear in all **29** pre/candidate/post snapshots |
| Observed session/network/config state | **PASS within the active-session interval**; all 29 samples reported `active`, revision **1**, `eth0=192.168.137.94/24`, externally managed AP `wlan0=192.168.186.23/24`, and unchanged config/applied hashes |
| Existing AP isolation rules | **PASS for rule preservation**; IPv4 and IPv6 FORWARD rule text was identical in all 29 samples, including both `-i/-o wlan0` DROP rules; packet-level enforcement was not tested |
| Runtime memory snapshot | Candidate VmRSS **3220 KiB** during monitored operation; this is not an idle CPU/memory benchmark |
| Explicit original restoration | **PASS**; restore exit **0**, old executable hash verified through running `/proc/9484/exe`, original PID **9484**; same SSH connection remained active through restoration |
| Watchdog completion | **PASS**; unique completion marker acknowledged, `WATCHDOG_DISARMED` recorded, watchdog PID **26939** absent in final fresh serial sample |
| Final access and idle observation | **PASS**; fresh old-binary `--observe` and status at **15:02:45** reported `idle`, no established TCP/22 session, Ethernet `.94`, listener present; all four existing init services were running at the recovery snapshot |

The final fresh old-binary sample reported **hotspot inactive**, mode `waiting`; the earlier active-session snapshots retained the AP address. Do not claim post-idle AP stability from this smoke run or attribute that later transition to the candidate without further diagnosis. `tailnetState` remained `NoState`, as in the baseline.

### Final board state and rollback evidence

- Original daemon is restored and running, executable SHA256 **`add47f1f38ac4a1bf9e4b4ec1e32db085af4c3416e10cc2f550f5625c7cbafda`**, PID **9484** at the final sample. The candidate is no longer the running daemon.
- Existing config/applied revision **1** was retained. No config or ownership snapshot was blindly restored; no AP/STA/address/firewall cleanup, credential changes, reboot, or other-service restart was performed by the test scripts.
- Private original backup remains on Android at `/data/vendor/field-network/acceptance-backup/20261126-phaseB-40a625d9`; tokened control/recovery logs remain under `/data/local/tmp/field-network-pb20261126T135836-control`. These paths have already been used: **do not rerun their creation/swap commands blindly**.
- Host logs and retrieved samples are under ignored `out/board-acceptance/`: `codex-smoke-{launch,proof,supervisor,recovery,idle,fresh-idle}.log`, `codex-smoke-ssh.log`, and `field-network-pb20261126T135836-evidence/`. Host orchestration ended with exit **0** and `REVIEWED_SMOKE_COMPLETE`; serial handles and the heartbeat process were closed.
- Setup failures were caught before service mutation: descriptor-form flock failed on Android; the tested pathname/command wrapper passed acquisition/contention/release checks. Invalid shell `goto` flow was corrected by Kimi and checked with the actual extracted candidate function before deployment. Neither failure is counted as a candidate runtime failure or successful test evidence.

### Acceptance limits and remaining work

This board uses **SELinux Permissive**. Runtime audit denials were observed, so this result does not prove operation under SELinux Enforcing.

The active-session timer smoke establishes observed continuity across this controlled replacement/run/restore interval. It does not prove every recovery branch, unknown-session handling, the SSH check/use race, or packet-level hotspot isolation. Real DHCP renewal/fallback, AP-client DHCP/authenticated SSH/forwarding-negative tests, STA/AP transitions, wireless ownership reconstruction, rollback/failure injection, independent uplink/tailnet access, and reboot recovery remain **UNTESTED** on the board. Full AP-client tests require an independent Wi-Fi client, not yet confirmed.
