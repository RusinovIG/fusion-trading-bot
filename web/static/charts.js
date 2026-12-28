// A stack of charts on one canvas that share a time axis, a visible range and a
// crosshair. No dependencies.

const AXIS = 76, FOOT = 22, GAP = 10, MIN_BARS = 8;
const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));

export class Stack {
  // panes: [{ weight, extent(a, b), paint(pane, ctx, a, b), format(v, step), exact(v),
  // tags(b), legend, limit }]. limit is the largest value that makes sense.
  // format labels the axis, exact a single value.
  // legend is an element for the title bar above its pane.
  constructor(panes, { label, onHover, onRange }) {
    Object.assign(this, { panes, onHover, onRange, times: [], barSeconds: 60, range: [0, 1], hover: null });
    const c = this.canvas = document.createElement("canvas");
    c.tabIndex = 0;
    c.setAttribute("role", "img");
    c.setAttribute("aria-label", label);
    this.el = document.createElement("div");
    this.el.className = "stack";
    this.el.append(c, ...panes.map(p => p.legend));
    this.resize = new ResizeObserver(() => this.draw());
    this.resize.observe(this.el);
    this.theme = new MutationObserver(() => { this.palette = null; this.draw(); });
    this.theme.observe(document.documentElement, { attributeFilter: ["data-theme"] });
    this.listen();
  }
  destroy() {
    this.resize.disconnect();
    this.theme.disconnect();
    cancelAnimationFrame(this.frame);
  }

  // setData keeps the visible range. If it reached the newest candle, it follows.
  setData(times, barSeconds) {
    const before = this.times.length, grown = times.length - before;
    const all = !before || (this.range[0] <= 0 && this.range[1] >= before), follow = this.range[1] >= before;
    this.times = times;
    this.barSeconds = barSeconds;
    if (all) this.showAll();
    else if (follow) this.setRange(this.range[0] + grown, this.range[1] + grown);
    else this.setRange(...this.range);
  }
  showAll() { this.setRange(0, this.times.length + this.margin(this.times.length)); }
  margin(bars) { return Math.max(1, bars * 0.02); }
  setRange(a, b) {
    const n = this.times.length, room = this.margin(b - a);
    const size = clamp(b - a, Math.min(MIN_BARS, n), n + this.margin(n));
    b = clamp(a + size, size, Math.max(size, n + room));
    this.range = [b - size, b];
    this.draw();
    this.onRange?.();
  }
  zoom(factor, at = this.range[1]) {
    const [a, b] = this.range;
    this.setRange(at - (at - a) * factor, at + (b - at) * factor);
  }
  center(i) {
    const size = Math.min(this.range[1] - this.range[0], 160);
    this.setRange(i - size / 2, i + size / 2);
    this.setHover(i);
  }
  setHover(i, y = null) {
    this.hover = i;
    this.hoverY = y;
    this.draw();
    this.onHover?.(i);
  }

