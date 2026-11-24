(() => {
  'use strict';

  const NS = 'http://www.w3.org/2000/svg';

  const MOCK_PROBES_HEALTHY = [
    { name: 'Portal index', endpoint: '172.16.50.4:80', code: '200 OK', ok: true, latencyMs: 11 },
    { name: 'Movies archive', endpoint: '172.16.50.7:80', code: '200 OK', ok: true, latencyMs: 13 },
    { name: 'Games & software', endpoint: '172.16.50.8:80', code: '200 OK', ok: true, latencyMs: 12 },
    { name: 'TV & animation', endpoint: '172.16.50.10:80', code: '200 OK', ok: true, latencyMs: 15 },
    { name: 'Web series', endpoint: '172.16.50.12:80', code: '200 OK', ok: true, latencyMs: 14 },
    { name: 'HD & regional', endpoint: '172.16.50.14:80', code: '200 OK', ok: true, latencyMs: 12 },
  ];

  const MOCK_PROBES_DEGRADED = [
    { name: 'Portal index', endpoint: '172.16.50.4:80', code: '200 OK', ok: true, latencyMs: 18 },
    { name: 'Movies archive', endpoint: '172.16.50.7:80', code: '200 OK', ok: true, latencyMs: 21 },
    { name: 'Games & software', endpoint: '172.16.50.8:80', code: '200 OK', ok: true, latencyMs: 19 },
    { name: 'TV & animation', endpoint: '172.16.50.10:80', code: '504 Timeout', ok: false, latencyMs: null },
    { name: 'Web series', endpoint: '172.16.50.12:80', code: '200 OK', ok: true, latencyMs: 24 },
    { name: 'HD & regional', endpoint: '172.16.50.14:80', code: '504 Timeout', ok: false, latencyMs: null },
  ];

  const PEERS = [
    { host: 'omarchy', os: 'linux', ip: '100.123.223.22', state: 'active', path: 'Active · DERP sin', tx: '2.00 MiB', rx: '2.21 MiB' },
    { host: 'truenas', os: 'linux · exit', ip: '100.103.210.110', state: 'idle', path: 'Idle · Direct LAN', tx: '30.3 KiB', rx: '58.5 KiB' },
    { host: 'moto-x50-ultra', os: 'android', ip: '100.105.106.13', state: 'offline', path: 'Offline · 5d ago', tx: null, rx: null },
    { host: 'desktop-to0j9jn', os: 'windows', ip: '100.84.166.67', state: 'offline', path: 'Offline · 10d ago', tx: null, rx: null },
    { host: 'redmi-turbo-4-pro', os: 'android', ip: '100.105.66.74', state: 'offline', path: 'Offline · 12d ago', tx: null, rx: null },
    { host: 'pad-pro-2022-1', os: 'android', ip: '100.79.46.26', state: 'offline', path: 'Offline · 13d ago', tx: null, rx: null },
  ];

  const fmtClock = (totalMins) => {
    const hh = String(Math.floor(totalMins / 60)).padStart(2, '0'); // taste-skill-ignore: clock HH:MM
    const mm = String(totalMins % 60).padStart(2, '0'); // taste-skill-ignore: clock HH:MM
    return `${hh}:${mm}`;
  };

  function buildThroughputSeries(range) {
    const counts = { '1h': 13, '6h': 19, '24h': 25 };
    const stepMins = { '1h': 5, '6h': 20, '24h': 60 };
    const n = counts[range];
    const step = stepMins[range];
    const nowMins = 15 * 60 + 50;

    const labels = [];
    const tsMbps = [];
    const wlanMbps = [];

    for (let i = 0; i < n; i++) {
      const m = (nowMins - (n - 1 - i) * step + 1440) % 1440;
      labels.push(fmtClock(m));

      const wave = Math.sin(i * 0.65) * 4.2 + Math.cos(i * 1.1) * 2.1;
      let ts = Math.max(1.4, +(8.5 + wave).toFixed(1));
      if (i === Math.floor(n * 0.65)) ts = 34.8;
      if (i === Math.floor(n * 0.65) + 1) ts = 28.4;
      if (i === n - 1) ts = 18.4;

      const wlan = +(ts * 1.18 + 2.4).toFixed(1);
      tsMbps.push(ts);
      wlanMbps.push(wlan);
    }

    return {
      labels,
      tsMbps,
      wlanMbps,
      peakIdx: Math.floor(n * 0.65),
      peakLabel: 'Stream burst 34.8 Mbps',
    };
  }

  function buildAccaSeries(range, state) {
    const counts = { '1h': 13, '6h': 19, '24h': 25 };
    const stepMins = { '1h': 5, '6h': 20, '24h': 60 };
    const n = counts[range];
    const step = stepMins[range];
    const nowMins = 15 * 60 + 50;

    const labels = [];
    const charge = [];
    const temp = [];

    const cycle = [74, 73, 72, 71, 70, 72, 75, 74, 73, 72, 71, 70, 73, 75, 74, 73, 72, 71, 70, 72, 75, 74, 73, 72, 74];
    for (let i = 0; i < n; i++) {
      const m = (nowMins - (n - 1 - i) * step + 1440) % 1440;
      labels.push(fmtClock(m));

      const c = cycle[(cycle.length - n + i + cycle.length) % cycle.length];
      let t = 29.8 + (c >= 74 ? 2.6 : c === 73 ? 1.4 : 0.4);
      if (i === n - 1) {
        t = state === 'warn' ? 42.8 : 30.5;
      } else if (state === 'warn' && i >= n - 4) {
        t = 36.2 + (i - (n - 4)) * 2.1;
      }
      charge.push(state === 'warn' && i === n - 1 ? 78 : c);
      temp.push(+t.toFixed(1));
    }

    const pulseIdx = charge.findIndex((v, i) => i > 0 && v > charge[i - 1] && i < n - 2);
    return { labels, charge, temp, pulseIdx: pulseIdx > 0 ? pulseIdx : Math.floor(n / 3) };
  }

  const activePeersCount = PEERS.filter((p) => p.state === 'active' || p.state === 'idle').length;
  const offlinePeersCount = PEERS.filter((p) => p.state === 'offline').length;
  console.assert(activePeersCount === 2, 'Active/idle peers count mismatch');
  console.assert(activePeersCount + offlinePeersCount === PEERS.length, 'Peers total mismatch');
  console.assert(MOCK_PROBES_HEALTHY.filter((p) => p.ok).length === 6, 'Healthy probe count mismatch');
  console.assert(MOCK_PROBES_DEGRADED.filter((p) => p.ok).length === 4, 'Degraded probe count mismatch');

  const appState = {
    theme: 'dark',
    state: 'healthy',
    range: '24h',
  };

  function readQueryParams() {
    const params = new URLSearchParams(window.location.search);
    const t = params.get('theme');
    const s = params.get('state');
    const r = params.get('range');
    if (t === 'light' || t === 'dark') appState.theme = t;
    if (s === 'healthy' || s === 'warn' || s === 'degraded') appState.state = s;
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

  function drawMultiLineChart(container, config) {
    container.innerHTML = '';
    const w = Math.max(container.clientWidth || 560, 280);
    // Stretch vertically to match sibling card height cleanly on desktop (eliminates dead band)
    const measuredH = container.getBoundingClientRect().height;
    const h = Math.max(210, Math.min(280, measuredH > 200 ? Math.round(measuredH) : 210));
    const padL = 40;
    const padR = 14;
    const padT = config.annotation ? 26 : 12;
    const padB = 24;
    const plotW = w - padL - padR;
    const plotH = h - padT - padB;

    const allVals = config.series.flatMap((s) => s.values);
    const maxRaw = Math.max(...allVals);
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

    if (opts.band) {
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

    // Draw tick marks separately from non-overlapping labels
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

  function renderTables(probes) {
    const probesBody = document.getElementById('probes-tbody');
    probesBody.innerHTML = probes.map((p) => `
      <tr>
        <td class="cell-primary">${p.name}</td>
        <td><span class="mono">${p.endpoint}</span></td>
        <td class="num"><span class="pill ${p.ok ? 'pill-positive' : 'pill-negative'}">${p.code}</span></td>
        <td class="num">${p.latencyMs !== null ? `${p.latencyMs} ms` : '—'}</td>
      </tr>
    `).join('');

    const peersBody = document.getElementById('peers-tbody');
    peersBody.innerHTML = PEERS.map((peer) => {
      const pillCls = peer.state === 'active' ? 'pill-positive' : 'pill-neutral';
      const traffic = peer.tx ? `${peer.tx} / ${peer.rx}` : '—';
      return `
        <tr>
          <td><span class="cell-primary">${peer.host}</span><span class="cell-sub">${peer.os}</span></td>
          <td><span class="mono">${peer.ip}</span></td>
          <td><span class="pill ${pillCls}">${peer.path}</span></td>
          <td class="num">${traffic}</td>
        </tr>
      `;
    }).join('');
  }

  function renderAll() {
    document.documentElement.dataset.theme = appState.theme;
    document.getElementById('theme-label').textContent = appState.theme === 'dark' ? 'Light' : 'Dark';

    const isWarn = appState.state === 'warn';
    const isDegraded = appState.state === 'degraded';
    const probes = isDegraded ? MOCK_PROBES_DEGRADED : MOCK_PROBES_HEALTHY;
    const okCount = probes.filter((p) => p.ok).length;

    const heroPill = document.getElementById('hero-status-pill');
    const heroFinding = document.getElementById('hero-finding');
    const kpiBatt = document.getElementById('kpi-battery');
    const kpiBattSub = document.getElementById('kpi-battery-sub');
    const kpiTherm = document.getElementById('kpi-thermal');
    const kpiThermSub = document.getElementById('kpi-thermal-sub');
    const accaPill = document.getElementById('acca-pill');
    const probesPill = document.getElementById('probes-pill');

    if (isWarn) {
      heroPill.className = 'pill pill-warning';
      heroPill.textContent = 'Thermal warning · 42.8 °C';
      heroFinding.textContent = 'ONEPLUS A6013 (crDroid 10 · Android 14). Battery temperature 42.8 °C exceeds 40 °C cooldown threshold; charge at 78% above 75% ACCA pause limit.';
      kpiBatt.className = 'vital-value num is-warn';
      kpiBatt.innerHTML = '78% <span class="vital-unit">Paused</span>';
      kpiBattSub.textContent = 'Above 75% pause · 0 mA · 4.02 V';
      kpiTherm.className = 'vital-value num is-warn';
      kpiTherm.innerHTML = '42.8 <span class="vital-unit">°C</span>';
      kpiThermSub.textContent = 'Charger 44.5 °C · Cooldown triggered';
      accaPill.className = 'pill pill-warning';
      accaPill.textContent = 'Cooldown active · 42.8 °C';
      document.getElementById('env-charge-readout').textContent = '78% (exceeds 75% pause)';
      document.getElementById('env-temp-readout').textContent = '42.8 °C (above 40 °C cooldown)';
      document.getElementById('kv-sensors').textContent = 'Batt 42.8 °C · Charger 44.5 °C · Port 33.0 °C';
      document.getElementById('history-summary').textContent = 'Cycle range 70–78% · Peak 42.8 °C';
    } else if (isDegraded) {
      heroPill.className = 'pill pill-negative';
      heroPill.textContent = `Degraded · ${okCount}/${probes.length} probes reachable`;
      heroFinding.textContent = 'ONEPLUS A6013 (crDroid 10 · Android 14). 2 intranet endpoints (172.16.50.10, 172.16.50.14) timed out via wlan0; battery & Tailscale mesh nominal.';
      kpiBatt.className = 'vital-value num';
      kpiBatt.innerHTML = '74% <span class="vital-unit">Discharging</span>';
      kpiBattSub.textContent = 'Paused at 75% · −93 mA · 3.89 V';
      kpiTherm.className = 'vital-value num';
      kpiTherm.innerHTML = '30.5 <span class="vital-unit">°C</span>';
      kpiThermSub.textContent = 'Charger 32.1 °C · Cooldown at 40 °C';
      accaPill.className = 'pill pill-positive';
      accaPill.textContent = 'Idle · Discharging';
      document.getElementById('env-charge-readout').textContent = '74% (target 70–75%)';
      document.getElementById('env-temp-readout').textContent = '30.5 °C (max 60 °C)';
      document.getElementById('kv-sensors').textContent = 'Batt 30.5 °C · Charger 32.1 °C · Port 28.0 °C';
      document.getElementById('history-summary').textContent = 'Cycle range 70–75% · Peak 34.2 °C';
    } else {
      heroPill.className = 'pill pill-positive';
      heroPill.textContent = 'Healthy · Routing 2 subnets';
      heroFinding.textContent = 'ONEPLUS A6013 (crDroid 10 · Android 14 · 4.9.337-perf). 13d 10h uptime, holding charge at 74% inside ACCA 70–75% band, 6/6 intranet targets reachable.';
      kpiBatt.className = 'vital-value num';
      kpiBatt.innerHTML = '74% <span class="vital-unit">Discharging</span>';
      kpiBattSub.textContent = 'Paused at 75% · −93 mA · 3.89 V';
      kpiTherm.className = 'vital-value num';
      kpiTherm.innerHTML = '30.5 <span class="vital-unit">°C</span>';
      kpiThermSub.textContent = 'Charger 32.1 °C · Cooldown at 40 °C';
      accaPill.className = 'pill pill-positive';
      accaPill.textContent = 'Idle · Discharging';
      document.getElementById('env-charge-readout').textContent = '74% (target 70–75%)';
      document.getElementById('env-temp-readout').textContent = '30.5 °C (max 60 °C)';
      document.getElementById('kv-sensors').textContent = 'Batt 30.5 °C · Charger 32.1 °C · Port 28.0 °C';
      document.getElementById('history-summary').textContent = 'Cycle range 70–75% · Peak 34.2 °C';
    }

    probesPill.className = `pill ${okCount === probes.length ? 'pill-positive' : 'pill-negative'}`;
    probesPill.textContent = `${okCount} / ${probes.length} reachable`;

    renderTables(probes);

    document.querySelectorAll('#state-switch .seg-btn').forEach((btn) => {
      btn.classList.toggle('is-active', btn.dataset.state === appState.state);
    });
    document.querySelectorAll('#range-switch .seg-btn').forEach((btn) => {
      btn.classList.toggle('is-active', btn.dataset.range === appState.range);
    });

    renderCharts();
  }

  function renderCharts() {
    const accent = cssVar('--accent', '#2dd4bf');
    const muted = cssVar('--chart-muted', '#707784');
    const warm = cssVar('--chart-warm', '#d4a756');
    const warnColor = cssVar('--warning', '#f5a524');

    const tp = buildThroughputSeries(appState.range);
    drawMultiLineChart(document.getElementById('chart-throughput'), {
      labels: tp.labels,
      series: [
        { name: 'tailscale0', values: tp.tsMbps, color: accent, unit: ' Mbps' },
        { name: 'wlan0', values: tp.wlanMbps, color: muted, unit: ' Mbps' },
      ],
      formatY: (v) => `${v}M`,
      ariaLabel: `Interface throughput over last ${appState.range}`,
      annotation: {
        index: tp.peakIdx,
        value: tp.tsMbps[tp.peakIdx],
        label: tp.peakLabel,
        color: accent,
      },
    });

    const isWarn = appState.state === 'warn';
    const chargeGaugeEl = document.getElementById('gauge-charge');
    const narrowGauge = (chargeGaugeEl.clientWidth || 360) < 340;

    drawGauge(chargeGaugeEl, {
      min: 0,
      max: 100,
      value: isWarn ? 78 : 74,
      band: [70, 75],
      bandColor: accent,
      fillColor: isWarn ? warnColor : accent,
      ariaLabel: 'Battery charge level relative to 70 to 75 percent ACCA band',
      tickMarks: [
        { val: 0 },
        { val: 70, color: accent },
        { val: 75, color: accent },
        { val: 100 },
      ],
      ticks: narrowGauge
        ? [
            { val: 0, label: '0%', anchor: 'start' },
            { val: 72.5, label: '70–75% band', anchor: 'end', color: accent },
            { val: 100, label: '100%', anchor: 'end' },
          ]
        : [
            { val: 0, label: '0%', anchor: 'start' },
            { val: 70, label: '70% resume', anchor: 'end', color: accent },
            { val: 75, label: '75% pause', anchor: 'start', color: accent },
            { val: 100, label: '100%', anchor: 'end' },
          ],
    });

    drawGauge(document.getElementById('gauge-thermal'), {
      min: 20,
      max: 65,
      value: isWarn ? 42.8 : 30.5,
      fillColor: isWarn ? warnColor : cssVar('--positive', '#3fc07a'),
      ariaLabel: 'Battery temperature relative to 40 degree cooldown and 60 degree cutoff',
      ticks: [
        { val: 20, label: '20 °C', anchor: 'start' },
        { val: 40, label: '40 °C cooldown', anchor: 'middle', color: warnColor },
        { val: 60, label: '60 °C cutoff', anchor: 'end', color: cssVar('--negative', '#f06575') },
      ],
    });

    const hist = buildAccaSeries(appState.range, appState.state);
    drawMultiLineChart(document.getElementById('chart-acca-history'), {
      labels: hist.labels,
      fixedTicks: [20, 40, 60, 80, 100],
      band: { lo: 70, hi: 75, color: accent },
      refLines: [
        { value: 75, label: '75% pause', color: accent },
        { value: 40, label: '40 °C cooldown', color: warnColor },
      ],
      series: [
        { name: 'Charge', values: hist.charge, color: accent, unit: '%' },
        { name: 'Temp', values: hist.temp, color: warm, unit: ' °C' },
      ],
      ariaLabel: `Battery charge and temperature history over ${appState.range}`,
      annotation: {
        index: hist.pulseIdx,
        value: hist.charge[hist.pulseIdx],
        label: 'Recharge pulse 70→75%',
        color: accent,
      },
    });
  }

  document.addEventListener('DOMContentLoaded', () => {
    readQueryParams();
    renderAll();

    document.getElementById('state-switch').addEventListener('click', (e) => {
      const btn = e.target.closest('[data-state]');
      if (!btn) return;
      appState.state = btn.dataset.state;
      renderAll();
    });

    document.getElementById('range-switch').addEventListener('click', (e) => {
      const btn = e.target.closest('[data-range]');
      if (!btn) return;
      appState.range = btn.dataset.range;
      renderAll();
    });

    document.getElementById('theme-toggle').addEventListener('click', () => {
      appState.theme = appState.theme === 'dark' ? 'light' : 'dark';
      renderAll();
    });

    const ro = new ResizeObserver(() => {
      renderCharts();
    });
    ro.observe(document.querySelector('.canvas'));
  });
})();
