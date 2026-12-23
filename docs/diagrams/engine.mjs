// Diagram engine: boxes, buses and orthogonal edges drawn as SVG, plus the
// mechanical checks (no two lines cross, no label or box overlaps).
// Geometry is plain numbers in CSS pixels; text is measured in the browser.

export const C = {
  bg: '#15222a', panel: '#1d2d35', pg: '#23343d', line: '#3a4f5a', ink: '#e4e9ec', mute: '#9db0bb',
  wire: '#a3b4be', blue: '#49aed9', bfill: '#0f3b50', btext: '#b3e2f5', amber: '#ffc670', afill: '#47330f',
  ok: '#7fd34e', okfill: '#1f3a12', bgp: '#cfa8f5', pfill: '#2f2342', teal: '#4fd1c5', pink: '#ff9ecf',
  sky: '#8fd3ff', peri: '#b9c6ff', hb: '#c3ced5', red: '#ff6b6b', grey: '#c3ced5', gfill: '#2b3c45',
};

// Line styles. `arrow` puts an arrowhead at the edge's end.
export const STYLE = {
  transit: { stroke: C.blue, w: 5, name: 'Transit: OSPF Area 0' },
  vlan: { stroke: C.blue, w: 4, name: 'Shared Subnet (L2)' },
  rtr: { stroke: C.wire, w: 3, name: 'Router Interface' },
  drop: { stroke: C.wire, w: 1.6, name: 'Host on the Segment' },
  link: { stroke: C.wire, w: 2, name: 'Routed Link' },
  radio: { stroke: C.wire, w: 2, dash: '5 4', name: 'Radio or Wi-Fi' },
  bgp: { stroke: C.bgp, w: 2.5, dash: '8 4', arrow: true, name: 'eBGP: UE Pools' },
  policy: { stroke: C.peri, w: 2, dash: '10 4 2 4', arrow: true, name: 'Rx, N5: Policy' },
  sig: { stroke: C.peri, w: 2, dash: '6 4', arrow: true, name: 'S2b, SWx, S6b' },
  ha0: { stroke: C.teal, w: 2.5, name: 'ha0 WireGuard' },
  hb: { stroke: C.hb, w: 1.6, dash: '3 4', name: 'Heartbeat' },
  repl: { stroke: C.amber, w: 2, dash: '9 5', arrow: true, name: 'Replication' },
  owner: { stroke: C.pink, w: 2.2, dash: '10 4', arrow: true, name: 'Owner and Records' },
  dns: { stroke: C.sky, w: 2.4, dash: '0.5 5', cap: 'round', arrow: true, name: 'DNS Queries' },
  mgmt: { stroke: C.mute, w: 1.6, dash: '5 4', name: 'Management' },
  nic: { stroke: C.wire, w: 1.8, name: 'NIC' },
  trunk: { stroke: C.blue, w: 3, name: 'Uplink' },
};

