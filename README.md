# 📱 Android Home Gateway: Persistent Tailscale Subnet Router

This project transforms a rooted Android device (OnePlus 6T) into a permanent, "always-on" home network gateway. By running Tailscale as a system daemon via Magisk, we bypass Android's aggressive battery management to provide 24/7 remote access to local ISP media servers and home network resources.

---

## 🚀 Quick Start

- Install Modules: Flash `Tailscaled` and `MagiskSSH` in the Magisk app.
- Initialize: Connect via SSH and run `tailscale up` with your subnet routes.
- Protect: Install `ACCA` to lock battery charging between 70%–75%.

---

## ✨ Features

| Feature | Description |
| :--- | :--- |
| **Persistent VPN** | Runs as a Magisk daemon; survives reboots and avoids process killing. |
| **Subnet Routing** | Access your entire home network (192.168.0.0/24) from anywhere. |
| **Exit Node** | Route all internet traffic through your home ISP to access geo-blocked media. |
| **Remote Management** | Secure SSH access (Port 22) with Key-based authentication. |
| **Battery Longevity** | Automated charging control to prevent battery swelling during 24/7 plug-in. |

---

## 🧪 Tested On

| Component | Version |
| :--- | :--- |
| **Device** | OnePlus 6T |
| **ROM** | crDroid 10 (Android 14) |
| **Magisk** | v30.7 |
| **Tailscaled Module** | v2.0.0.1 |
| **MagiskSSH** | Latest |

---

## 🛠 Installation

### 1. Prerequisites
- A rooted Android device with **Magisk** installed.
- A Tailscale account.
- SSH Keys generated on your client machine (Laptop/PC).