  listen() {
    const c = this.canvas, pointers = new Map();
    let drag = null, pinch = 0;
    const local = e => { const r = c.getBoundingClientRect(); return [e.clientX - r.left, e.clientY - r.top]; };
    c.addEventListener("pointermove", e => {
      const [x, y] = local(e);
      if (pointers.has(e.pointerId)) pointers.set(e.pointerId, x);
      if (pointers.size === 2) {
        const [p, q] = [...pointers.values()], gap = Math.max(10, Math.abs(p - q));
        if (pinch) this.zoom(pinch / gap, this.at((p + q) / 2));
        pinch = gap;
        return;
      }
      if (drag) {
        const shift = (drag.x - x) / this.w * (drag.range[1] - drag.range[0]);
        if (Math.abs(drag.x - x) > 3) c.classList.add("pan");
        this.setRange(drag.range[0] + shift, drag.range[1] + shift);
      }
      this.setHover(this.index(x), y);
    });
    c.addEventListener("pointerdown", e => {
      if (e.button) return;
      c.setPointerCapture(e.pointerId);
      pointers.set(e.pointerId, local(e)[0]);
      drag = { x: local(e)[0], range: this.range };
    });
    const end = e => { pointers.delete(e.pointerId); drag = null; pinch = 0; c.classList.remove("pan"); };
    c.addEventListener("pointerup", end);
    c.addEventListener("pointercancel", end);
    c.addEventListener("pointerleave", () => this.setHover(null));
    c.addEventListener("blur", () => this.setHover(null));
    c.addEventListener("dblclick", () => this.showAll());
    c.addEventListener("wheel", e => {
      // Where the page itself scrolls, zoom needs Ctrl or a pinch.
      const scrolls = document.documentElement.scrollHeight > innerHeight + 1;
      if (scrolls && !e.ctrlKey && Math.abs(e.deltaY) >= Math.abs(e.deltaX)) return;
      e.preventDefault();
      const unit = e.deltaMode ? 20 : 1;
      if (Math.abs(e.deltaX) > Math.abs(e.deltaY)) {
        const shift = e.deltaX * unit / this.w * (this.range[1] - this.range[0]);
        this.setRange(this.range[0] + shift, this.range[1] + shift);
      } else {
        this.zoom(Math.exp(clamp(e.deltaY * unit, -120, 120) * (e.ctrlKey ? 0.01 : 0.002)), this.at(local(e)[0]));
      }
    }, { passive: false });
    c.addEventListener("keydown", e => {
      const step = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
      if (step) {
        const [a, b] = this.visible(), i = clamp((this.hover ?? b + 1) + step * (e.shiftKey ? 10 : 1), 0, this.times.length - 1);
        if (i < a || i > b) this.setRange(this.range[0] + i - (i < a ? a : b), this.range[1] + i - (i < a ? a : b));
        this.setHover(i);
      } else if (e.key === "+" || e.key === "=") this.zoom(0.8);
      else if (e.key === "-") this.zoom(1.25);
      else if (e.key === "Escape") this.showAll();
      else return;
      e.preventDefault();
    });
  }

  at(x) { return this.range[0] + x / this.w * (this.range[1] - this.range[0]); }
  index(x) { const [a, b] = this.visible(); return clamp(Math.floor(this.at(x)), a, b); }
  x(i) { return (i + 0.5 - this.range[0]) / (this.range[1] - this.range[0]) * this.w; }
  slot() { return this.w / (this.range[1] - this.range[0]); }
  visible() { return [Math.max(0, Math.floor(this.range[0])), Math.min(this.times.length - 1, Math.ceil(this.range[1]) - 1)]; }
  css(name) {
    this.palette ??= {};
    return this.palette[name] ??= getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  }