export const esc = s => String(s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const r1 = n => Math.round(n * 10) / 10;

const PAD = 14;
const ROWH = { kv: 18, text: 18, head: 22, gap: 6, nics: 28, pillh: 26 };

// ---------------------------------------------------------------- icons
const ic = {
  vm: (x, y, s = C.blue) => `<rect x="${x}" y="${y}" width="16" height="12" rx="2" fill="none" stroke="${s}" stroke-width="1.6"/><line x1="${x + 4}" y1="${y + 15}" x2="${x + 12}" y2="${y + 15}" stroke="${s}" stroke-width="1.6"/>`,
  router: (x, y) => `<circle cx="${x + 8}" cy="${y + 7}" r="8" fill="none" stroke="${C.blue}" stroke-width="1.6"/><path d="M${x + 3} ${y + 7}h10M${x + 8} ${y + 2}v10" stroke="${C.blue}" stroke-width="1.6"/>`,
  globe: (x, y) => `<circle cx="${x + 8}" cy="${y + 7}" r="8" fill="none" stroke="${C.blue}" stroke-width="1.6"/><ellipse cx="${x + 8}" cy="${y + 7}" rx="3.5" ry="8" fill="none" stroke="${C.blue}" stroke-width="1.2"/><line x1="${x}" y1="${y + 7}" x2="${x + 16}" y2="${y + 7}" stroke="${C.blue}" stroke-width="1.2"/>`,
  phone: (x, y) => `<rect x="${x + 3}" y="${y - 1}" width="10" height="16" rx="2" fill="none" stroke="${C.blue}" stroke-width="1.6"/><line x1="${x + 6.5}" y1="${y + 12}" x2="${x + 9.5}" y2="${y + 12}" stroke="${C.blue}" stroke-width="1.4"/>`,
  ran: (x, y) => `<path d="M${x + 8} ${y + 3}L${x + 3} ${y + 15}M${x + 8} ${y + 3}L${x + 13} ${y + 15}M${x + 5} ${y + 10}h6" fill="none" stroke="${C.blue}" stroke-width="1.6"/><path d="M${x + 3} ${y + 1}a7 7 0 0 0 0 6M${x + 13} ${y + 1}a7 7 0 0 1 0 6" fill="none" stroke="${C.blue}" stroke-width="1.3"/>`,
  wifi: (x, y) => `<path d="M${x} ${y + 5}a11 11 0 0 1 16 0M${x + 3} ${y + 8.5}a7 7 0 0 1 10 0M${x + 5.8} ${y + 11.8}a3 3 0 0 1 4.4 0" fill="none" stroke="${C.blue}" stroke-width="1.6"/><circle cx="${x + 8}" cy="${y + 14.5}" r="1.4" fill="${C.blue}"/>`,
  switch: (x, y) => `<rect x="${x}" y="${y + 1}" width="16" height="12" rx="2" fill="none" stroke="${C.blue}" stroke-width="1.6"/><path d="M${x + 3} ${y + 5}h8l-2-2M${x + 13} ${y + 9}h-8l2 2" fill="none" stroke="${C.blue}" stroke-width="1.3"/>`,
  carrier: (x, y) => `<path d="M${x + 2} ${y + 3}c0 7 5 12 12 12l1.5-3.5-4-2-1.6 1.8c-2.2-1-4-2.8-5-5l1.8-1.6-2-4z" fill="none" stroke="${C.blue}" stroke-width="1.5" stroke-linejoin="round"/>`,
  mgmt: (x, y) => `<rect x="${x}" y="${y}" width="16" height="12" rx="2" fill="none" stroke="${C.mute}" stroke-width="1.6" stroke-dasharray="3 2"/><line x1="${x + 4}" y1="${y + 15}" x2="${x + 12}" y2="${y + 15}" stroke="${C.mute}" stroke-width="1.6"/>`,
  ext: (x, y) => `<rect x="${x}" y="${y}" width="16" height="12" rx="2" fill="none" stroke="${C.mute}" stroke-width="1.6" stroke-dasharray="3 2"/><line x1="${x + 4}" y1="${y + 15}" x2="${x + 12}" y2="${y + 15}" stroke="${C.mute}" stroke-width="1.6"/>`,
};

const TONE = {
  ok: [C.okfill, C.ok, C.ok], blue: [C.bfill, C.blue, C.btext], grey: [C.gfill, C.grey, C.ink],
  amber: [C.afill, C.amber, C.amber], bgp: [C.pfill, C.bgp, C.bgp],
};

// ---------------------------------------------------------------- the diagram
export class Diagram {
  constructor({ id, title, subtitle, width, height }) {
    Object.assign(this, { id, title, subtitle, W: width, H: height });
    this.boxes = new Map(); this.edges = []; this.buses = []; this.els = []; this.deco = [];
    this.order = [];
  }

  // Box kinds: host, focus, ext, frame, world, note, switch.
  box(spec) {
    const b = { kind: 'host', rows: [], ...spec };
    if (this.boxes.has(b.id)) throw new Error(`${this.id}: duplicate box ${b.id}`);
    if (b.kind === 'legend') {
      // lay the items out in rows, wrapping before the right edge
      let cx = b.x + PAD + 70, row = 0;
      for (const it of b.items) {
        const label = it.name || STYLE[it.style].name;
        const w = (it.style ? 42 : 72) + label.length * 6.6 + 24;
        if (cx + w > b.x + b.w - PAD) { row++; cx = b.x + PAD + 70; }
        it._x = cx; it._row = row; it._label = label; cx += w;
      }
      b.h = 18 + (row + 1) * 30;
      this.boxes.set(b.id, b); this.order.push(b.id);
      return b;
    }
    b.rowY = {};
    let y = b.y + PAD + (b.title ? 22 : 0) + (b.title && b.rows.length ? 4 : 0);
    if (b.kind === 'frame') y = b.y + 44;
    for (const r of b.rows) {
      r._y = y;
      const h = r.t === 'pills' ? Math.ceil(r.items.length / (r.cols || 1)) * ROWH.pillh : r.t === 'gap' ? (r.h ?? ROWH.gap) : ROWH[r.t];
      if (h === undefined) throw new Error(`row type ${r.t}`);
      if (r.id) b.rowY[r.id] = y + h / 2 - (r.t === 'pills' ? 2 : 4);
      y += h;
    }
    const auto = y - b.y + (b.rows.length ? PAD - 2 : PAD - 4);
    if (b.h === undefined) b.h = Math.max(auto, b.minH || 0);
    else if (b.h < auto - 0.5 && b.kind !== 'frame') throw new Error(`${this.id}: box ${b.id} content ${auto} > h ${b.h}`);
    this.boxes.set(b.id, b); this.order.push(b.id);
    return b;
  }
  get(id) { const b = this.boxes.get(id); if (!b) throw new Error(`${this.id}: no box ${id}`); return b; }

  bus(spec) { const b = { kind: 'transit', labels: [], ...spec }; this.buses.push(b); return b; }

  // Port: {box, side, at|dx|dy|row}
  port(p) {
    const b = this.get(p.box);
    const { x, y, w, h } = b;
    const s = p.side;
    if (s === 'top' || s === 'bottom') {
      const px = p.dx !== undefined ? x + p.dx : p.x !== undefined ? p.x : x + w * (p.at ?? 0.5);
      return { x: px, y: s === 'top' ? y : y + h };
    }
    const py = p.row ? b.rowY[p.row] : p.dy !== undefined ? y + p.dy : p.y !== undefined ? p.y : y + h * (p.at ?? 0.5);
    if (py === undefined) throw new Error(`${this.id}: no row ${p.row} in ${p.box}`);
    return { x: s === 'left' ? x : x + w, y: py };
  }

  busTap(busId, q, segIdx) {
    const bus = this.buses.find(b => b.id === busId);
    if (!bus) throw new Error(`no bus ${busId}`);
    const P = bus.pts;
    const cands = [];
    for (let i = 0; i < P.length - 1; i++) {
      if (segIdx !== undefined && i !== segIdx) continue;
      const [a, b] = [P[i], P[i + 1]];
      if (a[1] === b[1] && q.x >= Math.min(a[0], b[0]) && q.x <= Math.max(a[0], b[0])) cands.push({ x: q.x, y: a[1], d: Math.abs(q.y - a[1]) });
      if (a[0] === b[0] && q.y >= Math.min(a[1], b[1]) && q.y <= Math.max(a[1], b[1])) cands.push({ x: a[0], y: q.y, d: Math.abs(q.x - a[0]) });
    }
    if (!cands.length) throw new Error(`${this.id}: no tap on ${busId} for ${q.x},${q.y}`);
    cands.sort((m, n) => m.d - n.d);
    return { x: cands[0].x, y: cands[0].y };
  }

  edge(spec) {
    const e = { labels: [], ...spec };
    const st = STYLE[e.kind]; if (!st) throw new Error(`style ${e.kind}`);
    if (e.pts) { e._pts = e.pts.map(([x, y]) => ({ x, y })); }
    else {
      const isBus = p => p.bus !== undefined;
      let p, q, ps, qs;
      e._taps = [];
      if (isBus(e.from) && isBus(e.to)) {
        const probe = { x: e.at.x ?? 0, y: e.at.y ?? 0 };
        p = this.busTap(e.from.bus, probe, e.from.seg); q = this.busTap(e.to.bus, probe, e.to.seg);
        if (e.at.x !== undefined) { p.x = q.x = e.at.x; } else { p.y = q.y = e.at.y; }
        e._taps = [[e.from.bus, p], [e.to.bus, q]]; e._pts = [p, q];
      }
      else if (isBus(e.from)) { q = this.port(e.to); qs = e.to.side; p = this.busTap(e.from.bus, q, e.from.seg); e._taps = [[e.from.bus, p]]; e._pts = [p, q]; }
      else if (isBus(e.to)) { p = this.port(e.from); ps = e.from.side; q = this.busTap(e.to.bus, p, e.to.seg); e._taps = [[e.to.bus, q]]; e._pts = [p, q]; }
      else { p = this.port(e.from); q = this.port(e.to); ps = e.from.side; qs = e.to.side; e._pts = route(p, ps, q, qs, e.mid); }
    }
    for (let i = 0; i < e._pts.length - 1; i++) {
      const [a, b] = [e._pts[i], e._pts[i + 1]];
      if (Math.abs(a.x - b.x) > 0.01 && Math.abs(a.y - b.y) > 0.01) throw new Error(`${this.id}: edge ${e.id} segment ${i} is not orthogonal`);
    }
    this.edges.push(e);
    return e;
  }

  // ------------------------------------------------------------ rendering
  newEl(owner, kind, inEl) { const id = `e${this.els.length}`; this.els.push({ id, owner, kind, in: inEl }); return id; }
  el(owner, kind, svg, inEl) { const id = this.newEl(owner, kind, inEl); return svg.replace(/^<(\w+)/, `<$1 data-e="${id}"`); }

  // A pill: the rounded rect and its texts are each checked (texts stay inside, never overlap)
  pill(owner, x, y, w, it) {
    const tone = { svc: 'blue', bgp: 'bgp', pool: 'amber', adopt: 'grey', mgmt: 'grey', nic: 'blue', loop: 'grey' }[it.k || 'svc'];
    const [f, st, tc] = TONE[tone];
    const dashed = it.k === 'adopt' || it.k === 'mgmt' ? ' stroke-dasharray="4 3"' : '';
    const fill = it.k === 'adopt' ? 'none' : f;
    const gid = this.newEl(owner, 'pill');
    let s = `<g data-e="${gid}"><rect x="${r1(x)}" y="${y}" width="${r1(w)}" height="22" rx="11" fill="${fill}" stroke="${st}"${dashed}/>`;
    if (it.a !== undefined) s += this.el(owner, 'ptext', `<text class="pa" x="${r1(x + 10)}" y="${y + 15}" fill="${tc}">${esc(it.a)}</text>`, gid);
    if (it.l !== undefined) {
      const right = it.a !== undefined;
      s += this.el(owner, 'ptext', `<text class="pl" x="${r1(right ? x + w - 10 : x + 10)}" y="${y + 15}" text-anchor="${right ? 'end' : 'start'}" fill="${tc}">${esc(it.l)}</text>`, gid);
    }
    return s + '</g>';
  }

  renderBox(b) {
    const { x, y, w, h } = b;
    let s = '';
    const fill = { host: C.panel, focus: C.panel, ext: C.pg, frame: 'none', world: C.pg, note: 'none', switch: C.pg, legend: 'none' }[b.kind];
    if (fill === undefined) throw new Error(`${this.id}: box kind ${b.kind}`);
    const stroke = { focus: C.blue, frame: C.line, note: C.line, legend: C.line, ext: C.wire }[b.kind] || C.line;
    const dash = ['ext', 'note'].includes(b.kind) || b.dashed ? ' stroke-dasharray="5 4"' : '';
    const sw = b.kind === 'focus' ? 2 : 1;
    s += `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="5" fill="${fill}" stroke="${stroke}" stroke-width="${sw}"${dash}/>`;
    let tx = x + (b.titleX ?? PAD);
    const ty = b.kind === 'frame' ? y + 27 : y + PAD + 13;
    if (b.icon) { s += ic[b.icon](x + PAD, ty - 12); tx += 24; }
    if (b.title) {
      const cls = b.kind === 'frame' ? 'ft' : 't';
      s += this.el(b.id, 'text', `<text class="${cls}" x="${tx}" y="${ty}">${esc(b.title)}${b.tsub ? `<tspan class="ts" dx="8">${esc(b.tsub)}</tspan>` : ''}</text>`);
    }
    if (b.badge) {
      const [f, st, tc] = TONE[b.badge.tone];
      const bw = b.badge.w || 70;
      const bx = x + w - PAD - bw, by = ty - 14;
      s += this.el(b.id, 'pill', `<g><rect x="${bx}" y="${by}" width="${bw}" height="19" rx="9.5" fill="${f}" stroke="${st}"/><text class="bd" x="${bx + bw / 2}" y="${by + 13.5}" text-anchor="middle" fill="${tc}">${esc(b.badge.t)}</text></g>`);
    }
    if (b.kind === 'legend') {
      s += this.el(b.id, 'text', `<text class="hd" x="${x + PAD}" y="${y + 9 + 15 + 4.5}">Legend</text>`);
      for (const it of b.items) {
        const cx = it._x, cy = y + 9 + it._row * 30 + 15;
        if (it.style) {
          const st = STYLE[it.style];
          s += `<path d="M${cx} ${cy}h34" fill="none" stroke="${st.stroke}" stroke-width="${Math.min(st.w, 4)}"${st.dash ? ` stroke-dasharray="${st.dash}"` : ''}${st.cap ? ` stroke-linecap="${st.cap}"` : ''}/>`;
        } else {
          const [f, st, tc] = TONE[it.tone];
          s += this.el(b.id, 'pill', `<g><rect x="${cx}" y="${cy - 9.5}" width="64" height="19" rx="9.5" fill="${f}" stroke="${st}"/><text class="bd" x="${cx + 32}" y="${cy + 4}" text-anchor="middle" fill="${tc}">${esc(it.t)}</text></g>`);
        }
        s += this.el(b.id, 'text', `<text class="lg" x="${cx + (it.style ? 42 : 72)}" y="${cy + 4}">${esc(it._label)}</text>`);
      }
      return s;
    }
    const iw = w - 2 * PAD;
    for (const r of b.rows) {
      const ry = r._y;
      if (r.t === 'kv') {
        s += this.el(b.id, 'text', `<text x="${x + PAD}" y="${ry + 13}"><tspan class="k">${esc(r.k)}: </tspan><tspan class="v${r.tone ? ' ' + r.tone : ''}">${esc(r.v)}</tspan></text>`);
      } else if (r.t === 'text') {
        s += this.el(b.id, 'text', `<text class="${r.cls || 'm'}" x="${x + PAD}" y="${ry + 13}">${esc(r.v)}</text>`);
      } else if (r.t === 'head') {
        s += this.el(b.id, 'text', `<text class="hd ${r.tone || ''}" x="${x + PAD}" y="${ry + 15}">${esc(r.v)}</text>`);
      } else if (r.t === 'pills') {
        const cols = r.cols || 1, pw = (iw - (cols - 1) * 8) / cols;
        r.items.forEach((it, i) => {
          const px = x + PAD + (i % cols) * (pw + 8), py = ry + Math.floor(i / cols) * ROWH.pillh;
          s += this.pill(b.id, px, py, pw, it);
        });
      } else if (r.t === 'nics') {
        for (const n of r.items) {
          const pw = n.w, px = n.side === 'right' ? x + w - PAD - pw : x + PAD;
          s += this.pill(b.id, px, ry + 3, pw, n);
        }
      }
    }
    return s;
  }

  renderEdge(e) {
    const st = STYLE[e.kind];
    const d = e._pts.map((p, i) => `${i ? 'L' : 'M'}${r1(p.x)} ${r1(p.y)}`).join('');
    const arrow = (e.arrow ?? st.arrow) ? ` marker-end="url(#ar-${e.kind})"` : '';
    let s = `<path d="${d}" fill="none" stroke="${st.stroke}" stroke-width="${st.w}"${st.dash ? ` stroke-dasharray="${st.dash}"` : ''}${st.cap ? ` stroke-linecap="${st.cap}"` : ''}${arrow}/>`;
    for (const [, t] of e._taps || []) s += `<circle cx="${r1(t.x)}" cy="${r1(t.y)}" r="3.6" fill="${C.panel}" stroke="${C.blue}" stroke-width="1.8"/>`;
    for (const L of e.labels) s += this.renderLabel(`line ${e.id}`, L, e._pts, st.stroke);
    return s;
  }

  renderLabel(owner, L, pts, color) {
    const lines = L.lines || [L.text];
    let ax, ay, anchor = 'middle';
    if (L.x !== undefined) { ax = L.x; ay = L.y; anchor = L.anchor || 'start'; }
    else {
      let si = L.seg;
      if (si === undefined) { let best = -1; for (let i = 0; i < pts.length - 1; i++) { const len = Math.abs(pts[i + 1].x - pts[i].x) + Math.abs(pts[i + 1].y - pts[i].y); if (len > best) { best = len; si = i; } } }
      if (si < 0) si = pts.length - 1 + si;
      const a = pts[si], b = pts[si + 1], t = L.t ?? 0.5;
      ax = a.x + (b.x - a.x) * t; ay = a.y + (b.y - a.y) * t;
      const g = L.gap ?? 7;
      const side = L.side || (a.y === b.y ? 'above' : 'right');
      if (side === 'above') { ay = ay - g - (lines.length - 1) * 15 - 4; }
      else if (side === 'below') { ay = ay + g + 11; }
      else { ay = ay - (lines.length - 1) * 7.5 + 4; if (side === 'right') { ax += g; anchor = 'start'; } else { ax -= g; anchor = 'end'; } }
      if (L.align === 'start') anchor = 'start';
      ax += L.dx || 0; ay += L.dy || 0;
    }
    const cls = L.cls || 'lb';
    const fill = L.color || color;
    const spans = lines.map((t, i) => `<tspan x="${r1(ax)}" ${i ? 'dy="15"' : `y="${r1(ay)}"`}${i && L.sub ? ' class="lbs"' : ''}>${esc(t)}</tspan>`).join('');
    return this.el(owner, 'label', `<text class="${cls}" text-anchor="${anchor}" fill="${fill}">${spans}</text>`);
  }

  renderBus(b) {
    const st = STYLE[b.kind];
    const d = b.pts.map((p, i) => `${i ? 'L' : 'M'}${p[0]} ${p[1]}`).join('');
    let s = `<path d="${d}" fill="none" stroke="${st.stroke}" stroke-width="${st.w}" stroke-linecap="round" stroke-linejoin="round"/>`;
    for (const L of b.labels) s += this.renderLabel(`bus ${b.id}`, { ...L, color: L.color || C.ink }, b.pts.map(([x, y]) => ({ x, y })), C.ink);
    return s;
  }

  svg() {
    this.els = [];
    const W = this.W, H = this.H;
    let s = `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}">`;
    s += '<defs>' + Object.entries(STYLE).filter(([, v]) => v.arrow).map(([k, v]) =>
      `<marker id="ar-${k}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="${k === 'dns' ? 4.2 : 5}" markerHeight="${k === 'dns' ? 4.2 : 5}" orient="auto-start-reverse"><path d="M0 0L10 5L0 10z" fill="${v.stroke}"/></marker>`).join('') + '</defs>';
    s += `<rect width="${W}" height="${H}" fill="${C.bg}"/>`;
    s += `<rect x="0.5" y="0.5" width="${W - 1}" height="${H - 1}" fill="none" stroke="${C.line}"/>`;
    s += `<line x1="0" y1="58" x2="${W}" y2="58" stroke="${C.line}"/>`;
    s += this.el('canvas', 'text', `<text class="h" x="24" y="37">${esc(this.title)}</text>`);
    s += this.el('canvas', 'text', `<text class="st" x="${W - 24}" y="36" text-anchor="end">${esc(this.subtitle)}</text>`);
    // frames first, then boxes, buses, edges (edges above boxes is irrelevant: they never overlap)
    const frames = this.order.filter(id => this.get(id).kind === 'frame');
    const rest = this.order.filter(id => this.get(id).kind !== 'frame');
    for (const id of frames) s += this.renderBox(this.get(id));
    for (const b of this.buses) s += this.renderBus(b);
    for (const e of this.edges) s += this.renderEdge(e);
    for (const id of rest) s += this.renderBox(this.get(id));
    for (const d of this.deco) s += d(this);
    s += '</svg>';
    return s;
  }
}

export function route(p, ps, q, qs, mid) {
  const vert = s => s === 'top' || s === 'bottom';
  if (vert(ps) && vert(qs)) {
    if (Math.abs(p.x - q.x) < 0.01) return [p, q];
    const m = mid ?? (p.y + q.y) / 2; return [p, { x: p.x, y: m }, { x: q.x, y: m }, q];
  }
  if (!vert(ps) && !vert(qs)) {
    if (Math.abs(p.y - q.y) < 0.01) return [p, q];
    const m = mid ?? (p.x + q.x) / 2; return [p, { x: m, y: p.y }, { x: m, y: q.y }, q];
  }
  if (vert(ps)) return [p, { x: p.x, y: q.y }, q];
  return [p, { x: q.x, y: p.y }, q];
}

// ---------------------------------------------------------------- the checks
const EPS = 0.01;
const eq = (a, b) => Math.abs(a.x - b.x) < 0.5 && Math.abs(a.y - b.y) < 0.5;

export function segments(d) {
  const segs = [];
  for (const e of d.edges) for (let i = 0; i < e._pts.length - 1; i++) segs.push({ a: e._pts[i], b: e._pts[i + 1], owner: e.id, i, edge: e });
  for (const bus of d.buses) {
    const taps = d.edges.flatMap(e => (e._taps || []).filter(t => t[0] === bus.id).map(t => t[1]));
    for (let i = 0; i < bus.pts.length - 1; i++) {
      const a = { x: bus.pts[i][0], y: bus.pts[i][1] }, b = { x: bus.pts[i + 1][0], y: bus.pts[i + 1][1] };
      const horiz = Math.abs(a.y - b.y) < EPS;
      const on = taps.filter(t => horiz ? Math.abs(t.y - a.y) < EPS && t.x > Math.min(a.x, b.x) + EPS && t.x < Math.max(a.x, b.x) - EPS
        : Math.abs(t.x - a.x) < EPS && t.y > Math.min(a.y, b.y) + EPS && t.y < Math.max(a.y, b.y) - EPS);
      const k = horiz ? 'x' : 'y', dir = Math.sign(b[k] - a[k]);
      on.sort((m, n) => (m[k] - n[k]) * dir);
      const pts = [a, ...on, b];
      for (let j = 0; j < pts.length - 1; j++) segs.push({ a: pts[j], b: pts[j + 1], owner: bus.id, i: `${i}.${j}`, bus });
    }
  }
  return segs;
}

// Intersection of two axis-aligned segments: null, or {pts:[...]} (one point, or overlap ends)
function inter(s, t) {
  const h = u => Math.abs(u.a.y - u.b.y) < EPS;
  const rng = (u, k) => [Math.min(u.a[k], u.b[k]), Math.max(u.a[k], u.b[k])];
  if (h(s) && h(t)) {
    if (Math.abs(s.a.y - t.a.y) > EPS) return null;
    const [a1, a2] = rng(s, 'x'), [b1, b2] = rng(t, 'x');
    const lo = Math.max(a1, b1), hi = Math.min(a2, b2);
    if (lo > hi + EPS) return null;
    return { pts: [{ x: lo, y: s.a.y }, { x: hi, y: s.a.y }], overlap: hi - lo > EPS };
  }
  if (!h(s) && !h(t)) {
    if (Math.abs(s.a.x - t.a.x) > EPS) return null;
    const [a1, a2] = rng(s, 'y'), [b1, b2] = rng(t, 'y');
    const lo = Math.max(a1, b1), hi = Math.min(a2, b2);
    if (lo > hi + EPS) return null;
    return { pts: [{ x: s.a.x, y: lo }, { x: s.a.x, y: hi }], overlap: hi - lo > EPS };
  }
  const [H, V] = h(s) ? [s, t] : [t, s];
  const [x1, x2] = rng(H, 'x'), [y1, y2] = rng(V, 'y');
  const x = V.a.x, y = H.a.y;
  if (x < x1 - EPS || x > x2 + EPS || y < y1 - EPS || y > y2 + EPS) return null;
  return { pts: [{ x, y }], overlap: false };
}

const isEnd = (s, p) => eq(s.a, p) || eq(s.b, p);
const rect = b => ({ x: b.x, y: b.y, w: b.w, h: b.h });
const ovl = (a, b, e = 0) => a.x < b.x + b.w - e && b.x < a.x + a.w - e && a.y < b.y + b.h - e && b.y < a.y + a.h - e;
const inside = (a, b, e = 0.5) => a.x >= b.x - e && a.y >= b.y - e && a.x + a.w <= b.x + b.w + e && a.y + a.h <= b.y + b.h + e;
function segRect(s, r, e = 1) {
  const x1 = Math.min(s.a.x, s.b.x), x2 = Math.max(s.a.x, s.b.x), y1 = Math.min(s.a.y, s.b.y), y2 = Math.max(s.a.y, s.b.y);
  return x2 > r.x + e && x1 < r.x + r.w - e && y2 > r.y + e && y1 < r.y + r.h - e;
}

export function check(d, bb) {
  const P = [];
  const fmt = p => `(${r1(p.x)},${r1(p.y)})`;
  const anc = id => { const out = []; let b = d.boxes.get(id); while (b && b.parent) { out.push(b.parent); b = d.boxes.get(b.parent); } return out; };
  const boxes = [...d.boxes.values()];
  const canvas = { x: 0, y: 60, w: d.W, h: d.H - 60 };

  // Boxes: inside their parent (or the canvas), siblings never overlap
  for (const b of boxes) {
    const par = b.parent ? d.get(b.parent) : null;
    if (!inside(rect(b), par ? rect(par) : canvas)) P.push(`box ${b.id} is outside ${par ? par.id : 'the canvas'}`);
  }
  for (let i = 0; i < boxes.length; i++) for (let j = i + 1; j < boxes.length; j++) {
    const a = boxes[i], b = boxes[j];
    if (anc(a.id).includes(b.id) || anc(b.id).includes(a.id)) continue;
    if (ovl(rect(a), rect(b))) P.push(`boxes ${a.id} and ${b.id} overlap`);
  }

  // Lines: no two segments cross or touch, except at a shared endpoint
  const segs = segments(d);
  let pairs = 0;
  for (let i = 0; i < segs.length; i++) for (let j = i + 1; j < segs.length; j++) {
    const s = segs[i], t = segs[j]; pairs++;
    const x = inter(s, t); if (!x) continue;
    if (x.overlap) { P.push(`lines ${s.owner}[${s.i}] and ${t.owner}[${t.i}] run on top of each other at ${fmt(x.pts[0])}`); continue; }
    const p = x.pts[0];
    if (isEnd(s, p) && isEnd(t, p)) continue; // shared endpoint (a bend, a tap, or two lines meeting a port)
    P.push(`lines ${s.owner}[${s.i}] and ${t.owner}[${t.i}] ${isEnd(s, p) || isEnd(t, p) ? 'touch' : 'cross'} at ${fmt(p)}`);
  }
  for (const b of d.buses) for (const p of b.pts) if (p[0] < 0 || p[0] > d.W || p[1] < 60 || p[1] > d.H) P.push(`bus ${b.id} leaves the canvas`);
  for (const e of d.edges) for (const p of e._pts) if (p.x < 0 || p.x > d.W || p.y < 60 || p.y > d.H) P.push(`line ${e.id} leaves the canvas`);

  // Lines never pass through a box, except the groups their own ends sit in
  for (const s of segs) {
    const ends = s.edge ? [s.edge.from?.box, s.edge.to?.box].filter(Boolean) : [];
    const allowed = new Set(ends.flatMap(anc));
    for (const b of boxes) {
      if (allowed.has(b.id)) continue;
      if (segRect(s, rect(b))) P.push(`line ${s.owner}[${s.i}] passes through box ${b.id}`);
    }
  }

  // Text, pills and labels
  const els = d.els.map(e => ({ ...e, r: bb[e.id], txt: bb[e.id] && bb[e.id].t })).filter(e => {
    if (!e.r) { P.push(`element ${e.id} of ${e.owner} was not measured`); return false; }
    if (e.r.w === 0 && e.r.h === 0) { P.push(`element ${e.id} of ${e.owner} is empty`); return false; }
    return true;
  });
  const isBoxOwned = e => d.boxes.has(e.owner);
  for (const e of els) {
    if (isBoxOwned(e)) { const b = d.get(e.owner); if (!inside(e.r, rect(b), 0.5)) P.push(`text "${e.txt || e.id}" of ${e.owner} spills out of its box`); }
    else if (!inside(e.r, { x: 0, y: 0, w: d.W, h: d.H }, 0)) P.push(`label ${e.id} of ${e.owner} leaves the canvas`);
  }
  const byId = new Map(els.map(e => [e.id, e]));
  for (const e of els) if (e.in && byId.get(e.in) && !inside(e.r, byId.get(e.in).r, 0.5)) P.push(`text "${e.txt}" spills out of its pill (${e.owner})`);
  for (let i = 0; i < els.length; i++) for (let j = i + 1; j < els.length; j++) {
    if (els[i].in === els[j].id || els[j].in === els[i].id) continue;
    if (ovl(els[i].r, els[j].r, 0.5)) P.push(`"${els[i].txt || els[i].id}" (${els[i].owner}) overlaps "${els[j].txt || els[j].id}" (${els[j].owner})`);
  }
  for (const e of els) for (const s of segs) if (segRect(s, e.r, 0)) P.push(`"${e.txt || e.id}" (${e.owner}) is crossed by line ${s.owner}[${s.i}]`);
  for (const e of els) for (const b of boxes) {
    if (isBoxOwned(e)) { if (b.id === e.owner || anc(e.owner).includes(b.id)) continue; }
    else if (inside(e.r, rect(b), 0) && (b.kind === 'frame')) continue; // a label in a group's free space
    if (ovl(e.r, rect(b), 0.5)) P.push(`"${e.txt || e.id}" (${e.owner}) overlaps box ${b.id}`);
  }
  return { problems: P, stats: { boxes: boxes.length, segments: segs.length, segmentPairs: pairs, labels: els.length, edges: d.edges.length } };
}
