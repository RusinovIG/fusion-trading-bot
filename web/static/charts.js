// Charts on canvas, without dependencies. A Group holds what its charts share:
// the visible range of candles and the crosshair.

const LEFT = 58, TOP = 8, BOTTOM = 22;
const css = name => getComputedStyle(document.documentElement).getPropertyValue(name).trim();
const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));

export const color = i => `var(--s${i + 1})`;

export class Group {
  constructor(times, onHover) {
    this.times = times;
    this.range = [0, Math.max(0, times.length - 1)];
    this.hover = null;
    this.drag = null;
    this.charts = [];
    this.onHover = onHover;
    this.onRange = () => {};
    this.resize = new ResizeObserver(() => this.draw());
    this.scheme = matchMedia("(prefers-color-scheme: dark)");
    this.redraw = () => this.draw();
    this.scheme.addEventListener("change", this.redraw);
  }
  destroy() {
    this.resize.disconnect();
    this.scheme.removeEventListener("change", this.redraw);
  }
  setRange(a, b) {
    const last = this.times.length - 1;
    this.range = [clamp(Math.min(a, b), 0, last), clamp(Math.max(a, b), 0, last)];
    this.draw();
    this.onRange();
  }
  setHover(i, event) {
    this.hover = i;
    this.draw();
    this.onHover(i, event);
  }
  draw() {
    cancelAnimationFrame(this.frame);
    this.frame = requestAnimationFrame(() => this.charts.forEach(c => c.draw()));
  }
  zoomed() { return this.range[0] > 0 || this.range[1] < this.times.length - 1; }
}

export class Chart {
  // options: height, right (margin), label, extent(a, b) -> [min, max],
  // format(v), paint(chart, ctx)
  constructor(group, options) {
    Object.assign(this, { right: 16 }, options, { group });
    const el = this.el = document.createElement("canvas");
    el.className = "chart";
    el.style.height = this.height + "px";
    el.tabIndex = 0;
    el.setAttribute("role", "img");
    el.setAttribute("aria-label", this.label + ". Use the arrow keys to read values. The table has the totals.");
    group.charts.push(this);
    group.resize.observe(el);
    this.listen();
  }
  listen() {
    const g = this.group, el = this.el;
    el.addEventListener("pointermove", e => {
      if (g.drag) g.drag[1] = this.index(e);
      g.setHover(this.index(e), e);
    });
    el.addEventListener("pointerleave", () => { if (!g.drag) g.setHover(null); });
    el.addEventListener("pointerdown", e => {
      if (e.pointerType !== "mouse" || e.button) return;
      el.setPointerCapture(e.pointerId);
      g.drag = [this.index(e), this.index(e)];
    });
    el.addEventListener("pointerup", () => {
      const d = g.drag;
      g.drag = null;
      if (d && Math.abs(d[1] - d[0]) >= 3) g.setRange(...d); else g.draw();
    });
    el.addEventListener("pointercancel", () => { g.drag = null; g.setHover(null); });
    el.addEventListener("dblclick", () => g.setRange(0, Infinity));
    el.addEventListener("blur", () => g.setHover(null));
    el.addEventListener("keydown", e => {
      const step = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
      if (e.key === "Escape") g.setRange(0, Infinity);
      if (!step) return;
      e.preventDefault();
      const i = clamp((g.hover ?? g.range[1] + 1) + step * (e.shiftKey ? 10 : 1), ...g.range);
      const box = el.getBoundingClientRect();
      g.setHover(i, { clientX: box.left + this.x(i), clientY: box.top + 20 });
    });
  }
  index(e) {
    const [a, b] = this.group.range;
    const f = (e.clientX - this.el.getBoundingClientRect().left - LEFT) / this.w;
    return clamp(a + Math.floor(f * (b - a + 1)), a, b);
  }
  x(i) {
    const [a, b] = this.group.range;
    return LEFT + (i - a + 0.5) / (b - a + 1) * this.w;
  }
  y(v) { return TOP + (this.max - v) / (this.max - this.min) * this.h; }