  draw() {
    cancelAnimationFrame(this.frame);
    this.frame = requestAnimationFrame(() => this.paint());
  }
  paint() {
    const c = this.canvas, dpr = devicePixelRatio || 1, W = c.clientWidth, H = c.clientHeight;
    if (!W || !H) return;
    if (c.width !== Math.round(W * dpr) || c.height !== Math.round(H * dpr)) {
      c.width = Math.round(W * dpr);
      c.height = Math.round(H * dpr);
    }
    const ctx = c.getContext("2d");
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, W, H);
    ctx.font = "11.5px system-ui, -apple-system, sans-serif";
    this.w = Math.max(50, W - AXIS);
    const [a, b] = this.visible(), space = H - FOOT - GAP * (this.panes.length - 1), total = this.panes.reduce((s, p) => s + p.weight, 0);
    const ticks = this.times.length ? this.ticks(a, b) : [];
    let top = 0;
    for (const p of this.panes) {
      // A title bar, the chart, and a gap before the next one. top and h are the chart's.
      const bar = Math.min((p.legend.offsetHeight || 18) + 8, space / this.panes.length / 2), all = Math.round(space * p.weight / total);
      Object.assign(p, { top: top + bar, h: all - bar });
      p.legend.style.top = top + 4 + "px";
      ctx.fillStyle = this.css("--raise");
      ctx.fillRect(0, top, W, bar);
      if (this.times.length) this.pane(p, ctx, a, b, ticks);
      top += all;
      ctx.fillStyle = this.css("--line");
      ctx.fillRect(this.w, p.top, 1, p.h);
      ctx.fillRect(0, top - 1, W, 1);
      if (p === this.panes.at(-1)) break;
      ctx.fillStyle = this.css("--bg");
      ctx.fillRect(0, top, W, GAP);
      top += GAP;
      ctx.fillStyle = this.css("--line");
      ctx.fillRect(0, top - 1, W, 1);
    }
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    for (const t of ticks) {
      ctx.fillStyle = this.css(t.strong ? "--ink" : "--ink-2");
      ctx.fillText(t.text, clamp(this.x(t.i), 14, this.w - 14), H - FOOT / 2);
    }
    if (this.hover !== null && this.times.length) this.cross(ctx, W, H);
  }
  pane(p, ctx, a, b, ticks) {
    let [lo, hi] = p.extent(a, b);
    if (!(hi > lo)) { const pad = Math.abs(hi) * 0.01 || 0.01; lo -= pad; hi += pad; }
    const head = 10, foot = 8; // a little air
    p.y = v => p.top + head + (hi - v) / (hi - lo) * (p.h - head - foot);
    p.value = y => hi - (y - p.top - head) / (p.h - head - foot) * (hi - lo);
    const step = p.step = niceStep((hi - lo) / Math.max(2, (p.h - head) / 42));
    const top = Math.min(p.value(p.top + 8), p.limit ?? Infinity), bottom = p.value(p.top + p.h - 8), tags = this.placeTags(p, p.tags?.(b) ?? []);
    ctx.fillStyle = this.css("--grid");
    for (const t of ticks) ctx.fillRect(Math.round(this.x(t.i)), p.top, 1, p.h);
    ctx.textAlign = "left";
    ctx.textBaseline = "middle";
    for (let k = Math.ceil(bottom / step); k * step <= top; k++) {
      const v = k * step || 0, y = Math.round(p.y(v));
      ctx.fillStyle = this.css(k === 0 ? "--tag" : "--grid");
      ctx.fillRect(0, y, this.w, 1);
      if (tags.some(t => Math.abs(t.at - y) < 15)) continue; // the tag would cover it
      ctx.fillStyle = this.css("--ink-2");
      ctx.fillText(p.format(v, step), this.w + 8, y);
    }
    ctx.save();
    ctx.beginPath();
    ctx.rect(0, p.top, this.w, p.h);
    ctx.clip();
    p.paint(p, ctx, a, b);
    ctx.restore();
    for (const t of tags) this.tag(ctx, t.at, p.exact(t.value), this.css(t.color));
  }
  // Tags label the newest visible values on the axis, moved apart if they overlap.
  placeTags(p, tags) {
    const gap = 17, lo = p.top + 9, hi = p.top + p.h - 10;
    const items = tags.map(t => ({ ...t, y: clamp(p.y(t.value), lo, hi) })).sort((s, t) => s.y - t.y);
    if (items.length * gap > p.h * 0.7) return []; // the scale matters more
    items.forEach((t, i) => { t.at = Math.max(t.y, i ? items[i - 1].at + gap : lo); });
    for (let i = items.length - 1, limit = hi; i >= 0; i--) { items[i].at = Math.min(items[i].at, limit); limit = items[i].at - gap; }
    return items;
  }
  tag(ctx, y, text, fill) {
    ctx.fillStyle = fill;
    ctx.fillRect(this.w + 1, Math.round(y) - 8, AXIS - 1, 16);
    ctx.fillStyle = readable(fill);
    ctx.textAlign = "left";
    ctx.textBaseline = "middle";
    ctx.fillText(text, this.w + 8, y);
  }
  cross(ctx, W, H) {
    const x = Math.round(this.x(this.hover));
    ctx.strokeStyle = this.css("--ink-2");
    ctx.lineWidth = 1;
    ctx.setLineDash([3, 3]);
    for (const q of this.panes) line(ctx, x + 0.5, q.top, x + 0.5, q.top + q.h);
    const p = this.hoverY !== null && this.panes.find(q => this.hoverY >= q.top && this.hoverY < q.top + q.h);
    if (p) line(ctx, 0, Math.round(this.hoverY) + 0.5, this.w, Math.round(this.hoverY) + 0.5);
    ctx.setLineDash([]);
    if (p) this.tag(ctx, this.hoverY, p.exact(p.value(this.hoverY)), this.css("--tag"));
    const text = this.stamp(this.times[this.hover]), w = ctx.measureText(text).width + 14, left = clamp(x - w / 2, 0, this.w - w);
    ctx.fillStyle = this.css("--tag");
    ctx.fillRect(left, H - FOOT + 2, w, FOOT - 4);
    ctx.fillStyle = readable(this.css("--tag"));
    ctx.textAlign = "left";
    ctx.fillText(text, left + 7, H - FOOT / 2);
  }

  // ticks are candles at which a round period begins: a month, a day, an hour.
  ticks(a, b) {
    const wanted = 78 * this.barSeconds / this.slot();
    const unit = units.find(u => u.size >= wanted) ?? units.at(-1), out = [];
    for (let i = Math.max(1, a); i <= b; i++) {
      const t = this.times[i], before = this.times[i - 1];
      if (unit.key(t) === unit.key(before)) continue;
      if (out.length && this.x(i) - this.x(out.at(-1).i) < 44) continue;
      // Name the year, month or day when it differs from the label before.
      const now = new Date(t * 1000), was = new Date((out.length ? this.times[out.at(-1).i] : before) * 1000);
      const first = !out.length && unit.size >= DAY, monthly = unit.size >= 28 * DAY;
      const newYear = now.getUTCFullYear() !== was.getUTCFullYear(), newMonth = newYear || now.getUTCMonth() !== was.getUTCMonth();
      let text = clock.format(now), strong = false;
      if (newYear) [text, strong] = [monthly ? String(now.getUTCFullYear()) : monthYear.format(now), true];
      else if (monthly) text = month.format(now);
      else if (newMonth || first) [text, strong] = [date.format(now), true];
      else if (unit.size >= DAY) text = String(now.getUTCDate());
      else if (now.getUTCDate() !== was.getUTCDate()) [text, strong] = [date.format(now), true];
      out.push({ i, text, strong });
    }
    return out;
  }
  stamp(t) { return (this.barSeconds >= DAY ? full : fullTime).format(t * 1000).replace(",", ""); }
}