### 2. Install Magisk Modules
Download and install the following modules via the Magisk app:
- **[Tailscaled Magisk Module](https://github.com/anasfanani/magisk-tailscaled):** Runs the Tailscale binary as a background service.
- **[MagiskSSH](https://gitlab.com/d4rcm4rc/MagiskSSH):** Provides a robust SSH server.
- *Note: Place your public key in `/data/ssh/authorized_keys` to enable key-based auth.*

### 3. Configure Tailscale
Open a terminal (via ADB or a Terminal Emulator app) and run the following command to initialize the gateway:

```bash
# Replace <ISP_SUB_IP> with your ISP's specific media server subnet
tailscale up --advertise-routes=192.168.0.0/24,<ISP_SUB_IP> --advertise-exit-node
```

- Follow the URL provided in the output to log in.
- In the **Tailscale Admin Console**:
  - Find your Android device.
  - Go to **Edit Route Settings**.
  - Enable all advertised subnets and the Exit Node toggle.
  - Select **Disable Key Expiry** to ensure the connection never drops.

### 4. Battery Protection (ACCA)
To prevent battery degradation while the phone is plugged in 24/7:
- Install the **[ACCA App](https://f-droid.org/packages/mattecarra.accapp/)**.
- Set the **Stop Charging** limit to `75%`.
- Set the **Start Charging** limit to `70%`.
- Apply the settings (this will automatically install the necessary `acc` Magisk module).

---

## ✅ Verifying the Setup

After a reboot, confirm the gateway is running:

**Option A — Via SSH:**
```bash
ssh root@<your-phone-tailscale-ip> -p 22
tailscale status
```
You should see your device listed as active with the advertised subnets.

**Option B — Via Tailscale Admin Console:**
- Open the [Tailscale Admin Console](https://login.tailscale.com/admin/machines).
- Your Android device should appear as **Connected**.

---

## 📝 Usage

### Accessing the Phone via SSH
From your laptop (connected to Tailscale), use:
```bash
ssh root@<your-phone-tailscale-ip> -p 22
```

### Accessing Home Media Servers
Once Tailscale is active on your remote device (Laptop/Phone):
- Navigate to your ISP media server's local IP (e.g., `http://192.168.0.100`).
- The traffic will automatically route through your OnePlus 6T gateway.

### Using as an Exit Node
If you need to browse the web as if you were at home:
- **On Mobile:** Tailscale App > Three dots > Use Exit Node > Select your Android Gateway.
- **On Desktop:** Tailscale Icon > Exit Node > Select your Android Gateway.

---

## 📊 Gateway Monitoring Dashboard

A lightweight, read-only Go + embedded Web UI daemon (`dashboard/`) runs directly on the device as a Magisk module (`tailscale-dash`) and binds **strictly** to the `tailscale0` IPv4 interface on port `8080` (unreachable over Wi-Fi/LAN).

- **Live Telemetry:** Battery & ACCA charge/thermal band (`sysfs` + `vr25/acc`), `tailscaled` LocalAPI routes/peers, `tailscale0`/`wlan0` throughput, Wi-Fi RSSI/link speed, system load/memory/`/data` disk, daemon status (including `cloudflared` and `gateway-watchdog`), and HTTP intranet target probes.
- **Smart Watchdog Card:** Read-only panel displaying `gateway-watchdog` live state, heartbeat age, `usb/present` mains power status, 24h reboot budget, incident count, and recent log events.
- **In-Memory 24h History:** Circular ring buffer (zero flash wear) backing 1h / 6h / 24h charts.
- **Access:** Open `http://<your-phone-tailscale-ip>:8080` from any device on your Tailnet (returns `405` on non-`GET`/`HEAD` requests).
- **Build & Live Deploy (No Reboot):**
  ```bash
  # Cross-compile static ARM64 binary + Magisk zip (dashboard/dist/tailscale-dash-magisk.zip)
  ./dashboard/build.sh

  # Copy dashboard/config.example.json -> dashboard/config.local.json with your probe URLs, then deploy via ADB:
  ./dashboard/deploy-adb.sh
  ```

---

## 🛡️ Smart LAN & Tunnel Watchdog (`gateway-watchdog`)

A bootloop-safe POSIX shell watchdog (`watchdog/`) runs on the OnePlus 6T as a Magisk module (`gateway-watchdog` v2.0.0) under a heartbeat-monitored supervisor (`watchdog-supervisor.sh`), holding `/sys/power/wake_lock` (`gateway_watchdog`) and keeping zero routine writes to flash (counters in `/dev/gateway-watchdog` RAM `tmpfs`; logs capped at `256 KB`).

- **Kernel Policy-Route Guards:**
  - `pref 12900` (`from all to <wlan0_cidr> lookup wlan0`, validated `>= /16` and non-overlapping `100.64.0.0/10`): keeps local LAN/router traffic (`192.168.0.1`) on `wlan0` instead of being hijacked by Tailscale's `table 52` (`pref 13001`). *Trade-off:* while `12900` is active, the phone itself cannot reach TrueNAS's overlapping `192.168.0.x` subnet over Tailscale.
  - `pref 30500` (`from all fwmark 0x0/0xffff iif lo lookup wlan0`): fallback for unmarked root daemons (`tailscaled`, `cloudflared`) if Android drops rule `29998` during captive-portal de-validation (also sets `captive_portal_mode 0`).
- **7-State Machine & Probes:** Distinguishes `BOOT_GRACE`, `HEALTHY`, `LAN_DOWN`, `WRONG_NETWORK` (debounced 3 ticks, 10m rate limit; router MAC changes ignored if WAN passes), `ROUTE_BROKEN` (bound pass + unbound fail), `ISP_OUTAGE` (never reboots when router is reachable but WAN fails), and `DAEMON_DOWN` (checks `tailscaled` `BackendState`/`Self.Online`, `cloudflared` `:20241/ready`, and `tailscale-dash` `:8080/api/stats` with per-daemon backoff).
- **Power-Outage & Reboot Budget Safety:** Skips Tier 3 reboots when `usb/present == 0` (mains power outage, avoiding false triggers from ACCA's charging-switch coasting), battery `< 15%`, invalid pre-2024 clock, `/data/adb/gateway-watchdog/disable` present, or after `3` reboots in 24h (`1h` / `3h` / `6h` cooldowns).
- **Test, Build & Deploy:**
  ```bash
  # Run syntax checks + 11 off-device state-machine tests + build Magisk zip
  ./watchdog/build.sh

  # Deploy live over SSH with a 120s setsid auto-revert safety guard
  ./watchdog/deploy-ssh.sh
  ```

---

## 💡 Notes & Tips

> [!IMPORTANT]
> **Why Magisk over the Play Store App?**
> Standard Android apps are subject to "Battery Optimization." Even with "Don't Optimize" checked, Android may kill the process during low memory states. The Magisk module runs at the system level (daemon), making it invisible to the Android task killer.

> [!TIP]
> **Remote Scrcpy**
>
> Mirror your phone's screen over the VPN by following these steps:
>
> **1. Enable ADB over TCP/IP (Run via SSH on the phone)**
> ```bash
> setprop service.adb.tcp.port 5555
> stop adbd
> start adbd
> ```
>
> **2. Connect and Launch (Run on your computer)**
> ```bash
> adb connect <your-phone-tailscale-ip>:5555
> scrcpy -e
> ```

> [!CAUTION]
> **Heat Management:**
> Even with ACCA, keeping a phone screen on or in a poorly ventilated area can cause heat. Keep the screen off and place the device in a cool, open area.

---

## ❓ Troubleshooting

**Q: SSH connection is refused.**
- Ensure the MagiskSSH module is active.
- Check if your public key is correctly placed in `/data/ssh/authorized_keys` with `600` permissions.
- Verify you are using Port 22.

**Q: Subnets are not reachable.**
- Verify you clicked "Approve" in the Tailscale Admin Console under "Route Settings."
- Run `tailscale status` via SSH to ensure the daemon is running.

**Q: ACCA is not stopping the charge.**
- Some kernels require a specific "Charging Switch." Open the ACCA app and run the "Switch Test" to find the one compatible with your device.

---

### Real-World Pitfalls & Fixes

Lessons learned from running this gateway 24/7 in production:

1. **Unmarked root daemons hit `network is unreachable` after a brief ISP blip:**
   - Android places `default` in `table wlan0` (not `table main`) and removes `ip rule 29998` if captive-portal validation fails once, stranding root daemons (`tailscaled`, `cloudflared`) on rule `32000: unreachable` even after internet returns.
   - **Fix:** Set `settings put global captive_portal_mode 0` and keep a `pref 30500` fallback `ip rule` (`gateway-watchdog`).

2. **Overlapping LAN subnet (`192.168.0.0/24`) hijacked into `tailscale0`:**
   - With `--accept-routes=true`, Tailscale's `pref 13001` (`lookup 52`) overrides `wlan0` for unmarked traffic to the local router (`192.168.0.1`).
   - **Fix:** Disable `--accept-routes` on the gateway, or use `gateway-watchdog`'s `pref 12900` local-LAN rule (`from all to <wlan0_cidr> lookup wlan0`).

3. **`tailscaled` stops accepting connections (`too many open files` after ~2 days):**
   - Polling `tailscaled.sock` with a new Go `http.Transport` per request leaks idle keep-alive Unix sockets until hitting the `32,768` FD limit.
   - **Fix:** Reuse the transport or set `DisableKeepAlives: true` + `CloseIdleConnections()` (fixed in `dashboard/`).

4. **Static Linux Go binaries (`cloudflared`) on Android:**
   - Android omits `/etc/resolv.conf` and `/etc/ssl/certs`. Supply `resolv.conf` via a Magisk `system/etc/resolv.conf` overlay and set `SSL_CERT_DIR=/apex/com.android.conscrypt/cacerts`.
   - Never mount `tmpfs` over `/system/etc` inside `toybox unshare -m` without `MS_PRIVATE` — Android's `/` mount propagation is `shared`, so it will mask `/system/etc` globally.

5. **ACCA false `Discharging` readings in watchdogs:**
   - While ACCA pauses charging inside its `70–75%` band, `/sys/class/power_supply/usb/online` reads `0` and `battery/status` reads `Discharging`.
   - **Fix:** Read `/sys/class/power_supply/usb/present` instead to detect actual mains power outages.