  draw() {
    const el = this.el, dpr = devicePixelRatio || 1, W = el.clientWidth;
    if (!W || !this.group.times.length) return;
    if (el.width !== Math.round(W * dpr) || el.height !== Math.round(this.height * dpr)) {
      el.width = Math.round(W * dpr);
      el.height = Math.round(this.height * dpr);
    }
    const ctx = el.getContext("2d");
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, W, this.height);
    ctx.font = "12px system-ui, -apple-system, sans-serif";
    this.w = Math.max(40, W - LEFT - this.right);
    this.h = this.height - TOP - BOTTOM;
    const [a, b] = this.group.range;
    let [lo, hi] = this.extent(a, b);
    if (!(hi > lo)) { const pad = Math.abs(hi) * 0.01 || 0.01; lo -= pad; hi += pad; }
    const pad = (hi - lo) * 0.05;
    this.min = lo - pad;
    this.max = this.pinTop ?? hi + pad;
    this.axes(ctx, a, b);
    ctx.save();
    ctx.beginPath();
    ctx.rect(LEFT, 0, this.w, this.height - BOTTOM + 2);
    ctx.clip();
    this.paint(this, ctx, a, b);
    this.cross(ctx);
    ctx.restore();
    this.after?.(this, ctx, a, b);
  }
  axes(ctx, a, b) {
    ctx.lineWidth = 1;
    ctx.fillStyle = css("--ink-2");
    ctx.textAlign = "right";
    ctx.textBaseline = "middle";
    const step = niceStep((this.max - this.min) / Math.max(2, this.h / 48));
    for (let v = Math.ceil(this.min / step) * step; v <= this.max + step * 1e-6; v += step) {
      const y = Math.round(this.y(v)) + 0.5;
      const zero = Math.abs(v) < step * 1e-6;
      ctx.strokeStyle = css(zero && this.min < 0 ? "--ink-2" : "--grid");
      ctx.globalAlpha = zero ? 0.6 : 1;
      line(ctx, LEFT, y, LEFT + this.w, y);
      ctx.globalAlpha = 1;
      ctx.fillText(this.format(zero ? 0 : v, step), LEFT - 8, y);
    }
    // Time labels where a new day, month or year begins, or evenly for short ranges.
    const t = this.group.times, span = t[b] - t[a], n = Math.max(2, Math.floor(this.w / 100));
    ctx.textBaseline = "top";
    ctx.textAlign = "center";
    const count = Math.min(n, b - a + 1);
    for (let k = 0; k < count; k++) {
      const i = Math.round(a + (k + 0.5) * (b - a + 1) / count - 0.5);
      ctx.fillText(tick(t[i], span), clamp(this.x(i), LEFT + 24, LEFT + this.w - 24), this.height - BOTTOM + 7);
    }
  }
  cross(ctx) {
    const g = this.group;
    if (g.drag && g.drag[0] !== g.drag[1]) {
      ctx.fillStyle = css("--ink");
      ctx.globalAlpha = 0.08;
      const x0 = this.x(g.drag[0]), x1 = this.x(g.drag[1]);
      ctx.fillRect(Math.min(x0, x1), TOP, Math.abs(x1 - x0), this.h);
      ctx.globalAlpha = 1;
    }
    if (g.hover === null || g.hover < g.range[0] || g.hover > g.range[1]) return;
    const x = Math.round(this.x(g.hover)) + 0.5;
    ctx.strokeStyle = css("--ink-2");
    ctx.lineWidth = 1;
    line(ctx, x, TOP, x, TOP + this.h);
  }
}

const line = (ctx, x0, y0, x1, y1) => { ctx.beginPath(); ctx.moveTo(x0, y0); ctx.lineTo(x1, y1); ctx.stroke(); };

function niceStep(raw) {
  const p = 10 ** Math.floor(Math.log10(raw));
  return [1, 2, 2.5, 5, 10].map(m => m * p).find(s => s >= raw * 0.999);
}