const DAY = 86400;
const utc = o => new Intl.DateTimeFormat("en-GB", { timeZone: "UTC", ...o });
const month = utc({ month: "short" }), date = utc({ day: "numeric", month: "short" });
const monthYear = utc({ month: "short", year: "numeric" });
const clock = utc({ hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
const full = utc({ weekday: "short", day: "numeric", month: "short", year: "numeric" });
const fullTime = utc({ weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
const every = size => ({ size, key: t => Math.floor(t / size) });
const months = n => ({ size: n * 30 * DAY, key: t => { const d = new Date(t * 1000); return Math.floor((d.getUTCFullYear() * 12 + d.getUTCMonth()) / n); } });
const units = [...[300, 900, 1800, 3600, 7200, 14400, 21600, 43200, DAY, 2 * DAY, 4 * DAY, 7 * DAY, 14 * DAY].map(every), ...[1, 2, 3, 6, 12, 24, 60].map(months)];

const line = (ctx, x0, y0, x1, y1) => { ctx.beginPath(); ctx.moveTo(x0, y0); ctx.lineTo(x1, y1); ctx.stroke(); };

function niceStep(raw) {
  const p = 10 ** Math.floor(Math.log10(raw));
  return [1, 2, 2.5, 5, 10].map(m => m * p).find(s => s >= raw * 0.999);
}

// readable picks dark or light text for a fill.
function readable(hex) {
  const [r, g, b] = [1, 3, 5].map(i => { const c = parseInt(hex.slice(i, i + 2), 16) / 255; return c <= 0.04 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4; });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b > 0.18 ? "#0b0e12" : "#fff";
}

// paintLines draws series = [{ values, stroke, dash, on, dim }], one value per
// candle or null. The one that is on is drawn last, on top.
export function paintLines(stack, p, ctx, a, b, series) {
  ctx.lineJoin = "round";
  for (const s of [...series].sort((x, y) => !!x.on - !!y.on)) {
    ctx.strokeStyle = stack.css(s.stroke);
    ctx.lineWidth = s.on ? 2.25 : 1.4;
    ctx.globalAlpha = s.dim ? 0.4 : 1;
    ctx.setLineDash(s.dash ? [4, 3] : []);
    ctx.beginPath();
    let pen = false;
    for (let i = Math.max(0, a - 1); i <= Math.min(b + 1, s.values.length - 1); i++) {
      if (s.values[i] === null) { pen = false; continue; }
      ctx[pen ? "lineTo" : "moveTo"](stack.x(i), p.y(s.values[i]));
      pen = true;
    }
    ctx.stroke();
    ctx.setLineDash([]);
  }
  ctx.globalAlpha = 1;
}

// paintCandles draws candles over their volume, and the trades of strategies:
// [{ trades: [{ i, side }], held: [[from, to]], stroke }]. If there is just one,
// the time it holds a position is shaded.
export function paintCandles(stack, p, ctx, a, b, bars, strategies) {
  const slot = stack.slot(), body = Math.max(1, Math.min(14, Math.floor(slot * 0.72))), bottom = p.top + p.h - 1;
  if (strategies.length === 1) {
    ctx.fillStyle = stack.css(strategies[0].stroke);
    ctx.globalAlpha = 0.09;
    for (const [from, to] of strategies[0].held) {
      if (to < a || from > b) continue;
      const x = stack.x(from) - slot / 2;
      ctx.fillRect(x, p.top, stack.x(to) + slot / 2 - x, p.h);
    }
    ctx.globalAlpha = 1;
  }
  let most = 0;
  for (let i = a; i <= b; i++) most = Math.max(most, bars[i].v);
  ctx.globalAlpha = 0.3;
  for (let i = a; most && i <= b; i++) {
    const k = bars[i], height = k.v / most * p.h * 0.16;
    ctx.fillStyle = stack.css(k.c >= k.o ? "--up" : "--down");
    ctx.fillRect(stack.x(i) - body / 2, bottom - height, body, height);
  }
  ctx.globalAlpha = 1;
  if (slot < 1.6) {
    ctx.strokeStyle = stack.css("--ink");
    ctx.lineWidth = 1.2;
    ctx.beginPath();
    for (let i = a; i <= b; i++) ctx[i === a ? "moveTo" : "lineTo"](stack.x(i), p.y(bars[i].c));
    ctx.stroke();
  } else {
    for (let i = a; i <= b; i++) {
      const k = bars[i], x = Math.round(stack.x(i)), high = p.y(Math.max(k.o, k.c)), low = p.y(Math.min(k.o, k.c));
      ctx.fillStyle = stack.css(k.c >= k.o ? "--up" : "--down");
      ctx.fillRect(x, p.y(k.h), 1, Math.max(1, p.y(k.l) - p.y(k.h)));
      if (body > 1) ctx.fillRect(x - Math.floor(body / 2), high, body, Math.max(1, low - high));
    }
  }
  for (const t of strategies.flatMap(s => s.trades.map(x => ({ ...x, stroke: s.stroke })))) {
    if (t.i < a || t.i > b) continue;
    const d = t.side === "Buy" ? 1 : -1, x = stack.x(t.i);
    const y = clamp(p.y(d > 0 ? bars[t.i].l : bars[t.i].h) + 5 * d, p.top + 12, bottom - 12);
    ctx.beginPath();
    ctx.moveTo(x, y);
    ctx.lineTo(x - 5, y + 8 * d);
    ctx.lineTo(x + 5, y + 8 * d);
    ctx.closePath();
    ctx.lineJoin = "round";
    ctx.lineWidth = 3;
    ctx.strokeStyle = stack.css("--panel");
    ctx.stroke();
    ctx.fillStyle = stack.css(t.stroke);
    ctx.fill();
  }
}
