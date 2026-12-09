(() => {
  'use strict';

  const NS = 'http://www.w3.org/2000/svg';
  const POLL_MS = 5000;

  const appState = {
    theme: 'dark',
    range: '24h',
    lastData: null,
    lastFetchedAt: 0,
    lastError: null,
    inFlight: false,
  };

  function readQueryParams() {
    const params = new URLSearchParams(window.location.search);
    const t = params.get('theme');
    const r = params.get('range');
    if (t === 'light' || t === 'dark') appState.theme = t;
    if (r === '1h' || r === '6h' || r === '24h') appState.range = r;
  }

  function svgEl(tag, attrs = {}, parent = null) {
    const el = document.createElementNS(NS, tag);
    for (const [k, v] of Object.entries(attrs)) {
      if (v !== null && v !== undefined) el.setAttribute(k, String(v));
    }
    if (parent) parent.appendChild(el);
    return el;
  }

  function cssVar(name, fb) {
    const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    return v || fb;
  }

  function esc(val) {
    return String(val ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  function fmtBytes(bytes) {
    if (bytes === null || bytes === undefined || Number.isNaN(bytes)) return '—';
    const b = Number(bytes);
    if (b < 1024) return `${b} B`;
    if (b < 1024 ** 2) return `${(b / 1024).toFixed(1)} KiB`;
    if (b < 1024 ** 3) return `${(b / 1024 ** 2).toFixed(2)} MiB`;
    return `${(b / 1024 ** 3).toFixed(2)} GiB`;
  }

  function fmtStorageGB(bytes) {
    if (!bytes) return '—';
    return `${(bytes / 1e9).toFixed(1)} GB`;
  }

  function bpsToMbps(bps) {
    if (!bps || bps < 0) return 0;
    return +((bps * 8) / 1_000_000).toFixed(2);
  }

  function fmtMbpsLabel(bps) {
    const mbps = (bps * 8) / 1_000_000;
    if (mbps < 0.01 && bps > 0) return `${((bps * 8) / 1000).toFixed(1)} Kbps`;
    return `${mbps.toFixed(2)} Mbps`;
  }

  function fmtUptime(sec) {
    if (!sec || sec < 0) return { main: '—', tail: '' };
    const totalMins = Math.floor(sec / 60);
    const days = Math.floor(totalMins / 1440);
    const hours = Math.floor((totalMins % 1440) / 60);
    const mins = totalMins % 60;
    if (days > 0) return { main: `${days}d ${hours}h`, tail: `${mins}m` };
    if (hours > 0) return { main: `${hours}h`, tail: `${mins}m` };
    return { main: `${mins}m`, tail: `${Math.floor(sec % 60)}s` };
  }

  function fmtClockFromUnix(unixSec) {
    const d = new Date(unixSec * 1000);
    const hh = String(d.getHours()).padStart(2, '0');
    const mm = String(d.getMinutes()).padStart(2, '0');
    return `${hh}:${mm}`;
  }

  function roundTicks(min, max, count = 4) {
    if (max <= min) max = min + 1;
    const raw = (max - min) / count;
    const mag = 10 ** Math.floor(Math.log10(raw));
    const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw) || 10 * mag;
    const lo = Math.floor(min / step) * step;
    let hi = Math.ceil(max / step) * step;
    if (hi <= max) hi += step;
    const out = [];
    for (let v = lo; v <= hi + step / 2; v += step) out.push(+v.toFixed(6));
    return out;
  }

  function showChartEmpty(container, message) {
    container.innerHTML = '';
    const empty = document.createElement('div');
    empty.className = 'chart-empty';
    empty.textContent = message;
    container.appendChild(empty);
  }

  function drawMultiLineChart(container, config) {
    if (!config.labels || config.labels.length < 2) {
      showChartEmpty(container, config.emptyMessage || 'Collecting history samples…');
      return;
    }

    container.innerHTML = '';
    const w = Math.max(container.clientWidth || 560, 280);
    const measuredH = container.getBoundingClientRect().height;
    const h = Math.max(210, Math.min(280, measuredH > 200 ? Math.round(measuredH) : 210));
    const padL = 44;
    const padR = 14;
    const padT = config.annotation ? 26 : 12;
    const padB = 24;
    const plotW = w - padL - padR;
    const plotH = h - padT - padB;

    const allVals = config.series.flatMap((s) => s.values);
    const maxRaw = Math.max(0.5, ...allVals);
    const yTicks = config.fixedTicks || roundTicks(0, maxRaw, 4);
    const yMin = yTicks[0];
    const yMax = yTicks[yTicks.length - 1];

    const svg = svgEl('svg', {
      viewBox: `0 0 ${w} ${h}`,
      width: '100%',
      height: h,
      role: 'img',
      'aria-label': config.ariaLabel,
    }, container);

    const gridColor = cssVar('--grid', '#20242b');
    const faintColor = cssVar('--faint', '#8b929e');
    const borderColor = cssVar('--border', '#23272e');
    const textColor = cssVar('--text', '#f3f4f6');

    const xFor = (i) => padL + (i / (config.labels.length - 1)) * plotW;
    const yFor = (val) => padT + plotH - ((val - yMin) / (yMax - yMin)) * plotH;

    if (config.band) {
      const yTop = yFor(config.band.hi);
      const yBot = yFor(config.band.lo);
      svgEl('rect', {
        x: padL,
        y: yTop,
        width: plotW,
        height: Math.max(1, yBot - yTop),
        fill: config.band.color,
        opacity: cssVar('--chart-span', '0.12'),
      }, svg);
    }

    yTicks.forEach((tick, idx) => {
      const y = yFor(tick);
      svgEl('line', {
        x1: padL,
        y1: y,
        x2: padL + plotW,
        y2: y,
        stroke: idx === 0 ? borderColor : gridColor,
        'stroke-width': idx === 0 ? 1.5 : 1,
      }, svg);

      const lbl = svgEl('text', {
        x: padL - 7,
        y: y + 4,
        'text-anchor': 'end',
        fill: faintColor,
        'font-size': 11,
        'font-family': cssVar('--font', 'sans-serif'),
      }, svg);
      lbl.textContent = config.formatY ? config.formatY(tick) : String(tick);
    });

    if (config.refLines) {
      config.refLines.forEach((ref) => {
        if (ref.value < yMin || ref.value > yMax) return;
        const ry = yFor(ref.value);
        svgEl('line', {
          x1: padL,
          y1: ry,
          x2: padL + plotW,
          y2: ry,
          stroke: ref.color,
          'stroke-width': 1,
          'stroke-dasharray': '3 3',
        }, svg);
        const rt = svgEl('text', {
          x: padL + plotW - 2,
          y: ry - 4,
          'text-anchor': 'end',
          fill: ref.color,
          'font-size': 11,
        }, svg);
        rt.textContent = ref.label;
      });
    }

    const maxLabels = w < 420 ? 4 : 6;
    const step = Math.max(1, Math.ceil((config.labels.length - 1) / (maxLabels - 1)));
    for (let i = 0; i < config.labels.length; i += step) {
      const x = xFor(i);
      const anchor = i === 0 ? 'start' : i >= config.labels.length - step ? 'end' : 'middle';
      const xl = svgEl('text', {
        x,
        y: h - 5,
        'text-anchor': anchor,
        fill: faintColor,
        'font-size': 11,
      }, svg);
      xl.textContent = config.labels[i];
    }

    config.series.forEach((s) => {
      const pts = s.values.map((v, i) => `${xFor(i).toFixed(1)},${yFor(v).toFixed(1)}`).join(' ');
      svgEl('polyline', {
        points: pts,
        fill: 'none',
        stroke: s.color,
        'stroke-width': 2,
        'stroke-linejoin': 'miter',
      }, svg);
    });

    if (config.annotation && config.annotation.index >= 0) {
      const idx = config.annotation.index;
      const ax = xFor(idx);
      const ay = yFor(config.annotation.value);
      svgEl('line', {
        x1: ax,
        y1: padT - 6,
        x2: ax,
        y2: ay,
        stroke: faintColor,
        'stroke-width': 1,
      }, svg);
      svgEl('circle', {
        cx: ax,
        cy: ay,
        r: 3.5,
        fill: config.annotation.color,
      }, svg);
      const anchor = ax > padL + plotW * 0.6 ? 'end' : 'start';
      const labelX = anchor === 'end' ? ax - 6 : ax + 6;
      const at = svgEl('text', {
        x: labelX,
        y: padT - 10,
        'text-anchor': anchor,
        fill: textColor,
        'font-size': 11,
        'font-weight': 500,
      }, svg);
      at.textContent = config.annotation.label;
    }

    const guide = svgEl('line', {
      x1: 0,
      y1: padT,
      x2: 0,
      y2: padT + plotH,
      stroke: faintColor,
      'stroke-width': 1,
      opacity: 0,
    }, svg);

    const tooltip = document.createElement('div');
    tooltip.className = 'chart-tooltip num';
    container.appendChild(tooltip);

    const hitRect = svgEl('rect', {
      x: padL,
      y: padT,
      width: plotW,
      height: plotH,
      fill: 'transparent',
      style: 'cursor: crosshair',
    }, svg);

    hitRect.addEventListener('mousemove', (ev) => {
      const rect = svg.getBoundingClientRect();
      const relX = ((ev.clientX - rect.left) / rect.width) * w;
      const idx = Math.max(0, Math.min(config.labels.length - 1, Math.round(((relX - padL) / plotW) * (config.labels.length - 1))));
      const gx = xFor(idx);
      guide.setAttribute('x1', gx);
      guide.setAttribute('x2', gx);
      guide.setAttribute('opacity', '0.7');

      const summary = config.series.map((s) => `${s.name}: ${s.values[idx]}${s.unit}`).join(' · ');
      tooltip.textContent = `${config.labels[idx]} (${summary})`;
      tooltip.classList.add('is-visible');

      const tipLeft = Math.min(rect.width - tooltip.offsetWidth - 8, Math.max(8, (gx / w) * rect.width - tooltip.offsetWidth / 2));
      tooltip.style.left = `${tipLeft}px`;
      tooltip.style.top = '4px';
    });

    hitRect.addEventListener('mouseleave', () => {
      guide.setAttribute('opacity', '0');
      tooltip.classList.remove('is-visible');
    });
  }

  function drawGauge(container, opts) {
    if (opts.value === null || opts.value === undefined || Number.isNaN(opts.value)) {
      container.innerHTML = '';
      return;
    }
    container.innerHTML = '';
    const w = Math.max(container.clientWidth || 360, 220);
    const h = 38;
    const padX = 4;
    const barW = w - padX * 2;
    const barY = 8;
    const barH = 10;

    const svg = svgEl('svg', {
      viewBox: `0 0 ${w} ${h}`,
      width: '100%',
      height: h,
      role: 'img',
      'aria-label': opts.ariaLabel,
    }, container);

    const xAt = (v) => padX + ((v - opts.min) / (opts.max - opts.min)) * barW;
    const raised = cssVar('--raised', '#191c20');
    const border = cssVar('--border', '#23272e');
    const faint = cssVar('--faint', '#8b929e');
    const text = cssVar('--text', '#f3f4f6');

    svgEl('rect', {
      x: padX,
      y: barY,
      width: barW,
      height: barH,
      rx: 3,
      fill: raised,
      stroke: border,
      'stroke-width': 1,
    }, svg);

    if (opts.band && opts.band[1] > opts.band[0]) {
      const bx = xAt(opts.band[0]);
      const bw = xAt(opts.band[1]) - bx;
      svgEl('rect', {
        x: bx,
        y: barY + 1,
        width: bw,
        height: barH - 2,
        fill: opts.bandColor,
        opacity: 0.25,
      }, svg);
    }

    const fillW = Math.max(2, xAt(Math.min(opts.max, Math.max(opts.min, opts.value))) - padX);
    svgEl('rect', {
      x: padX,
      y: barY + 2,
      width: fillW,
      height: barH - 4,
      rx: 2,
      fill: opts.fillColor,
    }, svg);

    const vx = xAt(Math.min(opts.max, Math.max(opts.min, opts.value)));
    svgEl('line', {
      x1: vx,
      y1: barY - 3,
      x2: vx,
      y2: barY + barH + 3,
      stroke: text,
      'stroke-width': 2,
    }, svg);

    (opts.tickMarks || opts.ticks).forEach((tk) => {
      const tx = xAt(tk.val);
      svgEl('line', {
        x1: tx,
        y1: barY,
        x2: tx,
        y2: barY + barH + 4,
        stroke: tk.color || faint,
        'stroke-width': 1,
      }, svg);
    });

    opts.ticks.forEach((tk) => {
      const tx = xAt(tk.val);
      const t = svgEl('text', {
        x: tx,
        y: h - 2,
        'text-anchor': tk.anchor || 'middle',
        fill: tk.color || faint,
        'font-size': 11,
      }, svg);
      t.textContent = tk.label;
    });
  }

  function renderErrorState(message) {
    const errBox = document.getElementById('api-error');
    const errMsg = document.getElementById('api-error-msg');
    errBox.hidden = false;
    errMsg.textContent = message;

    const heroPill = document.getElementById('hero-status-pill');
    heroPill.className = 'pill pill-negative';
    heroPill.textContent = 'Offline / Error';
    document.getElementById('hero-finding').textContent = 'Live telemetry unavailable. No mock or cached fallback values are shown.';
    document.getElementById('freshness-line').textContent = 'Telemetry unreachable';

    const idsToBlank = [
      'kpi-uptime', 'kpi-uptime-sub', 'kpi-battery', 'kpi-battery-sub',
      'kpi-thermal', 'kpi-thermal-sub', 'kpi-mesh', 'kpi-mesh-sub',
      'kpi-wifi', 'kpi-wifi-sub', 'throughput-live', 'throughput-totals',
      'env-charge-readout', 'env-temp-readout', 'kv-switch', 'kv-draw',
      'kv-cap', 'kv-sensors', 'peers-summary', 'peers-node-ip', 'peers-tailnet',
      'history-summary', 'history-footer', 'res-mem-val', 'res-cpu-val', 'res-disk-val',
    ];
    idsToBlank.forEach((id) => {
      const el = document.getElementById(id);
      if (el) el.textContent = '—';
    });
    document.getElementById('acca-pill').className = 'pill pill-neutral';
    document.getElementById('acca-pill').textContent = '—';
    document.getElementById('probes-pill').className = 'pill pill-negative';
    document.getElementById('probes-pill').textContent = 'Unavailable';
    document.getElementById('probes-tbody').innerHTML = '';
    document.getElementById('peers-tbody').innerHTML = '';
    document.getElementById('daemon-list').innerHTML = '';
    document.getElementById('route-strip').innerHTML = '<div class="route-item"><span class="route-meta">Telemetry unavailable</span></div>';
    document.getElementById('gauge-charge').innerHTML = '';
    document.getElementById('gauge-thermal').innerHTML = '';
    showChartEmpty(document.getElementById('chart-throughput'), 'Unavailable — telemetry API error');
    showChartEmpty(document.getElementById('chart-acca-history'), 'Unavailable — telemetry API error');
  }

  function renderLive(data) {
    document.documentElement.dataset.theme = appState.theme;
    document.getElementById('theme-label').textContent = appState.theme === 'dark' ? 'Light' : 'Dark';

    document.querySelectorAll('#range-switch .seg-btn').forEach((btn) => {
      btn.classList.toggle('is-active', btn.dataset.range === appState.range);
    });

    const errBox = document.getElementById('api-error');
    const errMsg = document.getElementById('api-error-msg');
    if (data.errors && data.errors.length > 0) {
      errBox.hidden = false;
      errMsg.textContent = `Partial collector error: ${data.errors.join(' · ')}`;
    } else {
      errBox.hidden = true;
    }

    const ts = data.tailscale;
    const batt = data.battery;
    const sys = data.system;
    const netStats = data.network || {};
    const probes = Array.isArray(data.probes) ? data.probes : [];
    const dev = data.device || {};

    const hostLabel = (ts && ts.host_name) || dev.model || 'gateway';
    document.title = `${hostLabel} — Gateway Dashboard`;
    document.getElementById('brand-name').textContent = hostLabel;
    document.getElementById('bind-chip').textContent = data.bind_addr
      ? `${data.bind_addr} · ${data.bind_interface || 'tailscale0'} only`
      : '—';
    document.getElementById('hero-title').textContent = dev.model
      ? `${dev.model} Gateway`
      : 'Android Home Gateway';

    const okProbes = probes.filter((p) => p.ok).length;
    const heroPill = document.getElementById('hero-status-pill');
    if (data.status === 'warn') {
      heroPill.className = 'pill pill-warning';
      heroPill.textContent = batt ? `Thermal warning · ${batt.temp_c.toFixed(1)} °C` : 'Warning';
    } else if (data.status === 'degraded') {
      heroPill.className = 'pill pill-negative';
      heroPill.textContent = probes.length > 0 && okProbes < probes.length
        ? `Degraded · ${okProbes}/${probes.length} probes`
        : 'Degraded';
    } else {
      heroPill.className = 'pill pill-positive';
      const subnets = ts ? ts.subnet_count : 0;
      heroPill.textContent = `Healthy · Routing ${subnets} subnet${subnets === 1 ? '' : 's'}`;
    }

    const up = sys ? fmtUptime(sys.uptime_seconds) : { main: '—', tail: '' };
    const osParts = [
      dev.model || null,
      dev.android_version ? `Android ${dev.android_version}` : null,
      dev.kernel || null,
    ].filter(Boolean).join(' · ');

    const battSummary = batt
      ? `battery ${batt.capacity_pct}% (${batt.temp_c.toFixed(1)} °C)`
      : 'battery unavailable';
    const probeSummary = probes.length > 0
      ? `${okProbes}/${probes.length} targets reachable`
      : 'no probes configured';
    document.getElementById('hero-finding').textContent = `${osParts || 'Gateway'} — ${up.main} ${up.tail} uptime, ${battSummary}, ${probeSummary}.`;

    updateFreshness();
    document.getElementById('freshness-sub').textContent = ts && ts.version
      ? `tailscaled ${ts.version}`
      : 'Read-only live telemetry';

    // Vitals strip
    const kpiUp = document.getElementById('kpi-uptime');
    const kpiUpSub = document.getElementById('kpi-uptime-sub');
    if (sys) {
      kpiUp.innerHTML = `${esc(up.main)} <span class="vital-unit">${esc(up.tail)}</span>`;
      kpiUpSub.textContent = `Load ${sys.load1.toFixed(2)}, ${sys.load5.toFixed(2)}, ${sys.load15.toFixed(2)} (${dev.cpu_cores || '?'} cores)`;
    } else {
      kpiUp.textContent = '—';
      kpiUpSub.textContent = 'Unavailable';
    }

    const kpiBatt = document.getElementById('kpi-battery');
    const kpiBattSub = document.getElementById('kpi-battery-sub');
    const kpiTherm = document.getElementById('kpi-thermal');
    const kpiThermSub = document.getElementById('kpi-thermal-sub');
    if (batt) {
      const acca = batt.acca || {};
      const battWarn = acca.configured && ((acca.cooldown_temp_c > 0 && batt.temp_c >= acca.cooldown_temp_c) || (acca.pause_pct > 0 && batt.capacity_pct > acca.pause_pct + 2));
      kpiBatt.className = `vital-value num${battWarn ? ' is-warn' : ''}`;
      kpiBatt.innerHTML = `${batt.capacity_pct}% <span class="vital-unit">${esc(batt.status)}</span>`;
      const pauseStr = acca.configured ? `Band ${acca.resume_pct}–${acca.pause_pct}%` : 'ACCA not found';
      const curStr = `${batt.current_ma > 0 ? '+' : ''}${Math.round(batt.current_ma)} mA`;
      kpiBattSub.textContent = `${pauseStr} · ${curStr} · ${batt.voltage_v.toFixed(2)} V`;

      kpiTherm.className = `vital-value num${battWarn ? ' is-warn' : ''}`;
      kpiTherm.innerHTML = `${batt.temp_c.toFixed(1)} <span class="vital-unit">°C</span>`;
      const coolStr = acca.configured ? `Cooldown ${acca.cooldown_temp_c} °C` : 'No cooldown cfg';
      kpiThermSub.textContent = `Charger ${batt.charger_temp_c.toFixed(1)} °C · ${coolStr}`;
    } else {
      kpiBatt.className = 'vital-value num is-negative';
      kpiBatt.textContent = '—';
      kpiBattSub.textContent = 'Battery sysfs error';
      kpiTherm.className = 'vital-value num is-negative';
      kpiTherm.textContent = '—';
      kpiThermSub.textContent = 'Thermal sysfs error';
    }

    const kpiMesh = document.getElementById('kpi-mesh');
    const kpiMeshSub = document.getElementById('kpi-mesh-sub');
    if (ts) {
      kpiMesh.className = `vital-value num${ts.backend_state === 'Running' ? '' : ' is-negative'}`;
      kpiMesh.innerHTML = `${ts.peers_online} online <span class="vital-unit">/ ${ts.peers_total} peers</span>`;
      const exitStr = ts.exit_node_offered ? 'Exit node offered' : 'No exit node';
      kpiMeshSub.textContent = `${ts.backend_state} · ${exitStr}`;
    } else {
      kpiMesh.className = 'vital-value num is-negative';
      kpiMesh.textContent = '—';
      kpiMeshSub.textContent = 'LocalAPI error';
    }

    const kpiWifi = document.getElementById('kpi-wifi');
    const kpiWifiSub = document.getElementById('kpi-wifi-sub');
    const wifi = netStats.wifi || {};
    if (wifi.available) {
      kpiWifi.innerHTML = `${wifi.rssi_dbm} dBm <span class="vital-unit">${wifi.link_speed_mbps} Mbps</span>`;
      const band = wifi.freq_mhz >= 5000 ? '5 GHz' : wifi.freq_mhz > 0 ? '2.4 GHz' : 'Wi-Fi';
      kpiWifiSub.innerHTML = `${esc(band)} (${wifi.freq_mhz} MHz) · <span class="mono">${esc(wifi.ipv4 || '—')}</span>`;
    } else {
      kpiWifi.textContent = '—';
      kpiWifiSub.textContent = 'Wi-Fi metrics unavailable';
    }

    // Throughput header + footer
    const tsIf = netStats.tailscale0 || {};
    const wlanIf = netStats.wlan0 || {};
    document.getElementById('throughput-live').textContent = tsIf.present
      ? `RX ${fmtMbpsLabel(tsIf.rx_bps)} · TX ${fmtMbpsLabel(tsIf.tx_bps)}`
      : '—';
    const totalDrops = (tsIf.rx_drops || 0) + (tsIf.tx_drops || 0) + (wlanIf.rx_drops || 0) + (wlanIf.tx_drops || 0);
    const totalErrs = (tsIf.rx_errors || 0) + (tsIf.tx_errors || 0) + (wlanIf.rx_errors || 0) + (wlanIf.tx_errors || 0);
    document.getElementById('throughput-totals').innerHTML = `
      <span class="footer-pair"><span class="mono">tailscale0</span> RX ${esc(fmtBytes(tsIf.rx_bytes))} · TX ${esc(fmtBytes(tsIf.tx_bytes))}</span>
      <span class="footer-pair"><span class="mono">wlan0</span> RX ${esc(fmtBytes(wlanIf.rx_bytes))} · TX ${esc(fmtBytes(wlanIf.tx_bytes))}</span>
      <span class="footer-pair ${totalDrops + totalErrs === 0 ? 'footer-ok' : ''}">${totalDrops} drops / ${totalErrs} errors</span>
    `;

    // ACCA panel
    const accaPill = document.getElementById('acca-pill');
    if (batt) {
      const acca = batt.acca || {};
      const cooldownHit = acca.configured && acca.cooldown_temp_c > 0 && batt.temp_c >= acca.cooldown_temp_c;
      accaPill.className = `pill ${cooldownHit ? 'pill-warning' : 'pill-positive'}`;
      accaPill.textContent = cooldownHit
        ? `Cooldown · ${batt.temp_c.toFixed(1)} °C`
        : `${batt.charging_enabled ? 'Active' : 'Idle'} · ${batt.status}`;

      document.getElementById('env-charge-readout').textContent = acca.configured
        ? `${batt.capacity_pct}% (target ${acca.resume_pct}–${acca.pause_pct}%)`
        : `${batt.capacity_pct}%`;
      document.getElementById('env-temp-readout').textContent = acca.configured
        ? `${batt.temp_c.toFixed(1)} °C (max ${acca.max_temp_c} °C)`
        : `${batt.temp_c.toFixed(1)} °C`;

      document.getElementById('kv-switch').innerHTML = `${batt.charging_enabled ? 'Enabled' : 'Disabled'} (<span class="mono">charging_enabled=${batt.charging_enabled ? 1 : 0}</span>)`;
      document.getElementById('kv-draw').textContent = `${batt.current_ma > 0 ? '+' : ''}${Math.round(batt.current_ma)} mA at ${batt.voltage_v.toFixed(2)} V (${batt.power_w.toFixed(2)} W)`;
      document.getElementById('kv-cap').textContent = batt.charge_design_mah > 0
        ? `${batt.charge_full_mah.toLocaleString()} / ${batt.charge_design_mah.toLocaleString()} mAh (${batt.health_pct.toFixed(1)}% health)`
        : '—';
      document.getElementById('kv-sensors').textContent = `Batt ${batt.temp_c.toFixed(1)} °C · Charger ${batt.charger_temp_c.toFixed(1)} °C · Port ${batt.port_temp_c.toFixed(1)} °C`;
    } else {
      accaPill.className = 'pill pill-negative';
      accaPill.textContent = 'Unavailable';
    }

    // Routes & Probes
    const routeStrip = document.getElementById('route-strip');
    if (ts && Array.isArray(ts.routes) && ts.routes.length > 0) {
      routeStrip.innerHTML = ts.routes.map((r) => `
        <div class="route-item">
          <span class="mono route-cidr">${esc(r.cidr)}</span>
          <span class="route-meta">${esc(r.status)}</span>
        </div>
      `).join('');
    } else {
      routeStrip.innerHTML = '<div class="route-item"><span class="route-meta">No advertised routes</span></div>';
    }

    const probesPill = document.getElementById('probes-pill');
    if (probes.length === 0) {
      probesPill.className = 'pill pill-neutral';
      probesPill.textContent = 'No probes configured';
      document.getElementById('probes-tbody').innerHTML = '<tr><td colspan="4" class="cell-sub">Add probes in config.json</td></tr>';
    } else {
      probesPill.className = `pill ${okProbes === probes.length ? 'pill-positive' : 'pill-negative'}`;
      probesPill.textContent = `${okProbes} / ${probes.length} reachable`;
      document.getElementById('probes-tbody').innerHTML = probes.map((p) => `
        <tr>
          <td class="cell-primary">${esc(p.name)}</td>
          <td><span class="mono">${esc(p.endpoint)}</span></td>
          <td class="num"><span class="pill ${p.ok ? 'pill-positive' : 'pill-negative'}">${esc(p.status_text || 'Error')}</span></td>
          <td class="num">${p.latency_ms !== null && p.latency_ms !== undefined ? `${p.latency_ms} ms` : '—'}</td>
        </tr>
      `).join('');
    }

    // Tailnet Peers
    const peersBody = document.getElementById('peers-tbody');
    if (ts) {
      const offline = Math.max(0, ts.peers_total - ts.peers_online);
      document.getElementById('peers-summary').textContent = `${ts.peers_online} online · ${offline} offline`;
      document.getElementById('peers-node-ip').textContent = ts.ipv4 || '—';
      document.getElementById('peers-tailnet').textContent = ts.tailnet_name || '—';

      const peers = Array.isArray(ts.peers) ? ts.peers : [];
      peersBody.innerHTML = peers.map((peer) => {
        const pillCls = peer.active ? 'pill-positive' : 'pill-neutral';
        const hasTraffic = peer.tx_bytes > 0 || peer.rx_bytes > 0;
        const traffic = hasTraffic ? `${fmtBytes(peer.tx_bytes)} / ${fmtBytes(peer.rx_bytes)}` : '—';
        return `
          <tr>
            <td><span class="cell-primary">${esc(peer.host_name)}</span><span class="cell-sub">${esc(peer.os)}</span></td>
            <td><span class="mono">${esc(peer.ipv4 || '—')}</span></td>
            <td><span class="pill ${pillCls}">${esc(peer.path)}</span></td>
            <td class="num">${esc(traffic)}</td>
          </tr>
        `;
      }).join('');
    } else {
      document.getElementById('peers-summary').textContent = 'Unavailable';
      peersBody.innerHTML = '';
    }

    // History summary
    const hist = Array.isArray(data.history) ? data.history : [];
    if (hist.length > 0) {
      const charges = hist.map((s) => s.battery_pct);
      const temps = hist.map((s) => s.battery_temp_c);
      document.getElementById('history-summary').textContent = `Range ${Math.min(...charges)}–${Math.max(...charges)}% · Peak ${Math.max(...temps).toFixed(1)} °C`;
      const acca = (batt && batt.acca) || {};
      const bandText = acca.configured ? `Target hold ${acca.resume_pct}%–${acca.pause_pct}%` : 'Live ring buffer';
      document.getElementById('history-footer').innerHTML = `
        <span>${hist.length} sample${hist.length === 1 ? '' : 's'} in ${esc(appState.range)} window</span>
        <span>${esc(bandText)}</span>
        <span>${hist.length < 2 ? 'Next point every 30s' : `Window ${fmtClockFromUnix(hist[0].ts)}–${fmtClockFromUnix(hist[hist.length - 1].ts)}`}</span>
      `;
    } else {
      document.getElementById('history-summary').textContent = 'Waiting for samples';
      document.getElementById('history-footer').innerHTML = '<span>Ring buffer starts empty on daemon boot</span>';
    }

    // System resources & daemons
    document.getElementById('sys-kernel-meta').textContent = dev.kernel || 'Linux';
    if (sys) {
      const memPct = Math.min(100, Math.max(0, sys.mem_used_pct || 0));
      document.getElementById('res-mem-val').textContent = `${fmtBytes(sys.mem_used_bytes)} / ${fmtBytes(sys.mem_total_bytes)} (${memPct.toFixed(1)}%)`;
      document.getElementById('res-mem-track').setAttribute('aria-valuenow', String(memPct));
      document.getElementById('res-mem-fill').style.width = `${memPct}%`;

      const cores = dev.cpu_cores || 8;
      const cpuPct = Math.min(100, Math.max(0, (sys.load1 / cores) * 100));
      document.getElementById('res-cpu-name').textContent = `CPU load (${cores} cores)`;
      document.getElementById('res-cpu-val').textContent = `${cpuPct.toFixed(1)}% (load ${sys.load1.toFixed(2)})`;
      document.getElementById('res-cpu-track').setAttribute('aria-valuenow', cpuPct.toFixed(1));
      document.getElementById('res-cpu-fill').style.width = `${cpuPct}%`;

      const diskPct = Math.min(100, Math.max(0, sys.storage_used_pct || 0));
      document.getElementById('res-disk-val').textContent = `${fmtStorageGB(sys.storage_used_bytes)} / ${fmtStorageGB(sys.storage_total_bytes)} (${diskPct.toFixed(1)}%)`;
      document.getElementById('res-disk-track').setAttribute('aria-valuenow', String(diskPct));
      document.getElementById('res-disk-fill').style.width = `${diskPct}%`;
    }

    const daemons = Array.isArray(data.daemons) ? data.daemons : [];
    document.getElementById('daemon-list').innerHTML = daemons.map((d) => {
      let cls = 'pill-positive';
      let label = 'Running';
      if (!d.running) {
        cls = 'pill-negative';
        label = 'Stopped';
      } else if (d.warn) {
        cls = 'pill-warning';
        label = 'Exposed';
      }
      return `
        <div class="daemon-row">
          <div class="daemon-info">
            <span class="mono daemon-name">${esc(d.name)}</span>
            <span class="daemon-detail">${esc(d.detail)}</span>
          </div>
          <span class="pill ${cls}">${label}</span>
        </div>
      `;
    }).join('');

    renderCharts(data);
    renderWatchdog(data.watchdog);
  }

  function renderWatchdog(wd) {
    const pill = document.getElementById('wd-status-pill');
    const meta = document.getElementById('wd-meta');
    const modeEl = document.getElementById('wd-mode');
    const usbEl = document.getElementById('wd-usb');
    const rebootsEl = document.getElementById('wd-reboots');
    const incEl = document.getElementById('wd-incidents');
    const logsEl = document.getElementById('wd-log-list');
    if (!pill || !wd) return;

    if (!wd.installed) {
      pill.className = 'pill pill-neutral';
      pill.textContent = 'Not installed';
      meta.textContent = '—';
      return;
    }

    const state = wd.state || 'UNKNOWN';
    let pillCls = 'pill-neutral';
    if (!wd.running || wd.heartbeat_stale) {
      pillCls = 'pill-negative';
    } else if (state === 'HEALTHY') {
      pillCls = 'pill-positive';
    } else if (state === 'BOOT_GRACE' || state === 'ISP_OUTAGE') {
      pillCls = 'pill-warning';
    } else {
      pillCls = 'pill-negative';
    }
    pill.className = `pill ${pillCls}`;
    pill.textContent = wd.running ? state : `${state} (Stopped)`;

    const hbText = wd.heartbeat_age_sec !== undefined && wd.heartbeat_age_sec !== null
      ? `heartbeat ${wd.heartbeat_age_sec}s ago${wd.heartbeat_stale ? ' (stale)' : ''}`
      : 'no heartbeat';
    const pidText = wd.watchdog_pid ? `PID ${wd.watchdog_pid}` : 'no PID';
    meta.textContent = `${pidText} · ${hbText}`;

    modeEl.textContent = wd.disabled ? 'Log-only (disable file)' : 'Armed (auto-heal)';
    if (wd.usb_present === true) {
      usbEl.textContent = 'USB present (mains OK)';
    } else if (wd.usb_present === false) {
      usbEl.textContent = 'On battery (mains outage)';
    } else {
      usbEl.textContent = '—';
    }
    rebootsEl.textContent = `${wd.reboots_24h ?? 0} / ${wd.max_reboots_24h ?? 3}`;
    incEl.textContent = wd.last_incident
      ? `${wd.incident_count ?? 0} · last ${wd.last_incident}`
      : `${wd.incident_count ?? 0}`;

    const logs = Array.isArray(wd.recent_logs) ? wd.recent_logs : [];
    logsEl.textContent = logs.length ? logs.join('\n') : 'No watchdog log entries yet.';
  }

  function renderCharts(data) {
    if (!data) return;

    const accent = cssVar('--accent', '#2dd4bf');
    const muted = cssVar('--chart-muted', '#707784');
    const warm = cssVar('--chart-warm', '#d4a756');
    const warnColor = cssVar('--warning', '#f5a524');

    const hist = Array.isArray(data.history) ? data.history : [];
    const labels = hist.map((s) => fmtClockFromUnix(s.ts));

    // Combined interface throughput (RX + TX Mbps) over time
    const tsMbps = hist.map((s) => bpsToMbps((s.rx_bps || 0) + (s.tx_bps || 0)));
    const wlanMbps = hist.map((s) => bpsToMbps((s.wlan_rx_bps || 0) + (s.wlan_tx_bps || 0)));

    let peakIdx = -1;
    let peakVal = 0;
    tsMbps.forEach((v, i) => {
      if (v > peakVal) {
        peakVal = v;
        peakIdx = i;
      }
    });

    drawMultiLineChart(document.getElementById('chart-throughput'), {
      labels,
      series: [
        { name: 'tailscale0', values: tsMbps, color: accent, unit: ' Mbps' },
        { name: 'wlan0', values: wlanMbps, color: muted, unit: ' Mbps' },
      ],
      formatY: (v) => `${v}M`,
      ariaLabel: `Interface throughput over last ${appState.range}`,
      emptyMessage: `Collecting throughput history (${hist.length}/2 samples, 30s interval)…`,
      annotation: peakIdx >= 0 && peakVal > 0 ? {
        index: peakIdx,
        value: peakVal,
        label: `Peak ${peakVal} Mbps`,
        color: accent,
      } : null,
    });

    const batt = data.battery;
    if (batt) {
      const acca = batt.acca || {};
      const resume = acca.configured ? acca.resume_pct : 70;
      const pause = acca.configured ? acca.pause_pct : 75;
      const cooldown = acca.configured ? acca.cooldown_temp_c : 40;
      const maxT = acca.configured ? acca.max_temp_c : 60;
      const isChargeWarn = acca.configured && batt.capacity_pct > pause + 2;
      const isTempWarn = acca.configured && batt.temp_c >= cooldown;

      const chargeGaugeEl = document.getElementById('gauge-charge');
      const narrowGauge = (chargeGaugeEl.clientWidth || 360) < 340;
      drawGauge(chargeGaugeEl, {
        min: 0,
        max: 100,
        value: batt.capacity_pct,
        band: acca.configured ? [resume, pause] : null,
        bandColor: accent,
        fillColor: isChargeWarn ? warnColor : accent,
        ariaLabel: `Battery charge level ${batt.capacity_pct} percent`,
        tickMarks: acca.configured
          ? [{ val: 0 }, { val: resume, color: accent }, { val: pause, color: accent }, { val: 100 }]
          : [{ val: 0 }, { val: 50 }, { val: 100 }],
        ticks: acca.configured
          ? (narrowGauge
              ? [
                  { val: 0, label: '0%', anchor: 'start' },
                  { val: (resume + pause) / 2, label: `${resume}–${pause}%`, anchor: 'end', color: accent },
                  { val: 100, label: '100%', anchor: 'end' },
                ]
              : [
                  { val: 0, label: '0%', anchor: 'start' },
                  { val: resume, label: `${resume}% resume`, anchor: 'end', color: accent },
                  { val: pause, label: `${pause}% pause`, anchor: 'start', color: accent },
                  { val: 100, label: '100%', anchor: 'end' },
                ])
          : [
              { val: 0, label: '0%', anchor: 'start' },
              { val: 50, label: '50%', anchor: 'middle' },
              { val: 100, label: '100%', anchor: 'end' },
            ],
      });

      drawGauge(document.getElementById('gauge-thermal'), {
        min: 20,
        max: Math.max(65, maxT + 5),
        value: batt.temp_c,
        fillColor: isTempWarn ? warnColor : cssVar('--positive', '#3fc07a'),
        ariaLabel: `Battery temperature ${batt.temp_c} degrees Celsius`,
        ticks: [
          { val: 20, label: '20 °C', anchor: 'start' },
          { val: cooldown, label: `${cooldown} °C cooldown`, anchor: 'middle', color: warnColor },
          { val: maxT, label: `${maxT} °C cutoff`, anchor: 'end', color: cssVar('--negative', '#f06575') },
        ],
      });
    } else {
      document.getElementById('gauge-charge').innerHTML = '';
      document.getElementById('gauge-thermal').innerHTML = '';
    }

    const chargeSeries = hist.map((s) => s.battery_pct);
    const tempSeries = hist.map((s) => +Number(s.battery_temp_c).toFixed(1));
    const acca = (batt && batt.acca) || {};
    const resume = acca.configured ? acca.resume_pct : 70;
    const pause = acca.configured ? acca.pause_pct : 75;
    const cooldown = acca.configured ? acca.cooldown_temp_c : 40;

    drawMultiLineChart(document.getElementById('chart-acca-history'), {
      labels,
      fixedTicks: [20, 40, 60, 80, 100],
      band: acca.configured ? { lo: resume, hi: pause, color: accent } : null,
      refLines: acca.configured
        ? [
            { value: pause, label: `${pause}% pause`, color: accent },
            { value: cooldown, label: `${cooldown} °C cooldown`, color: warnColor },
          ]
        : [],
      series: [
        { name: 'Charge', values: chargeSeries, color: accent, unit: '%' },
        { name: 'Temp', values: tempSeries, color: warm, unit: ' °C' },
      ],
      ariaLabel: `Battery charge and temperature history over ${appState.range}`,
      emptyMessage: `Collecting charge & thermal history (${hist.length}/2 samples, 30s interval)…`,
    });
  }

  function updateFreshness() {
    if (!appState.lastFetchedAt || appState.lastError) return;
    const ageSec = Math.max(0, Math.floor((Date.now() - appState.lastFetchedAt) / 1000));
    document.getElementById('freshness-line').textContent = `Updated ${ageSec}s ago · 5s poll · Read-only`;
  }

  async function fetchStats() {
    if (appState.inFlight) return;
    appState.inFlight = true;
    try {
      const resp = await fetch(`/api/stats?range=${encodeURIComponent(appState.range)}`, {
        cache: 'no-store',
      });
      if (!resp.ok) {
        throw new Error(`HTTP ${resp.status} ${resp.statusText}`);
      }
      const data = await resp.json();
      if (!data || typeof data !== 'object' || !data.generated_at) {
        throw new Error('Malformed JSON payload from /api/stats');
      }
      appState.lastData = data;
      appState.lastFetchedAt = Date.now();
      appState.lastError = null;
      renderLive(data);
    } catch (err) {
      appState.lastError = err && err.message ? err.message : String(err);
      renderErrorState(`Unable to fetch /api/stats: ${appState.lastError}`);
    } finally {
      appState.inFlight = false;
    }
  }

  document.addEventListener('DOMContentLoaded', () => {
    readQueryParams();
    document.documentElement.dataset.theme = appState.theme;
    document.getElementById('theme-label').textContent = appState.theme === 'dark' ? 'Light' : 'Dark';

    document.getElementById('range-switch').addEventListener('click', (e) => {
      const btn = e.target.closest('[data-range]');
      if (!btn) return;
      appState.range = btn.dataset.range;
      document.querySelectorAll('#range-switch .seg-btn').forEach((b) => {
        b.classList.toggle('is-active', b.dataset.range === appState.range);
      });
      fetchStats();
    });

    document.getElementById('theme-toggle').addEventListener('click', () => {
      appState.theme = appState.theme === 'dark' ? 'light' : 'dark';
      document.documentElement.dataset.theme = appState.theme;
      document.getElementById('theme-label').textContent = appState.theme === 'dark' ? 'Light' : 'Dark';
      if (appState.lastData && !appState.lastError) {
        renderCharts(appState.lastData);
      }
    });

    document.getElementById('retry-btn').addEventListener('click', () => {
      fetchStats();
    });

    initLogViewer();
    initInlinePhoneLogs();

    const ro = new ResizeObserver(() => {
      if (appState.lastData && !appState.lastError) {
        renderCharts(appState.lastData);
      }
    });
    ro.observe(document.querySelector('.canvas'));

    fetchStats();
    setInterval(fetchStats, POLL_MS);
    setInterval(updateFreshness, 1000);
  });

  function initLogViewer() {
    const modal = document.getElementById('log-modal');
    if (!modal) return;
    const openTopBtn = document.getElementById('open-logs-btn');
    const openWdBtn = document.getElementById('wd-open-logs-btn');
    const closeBtn = document.getElementById('log-close-btn');
    const liveBtn = document.getElementById('log-live-btn');
    const copyBtn = document.getElementById('log-copy-btn');
    const dlBtn = document.getElementById('log-download-btn');
    const tabsEl = document.getElementById('log-source-tabs');
    const linesSel = document.getElementById('log-lines-select');
    const filterInput = document.getElementById('log-filter-input');
    const metaEl = document.getElementById('log-modal-meta');
    const contentEl = document.getElementById('log-modal-content');

    const logState = {
      open: false,
      source: 'watchdog',
      lines: 200,
      live: true,
      rawContent: '',
      timer: null,
      abortCtrl: null,
    };

    function updateDownloadHref() {
      dlBtn.href = `/api/logs?source=${encodeURIComponent(logState.source)}&lines=${logState.lines}&download=1`;
    }

    function applyFilterAndRender() {
      const q = (filterInput.value || '').trim().toLowerCase();
      const raw = logState.rawContent || '';
      const wasNearBottom = (contentEl.scrollHeight - contentEl.scrollTop - contentEl.clientHeight) < 40;
      if (!q) {
        contentEl.textContent = raw || 'Log is empty.';
      } else {
        const filtered = raw.split('\n').filter((line) => line.toLowerCase().includes(q));
        contentEl.textContent = filtered.length ? filtered.join('\n') : `No lines matching "${filterInput.value}".`;
      }
      if (wasNearBottom) {
        contentEl.scrollTop = contentEl.scrollHeight;
      }
    }

    async function fetchLogs() {
      if (!logState.open) return;
      if (logState.abortCtrl) {
        logState.abortCtrl.abort();
      }
      logState.abortCtrl = new AbortController();
      updateDownloadHref();
      try {
        const url = `/api/logs?source=${encodeURIComponent(logState.source)}&lines=${logState.lines}`;
        const resp = await fetch(url, { cache: 'no-store', signal: logState.abortCtrl.signal });
        if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
        const data = await resp.json();
        if (!data.available) {
          logState.rawContent = '';
          metaEl.textContent = `${data.label} · unavailable`;
          contentEl.textContent = 'Log file not present on device.';
          return;
        }
        logState.rawContent = data.content || '';
        const trunc = data.truncated ? ' · truncated' : '';
        metaEl.textContent = `${data.label} · ${data.line_count} lines · ${fmtBytes(data.size_bytes)}${trunc}`;
        applyFilterAndRender();
      } catch (err) {
        if (err && err.name === 'AbortError') return;
        metaEl.textContent = `Error loading ${logState.source}: ${err && err.message ? err.message : err}`;
      }
    }

    function resetTimer() {
      if (logState.timer) {
        clearInterval(logState.timer);
        logState.timer = null;
      }
      if (logState.open && logState.live) {
        logState.timer = setInterval(fetchLogs, 3000);
      }
    }

    function openModal(initialSource) {
      if (initialSource) {
        logState.source = initialSource;
        tabsEl.querySelectorAll('[data-source]').forEach((b) => {
          b.classList.toggle('is-active', b.dataset.source === logState.source);
        });
      }
      logState.open = true;
      modal.hidden = false;
      contentEl.scrollTop = contentEl.scrollHeight;
      fetchLogs();
      resetTimer();
    }

    function closeModal() {
      logState.open = false;
      modal.hidden = true;
      if (logState.timer) {
        clearInterval(logState.timer);
        logState.timer = null;
      }
      if (logState.abortCtrl) {
        logState.abortCtrl.abort();
        logState.abortCtrl = null;
      }
    }

    if (openTopBtn) openTopBtn.addEventListener('click', () => openModal());
    if (openWdBtn) openWdBtn.addEventListener('click', () => openModal('watchdog'));
    closeBtn.addEventListener('click', closeModal);
    modal.addEventListener('click', (e) => {
      if (e.target === modal) closeModal();
    });
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && logState.open) closeModal();
    });

    tabsEl.addEventListener('click', (e) => {
      const btn = e.target.closest('[data-source]');
      if (!btn) return;
      logState.source = btn.dataset.source;
      tabsEl.querySelectorAll('[data-source]').forEach((b) => {
        b.classList.toggle('is-active', b.dataset.source === logState.source);
      });
      contentEl.textContent = 'Loading…';
      fetchLogs();
    });

    linesSel.addEventListener('change', () => {
      logState.lines = Number(linesSel.value) || 200;
      fetchLogs();
    });

    filterInput.addEventListener('input', applyFilterAndRender);

    liveBtn.addEventListener('click', () => {
      logState.live = !logState.live;
      liveBtn.setAttribute('aria-pressed', String(logState.live));
      liveBtn.textContent = logState.live ? 'Live (3s): On' : 'Live (3s): Paused';
      if (logState.live) fetchLogs();
      resetTimer();
    });

    copyBtn.addEventListener('click', () => copyTextToClipboard(contentEl.textContent || '', copyBtn));
  }

  async function copyTextToClipboard(text, btn) {
    try {
      if (navigator.clipboard && window.isSecureContext) {
        await navigator.clipboard.writeText(text);
      } else {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        document.execCommand('copy');
        document.body.removeChild(ta);
      }
      btn.textContent = 'Copied!';
    } catch (_) {
      btn.textContent = 'Copy failed';
    }
    setTimeout(() => {
      btn.textContent = 'Copy';
    }, 1500);
  }

  function initInlinePhoneLogs() {
    const tabsEl = document.getElementById('inline-log-tabs');
    const linesSel = document.getElementById('inline-log-lines');
    const filterInput = document.getElementById('inline-log-filter');
    const metaEl = document.getElementById('inline-log-meta');
    const contentEl = document.getElementById('inline-log-content');
    const refreshBtn = document.getElementById('inline-log-refresh-btn');
    const liveBtn = document.getElementById('inline-log-live-btn');
    const copyBtn = document.getElementById('inline-log-copy-btn');
    const dlBtn = document.getElementById('inline-log-download-btn');
    if (!tabsEl || !contentEl) return;

    const st = {
      source: 'logcat',
      lines: 200,
      live: false,
      rawContent: '',
      timer: null,
      abortCtrl: null,
    };

    function applyFilter() {
      const q = (filterInput.value || '').trim().toLowerCase();
      const raw = st.rawContent || '';
      const wasNearBottom = (contentEl.scrollHeight - contentEl.scrollTop - contentEl.clientHeight) < 40;
      if (!q) {
        contentEl.textContent = raw || 'Log is empty.';
      } else {
        const filtered = raw.split('\n').filter((line) => line.toLowerCase().includes(q));
        contentEl.textContent = filtered.length ? filtered.join('\n') : `No lines matching "${filterInput.value}".`;
      }
      if (wasNearBottom) {
        contentEl.scrollTop = contentEl.scrollHeight;
      }
    }

    async function fetchInlineLogs() {
      if (st.abortCtrl) st.abortCtrl.abort();
      st.abortCtrl = new AbortController();
      dlBtn.href = `/api/logs?source=${encodeURIComponent(st.source)}&lines=${st.lines}&download=1`;
      try {
        const url = `/api/logs?source=${encodeURIComponent(st.source)}&lines=${st.lines}`;
        const resp = await fetch(url, { cache: 'no-store', signal: st.abortCtrl.signal });
        if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
        const data = await resp.json();
        if (!data.available) {
          st.rawContent = '';
          metaEl.textContent = `${data.label} · unavailable`;
          contentEl.textContent = 'Log source not present on device.';
          return;
        }
        st.rawContent = data.content || '';
        const trunc = data.truncated ? ' · truncated' : '';
        metaEl.textContent = `${data.label} · ${data.line_count} lines · ${fmtBytes(data.size_bytes)}${trunc}`;
        applyFilter();
      } catch (err) {
        if (err && err.name === 'AbortError') return;
        metaEl.textContent = `Error loading ${st.source}: ${err && err.message ? err.message : err}`;
      }
    }

    tabsEl.addEventListener('click', (e) => {
      const btn = e.target.closest('[data-source]');
      if (!btn) return;
      st.source = btn.dataset.source;
      tabsEl.querySelectorAll('[data-source]').forEach((b) => {
        b.classList.toggle('is-active', b.dataset.source === st.source);
      });
      contentEl.textContent = 'Loading…';
      fetchInlineLogs();
    });

    linesSel.addEventListener('change', () => {
      st.lines = Number(linesSel.value) || 200;
      fetchInlineLogs();
    });
    filterInput.addEventListener('input', applyFilter);
    refreshBtn.addEventListener('click', fetchInlineLogs);
    copyBtn.addEventListener('click', () => copyTextToClipboard(contentEl.textContent || '', copyBtn));

    liveBtn.addEventListener('click', () => {
      st.live = !st.live;
      liveBtn.setAttribute('aria-pressed', String(st.live));
      liveBtn.textContent = st.live ? 'Live (5s): On' : 'Live (5s): Off';
      if (st.timer) {
        clearInterval(st.timer);
        st.timer = null;
      }
      if (st.live) {
        fetchInlineLogs();
        st.timer = setInterval(fetchInlineLogs, 5000);
      }
    });

    fetchInlineLogs();
  }
})();