const fmt = o => new Intl.DateTimeFormat(undefined, { timeZone: "UTC", ...o });
const tickLong = fmt({ month: "short", year: "numeric" });
const tickDay = fmt({ day: "numeric", month: "short" });
const tickTime = fmt({ day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
const tick = (t, span) => (span > 200 * 86400 ? tickLong : span > 5 * 86400 ? tickDay : tickTime).format(t * 1000);

// Lines: series = [{ values, stroke (css variable), dash, label }], one value
// per candle or null.
export function lineChart(group, options, series) {
  const visible = () => series.filter(s => !s.hidden);
  return new Chart(group, {
    ...options,
    right: options.labels ? 150 : 16,
    extent(a, b) {
      let lo = 0, hi = 0;
      for (const s of visible()) for (let i = a; i <= b; i++) {
        const v = s.values[i];
        if (v !== null) { if (v < lo) lo = v; if (v > hi) hi = v; }
      }
      return [lo, hi];
    },
    paint(c, ctx, a, b) {
      ctx.lineJoin = "round";
      // The strategy picked in the table is drawn last, on top.
      for (const s of visible().sort((x, y) => !!x.on - !!y.on)) {
        ctx.strokeStyle = css(s.stroke);
        ctx.lineWidth = s.on ? 2.5 : 1.75;
        ctx.setLineDash(s.dash ? [5, 4] : []);
        ctx.beginPath();
        let pen = false;
        for (let i = a; i <= b; i++) {
          if (s.values[i] === null) { pen = false; continue; }
          ctx[pen ? "lineTo" : "moveTo"](c.x(i), c.y(s.values[i]));
          pen = true;
        }
        ctx.stroke();
        ctx.setLineDash([]);
        const h = group.hover;
        if (h !== null && s.values[h] !== null) dot(ctx, c.x(h), c.y(s.values[h]), 4, css(s.stroke));
      }
    },
    after(c, ctx, a, b) {
      if (!options.labels) return;
      const items = visible().filter(s => s.values[b] !== null).map(s => ({ s, y: c.y(s.values[b]) })).sort((p, q) => p.y - q.y);
      const gap = 15, bottom = c.height - BOTTOM;
      items.forEach((it, i) => { it.at = Math.max(it.y, i ? items[i - 1].at + gap : TOP + 4); });
      for (let i = items.length - 1, limit = bottom; i >= 0; i--, limit -= gap) items[i].at = Math.min(items[i].at, limit);
      const x = LEFT + c.w;
      ctx.textAlign = "left";
      ctx.textBaseline = "middle";
      for (const { s, y, at } of items) {
        ctx.strokeStyle = css(s.stroke);
        ctx.lineWidth = 1;
        line(ctx, x + 2, y, x + 12, at);
        ctx.fillStyle = css("--ink");
        ctx.fillText(ellipsis(ctx, s.label, c.right - 20), x + 16, at);
      }
    },
  });
}

function ellipsis(ctx, text, width) {
  if (ctx.measureText(text).width <= width) return text;
  while (text && ctx.measureText(text + "…").width > width) text = text.slice(0, -1);
  return text.trimEnd() + "…";
}

function dot(ctx, x, y, r, fill) {
  ctx.beginPath();
  ctx.arc(x, y, r, 0, 7);
  ctx.fillStyle = fill;
  ctx.fill();
  ctx.strokeStyle = css("--surface");
  ctx.lineWidth = 2;
  ctx.stroke();
}

// Candles with the trades and holding periods of one strategy.
// picked() -> { trades: [{ i, side }], held: [[from, to]], stroke } or null.
export function candleChart(group, options, bars, picked) {
  return new Chart(group, {
    ...options,
    extent(a, b) {
      let lo = Infinity, hi = -Infinity;
      for (let i = a; i <= b; i++) { lo = Math.min(lo, bars[i].l); hi = Math.max(hi, bars[i].h); }
      return [lo - (hi - lo) * 0.04, hi + (hi - lo) * 0.04];
    },
    paint(c, ctx, a, b) {
      const p = picked(), slot = c.w / (b - a + 1);
      if (p) {
        ctx.fillStyle = css(p.stroke);
        ctx.globalAlpha = 0.1;
        for (const [from, to] of p.held) {
          if (to < a || from > b) continue;
          const x0 = c.x(Math.max(from, a)) - slot / 2;
          ctx.fillRect(x0, TOP, c.x(Math.min(to, b)) + slot / 2 - x0, c.h);
        }
        ctx.globalAlpha = 1;
      }
      if (slot < 2) {
        ctx.strokeStyle = css("--ink-2");
        ctx.lineWidth = 1.25;
        ctx.beginPath();
        for (let i = a; i <= b; i++) ctx[i === a ? "moveTo" : "lineTo"](c.x(i), c.y(bars[i].c));
        ctx.stroke();
      } else {
        const body = Math.max(1, Math.min(12, slot * 0.7));
        for (let i = a; i <= b; i++) {
          const k = bars[i], x = c.x(i), y0 = c.y(Math.max(k.o, k.c)), y1 = c.y(Math.min(k.o, k.c));
          ctx.fillStyle = css(k.c >= k.o ? "--up" : "--down");
          ctx.fillRect(x - 0.5, c.y(k.h), 1, Math.max(1, c.y(k.l) - c.y(k.h)));
          ctx.fillRect(x - body / 2, y0, body, Math.max(1, y1 - y0));
        }
      }
      if (!p) return;
      for (const t of p.trades) {
        if (t.i < a || t.i > b) continue;
        const buy = t.side === "Buy", x = c.x(t.i), d = buy ? 1 : -1;
        const y = clamp(c.y(buy ? bars[t.i].l : bars[t.i].h) + 5 * d, TOP + 10, TOP + c.h - 10);
        ctx.beginPath();
        ctx.moveTo(x, y);
        ctx.lineTo(x - 5.5, y + 9 * d);
        ctx.lineTo(x + 5.5, y + 9 * d);
        ctx.closePath();
        ctx.lineWidth = 2.5;
        ctx.lineJoin = "round";
        ctx.strokeStyle = css("--surface");
        ctx.stroke();
        ctx.fillStyle = css(p.stroke);
        ctx.fill();
      }
    },
  });
}
