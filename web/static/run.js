// One comparison: a backtest or a session.

import { Stack, paintCandles, paintLines } from "./charts.js";
import { command } from "./forms.js";
import { api, color, compact, datasetTabs, describe, fill, h, live, local, main, minute, moment, number, percent, plain, points, price, quote, signed, stale, state, synthetic, tone } from "./util.js";

let current = null;

export function closeRun() {
  clearTimeout(current?.timer);
  current?.stack.destroy();
  current = null;
}

// group holds all runs of the same backtest.
export async function showRun(id, { setups = [], group = [] }) {
  const r = await api("/api/runs/" + encodeURIComponent(id));
  current = new RunView(id, setups, group);
  current.load(r);
  fill(main, current.el);
}

const metric = f => s => f(s.metrics);
const columns = [
  { name: "Return", get: metric(m => m.return), show: signed, tone: true },
  { name: "vs market", get: (s, r) => s.metrics.return - r.market, show: points, tone: true, title: "Return minus the price change over the same period, in percentage points" },
  { name: "Per year", get: metric(m => m.cagr), show: signed, title: "Annualised return, shown for periods of 90 days or more" },
  { name: "Max drawdown", get: metric(m => m.maxDrawdown), show: percent, title: "Worst fall from a previous peak" },
  { name: "Sharpe", get: metric(m => m.sharpe), show: plain, title: "Annualised return per unit of volatility, shown for periods of 30 days or more" },
  { name: "Profit factor", get: metric(m => m.profitFactor), show: plain, title: "Profits divided by losses of all sells" },
  { name: "Win rate", get: metric(m => m.winRate), show: v => percent(v, 0), title: "Share of sells that made a profit after fees" },
  { name: "Trades", get: metric(m => m.trades), show: v => plain(v, 0) },
  { name: "Time invested", get: metric(m => m.exposure), show: v => percent(v, 0) },
  { name: "Fees", get: metric(m => m.fees), show: v => plain(v) },
];

const ranges = [["1D", 1], ["1W", 7], ["1M", 30], ["3M", 91], ["6M", 182], ["1Y", 365]];

class RunView {
  // pick is the index of the strategy in focus, or null for all of them.
  constructor(id, setups, group) {
    Object.assign(this, { id, setups, hidden: new Set(), pick: null, sort: null, tab: "compare", all: false, cells: [] });
    const legend = () => h("div", { class: "legend" });
    const share = (v, step) => percent(v, step < 0.001 ? 2 : step < 0.01 ? 1 : 0);
    const shown = field => this.list.filter(s => !this.hidden.has(s.i)).map(s => ({ values: s[field], stroke: s.stroke, on: s.i === this.pick, dim: this.pick !== null && s.i !== this.pick }));
    const returns = () => [...this.hidden.has("market") ? [] : [this.market], ...shown("returns")];
    const lines = series => ({
      extent: (a, b) => {
        let lo = 0, hi = 0;
        for (const s of series()) for (let i = a; i <= b; i++) { const v = s.values[i]; if (v !== null) { lo = Math.min(lo, v); hi = Math.max(hi, v); } }
        return [lo, hi];
      },
      paint: (p, ctx, a, b) => paintLines(this.stack, p, ctx, a, b, series()),
      tags: b => series().filter(s => s.values[b] !== null && (s.on || this.pick === null)).map(s => ({ value: s.values[b], color: s.stroke })),
      format: share, exact: v => percent(v), legend: legend(),
    });
    this.panes = [
      {
        weight: 5, legend: legend(),
        extent: (a, b) => {
          let lo = Infinity, hi = -Infinity;
          for (let i = a; i <= b; i++) { lo = Math.min(lo, this.bars[i].l); hi = Math.max(hi, this.bars[i].h); }
          return [lo - (hi - lo) * 0.14, hi]; // volume goes below
        },
        paint: (p, ctx, a, b) => paintCandles(this.stack, p, ctx, a, b, this.bars, this.focus().map(s => ({ trades: s.at, held: s.held, stroke: s.stroke }))),
        format: (v, step) => plain(v, clamp(-Math.floor(Math.log10(step)), 0, 8)),
        exact: price,
        tags: b => [{ value: this.bars[b].c, color: this.bars[b].c >= this.bars[b].o ? "--up" : "--down" }],
      },
      { weight: 3.2, ...lines(returns) },
      { weight: 2.4, ...lines(() => shown("drops")), limit: 0 },
    ];
    this.stack = new Stack(this.panes, {
      label: "Price, return and drawdown over time. Use the arrow keys to read values, plus and minus to zoom, Escape to see everything. The tables below have the numbers.",
      onHover: () => this.legends(), onRange: () => this.toolbar(),
    });
    this.quote = h("section", { class: "card quote" });
    this.notes = h("section", { class: "notes" });
    this.tools = h("div", { class: "tools" });
    this.side = h("section", { class: "side", "aria-label": "Strategies" });
    this.tabs = h("div", { class: "segments", role: "tablist" });
    this.table = h("div");
    this.el = h("div", { class: "run" }, datasetTabs(group, id), this.quote, this.notes,
      h("section", { class: "charts", "aria-label": "Charts" }, this.tools, this.stack.el), this.side,
      h("section", { class: "card book" }, h("div", { class: "tabs" }, this.tabs), this.table));
  }

  // load shows a report. A running session calls it again with newer data, which
  // keeps the zoom, the selection and everything else the user has set.
  load(r) {
    this.r = r;
    this.bars = r.bars ?? [];
    this.started = this.bars.length > r.lead;
    const lead = Array(Math.min(r.lead, this.bars.length)).fill(null), base = this.started ? this.bars[r.lead].o : 1;
    this.market = { stroke: "--ink-2", dash: true, values: this.bars.map((b, i) => i < r.lead ? null : b.c / base - 1) };
    this.list = r.strategies.map((s, i) => {
      const at = (s.trades ?? []).map(t => ({ ...t, i: indexOf(this.bars, t.t) }));
      return {
        ...s, i, at, stroke: `--s${i + 1}`, ...holding(at, s.cash, this.bars.length - 1),
        returns: [...lead, ...(s.equity ?? []).map(e => e / s.cash - 1)], drops: [...lead, ...(s.drawdown ?? [])],
      };
    });
    document.title = `${r.pair} · ${r.name}`;
    this.stack.setData(this.bars.map(b => b.t), r.barSeconds);
    this.update();

    this.wasStale = stale(r);
    this.wait();
  }
  // wait looks for news later, also when stopped: a session can be continued.
  wait() {
    clearTimeout(this.timer);
    if (this.r.kind === "session") this.timer = setTimeout(() => this.refresh(), 5000);
  }
  // focus returns the strategies whose trades are shown.
  focus() { return this.pick === null ? this.list.filter(s => !this.hidden.has(s.i)) : [this.list[this.pick]]; }
  // Picking a strategy leads to its trades, going back to all to the comparison,
  // unless tab says where to stay.
  choose(i, tab) {
    if (i !== this.pick) this.tab = tab ?? (i === null ? "compare" : "trades");
    this.pick = i;
    this.all = false;
    this.update();
  }
  async refresh() {
    let r = this.r;
    try { r = await api("/api/runs/" + encodeURIComponent(this.id)); } catch (err) { console.error(err); }
    if (current !== this) return;
    // Without news the page is left alone, so text on it can be selected.
    if (r.updatedAt !== this.r.updatedAt || stale(r) !== this.wasStale) this.load(r);
    else this.wait();
  }
  update() {
    this.header();
    this.legends();
    this.toolbar();
    this.sidebar();
    this.book();
    this.stack.draw();
  }

  header() {
    const { r, bars } = this, last = bars.at(-1), modes = r.kind === "session";
    const fact = (name, value, cls) => h("div", {}, h("dt", {}, name), h("dd", { class: cls }, value));
    const period = bars.slice(r.lead), status = state(r);
    fill(this.quote,
      h("header", {},
        h("div", {},
          h("h1", {}, r.pair, h("span", { class: "tag" }, r.interval), modes && (this.list.some(s => s.mode === "live") ? live() : h("span", { class: "tag" }, "Paper")), r.synthetic && synthetic(),
            modes && h("span", { class: "tag" }, h("span", { class: "dot " + status }), status[0].toUpperCase() + status.slice(1))),
          h("p", { class: "sub" }, r.name, r.description && ` · ${r.description}`)),
        last && h("div", { class: "last" }, price(last.c), this.started && [h("span", { class: "change " + tone(r.market) }, signed(r.market, 2)), h("span", { class: "sub" }, modes ? "since the start" : "over the period")])),
      h("dl", {},
        this.started && [
          fact("High", price(Math.max(...period.map(b => b.h)))),
          fact("Low", price(Math.min(...period.map(b => b.l)))),
          fact("Period", `${moment(r.from, r.barSeconds)} – ${moment(r.to, r.barSeconds)}`),
          fact("Candles", number(r.barCount, 0)),
        ],
        fact("Fee", percent(r.fee, 2)),
        !modes && fact("Slippage", percent(r.slippage, 2)),
        modes && fact("Last update", r.running && !stale(r) ? new Date(r.updatedAt).toLocaleTimeString("en-GB") : local(r.updatedAt), stale(r) && "warn")));
    fill(this.notes,
      modes && (!r.running || stale(r)) && this.resume(),
      !this.started && h("p", { class: "card" }, `Waiting for the first ${r.interval} candle to close. The chart shows the time before the start.`));
  }

  // resume says why nothing is happening and how to continue the session. A live
  // one gets no command to copy.
  resume() {
    const { r } = this, setup = this.setups.find(s => s.id === r.id), lost = stale(r), at = local(r.updatedAt);
    return h("div", { class: "notice" + (lost ? " alert" : "") },
      h("b", {}, lost ? `This session has stopped updating. The last update was on ${at}.` : `This session was stopped on ${at}.`),
      lost && h("p", {}, "If it still runs in a terminal, leave it: it may be waiting for the connection. If not, it was cut off, for example by a crash or a restart of the computer, and left a lock file behind."),
      setup ? command(lost ? setup.unlock + "\n" + setup.command : setup.command, lost ? "Only if it no longer runs, remove the lock file and continue:" : "To continue it, run this in a terminal:")
        : h("p", {}, "To continue it, start it again with the config file it was started with.", lost && " If that fails because of the lock file, the message names the file to delete."),
      h("p", { class: "sub" }, setup && "The terminal needs your FUSION_API_KEY. ", "The session keeps its cash, positions and trades. Candles it missed are added, but the strategies don't trade on them."));
  }

  // values are the numbers beside the strategies: at the crosshair, or the newest.
  values() {
    const i = this.stack.hover ?? this.bars.length - 1;
    if (this.when) this.when.textContent = this.stack.hover === null ? "Latest values" : this.stack.stamp(this.stack.times[i]);
    for (const { el, values, show, toned } of this.cells) {
      const v = values[i];
      el.textContent = show(v);
      el.className = toned && v ? tone(v) : "";
    }
  }
  // legends are the title bars of the charts. Strategies are named there only if
  // the list of strategies is not beside the charts.
  legends() {
    this.values();
    const { bars } = this, i = this.stack.hover ?? bars.length - 1, b = bars[i];
    if (!b) return;
    const value = (name, v, cls) => h("span", {}, name, h("i", { class: cls }, v));
    const s = this.list[this.pick], dir = b.c >= b.o ? "pos" : "neg", key = x => h("span", { class: "key", style: { background: color(x.i) } });
    const trades = this.stack.hover === null ? [] : this.focus().flatMap(x => x.at.filter(t => t.i === i).map(t => ({ ...t, x }))).slice(0, 4);
    fill(this.panes[0].legend, h("b", {}, "Price"),
      value("O", price(b.o), dir), value("H", price(b.h), dir), value("L", price(b.l), dir), value("C", price(b.c), dir), value("Vol", compact(b.v)),
      trades.length
        ? trades.map(t => h("span", { class: "note" }, key(t.x), h("i", {}, `${t.side === "Buy" ? "▲ Bought" : "▼ Sold"} at ${price(t.price)}`), t.reason))
        : h("span", { class: "note" }, s && key(s), s ? `▲ buys ▼ sells of ${s.label}, shaded while invested` : "▲ buys ▼ sells of all strategies"));
    const each = (field, show) => this.list.filter(x => !this.hidden.has(x.i)).map(x => h("span", { class: "who" + (x.i === this.pick ? " on" : "") }, key(x), x.label, h("i", {}, show(x[field][i]))));
    fill(this.panes[1].legend, h("b", {}, "Return"), h("span", { class: "note" }, "since the start, after costs"), each("returns", v => signed(v)),
      !this.hidden.has("market") && h("span", { class: "who" }, h("span", { class: "key dash" }), "Market", h("i", {}, signed(this.market.values[i]))));
    fill(this.panes[2].legend, h("b", {}, "Drawdown"), h("span", { class: "note" }, "how far below its highest value so far"), each("drops", v => percent(v)));
  }

  toolbar() {
    const { stack, r } = this, n = this.bars.length, [a, b] = stack.range;
    if (!n) return;
    const days = n * r.barSeconds / 86400, all = a <= 0 && b >= n;
    const button = (name, on, click) => h("button", { type: "button", "aria-pressed": String(on), onclick: click }, name);
    fill(this.tools, h("div", { class: "segments", role: "group", "aria-label": "Visible period" },
      ranges.filter(([, d]) => d < days * 0.95 && d * 86400 / r.barSeconds >= 8).map(([name, d]) => {
        const bars = d * 86400 / r.barSeconds, room = stack.margin(bars);
        return button(name, !all && b >= n && Math.abs(b - a - bars - room) < 1, () => stack.setRange(n - bars, n + room));
      }),
      button("All", all, () => stack.showAll())),
      h("div", { class: "segments", role: "group", "aria-label": "Zoom" },
        h("button", { type: "button", "aria-label": "Zoom out", onclick: () => stack.zoom(1.6) }, "−"),
        h("button", { type: "button", "aria-label": "Zoom in", onclick: () => stack.zoom(1 / 1.6) }, "+")),
      h("span", { class: "sub" }, `Drag to move, pinch or ${navigator.platform.startsWith("Mac") ? "⌘" : "Ctrl"} + scroll to zoom. Times in UTC.`));
  }

  // row is a strategy, or the market. Those in the list beside the charts have a
  // checkbox, those in the comparison don't leave it when clicked.
  row(s, cells, { name = s.label, list = false } = {}) {
    const key = s.i ?? "market";
    return h("tr", { class: (s.i === undefined ? "" : "pick") + (this.hidden.has(key) ? " off" : ""), "aria-selected": s.i !== undefined && String(this.pick === s.i), onclick: s.i !== undefined && (() => this.choose(s.i, list ? undefined : "compare")) },
      h("td", {}, h("div", { class: "name" },
        list && h("input", { type: "checkbox", checked: !this.hidden.has(key), "aria-label": "Show " + name, onclick: e => e.stopPropagation(), onchange: e => { this.hidden[e.target.checked ? "delete" : "add"](key); this.update(); } }),
        s.i === undefined ? h("span", { class: "key dash" }) : h("span", { class: "key", style: { background: color(s.i) } }),
        s.i === undefined ? name : h("button", { type: "button", title: describe(s) }, name), s.mode === "live" && live())),
      cells);
  }
  sidebar() {
    const { r, list } = this, s = list[this.pick], q = quote(r);
    this.cells = [];
    const cell = (values, show, toned) => { const el = h("td"); this.cells.push({ el, values, show, toned }); return el; };
    this.when = h("span", { class: "sub" });
    const facts = s && [
      ["Equity", `${plain(s.metrics.finalEquity)} ${q}`],
      ["Started with", `${plain(s.cash)} ${q}`],
      ["Position", s.position > 0 ? `${plain(s.position, 6)} ${r.pair.split("-")[0]}` : "None"],
      ...columns.map(c => { const v = c.get(s, r); return [c.name, c.show(v), c.tone && tone(v), c.title]; }),
    ];
    fill(this.side, h("section", { class: "card" },
      h("header", {}, h("h2", {}, "Strategies"), this.when),
      h("table", {}, h("thead", {}, h("tr", {}, h("th", {}, "Name"), h("th", {}, "Return"), h("th", {}, "Drawdown"))),
        h("tbody", {},
          h("tr", { class: "pick", "aria-selected": String(this.pick === null), onclick: () => this.choose(null) },
            h("td", { colSpan: 3 }, h("div", { class: "name" }, h("span", { class: "space" }), h("button", { type: "button" }, "All strategies")))),
          list.map(x => this.row(x, [cell(x.returns, v => signed(v), true), cell(x.drops, v => percent(v))], { list: true })),
          this.row({}, [cell(this.market.values, v => signed(v), true), h("td")], { name: "Market, no costs", list: true }))),
      !s && h("p", { class: "sub" }, "The values follow the crosshair. Select a strategy to focus on it: its trades, when it was invested and its details. The checkboxes hide lines.")),
      s && h("section", { class: "card" }, h("header", {}, h("h2", {}, s.label), h("span", { class: "sub" }, "Full period")), s.status && h("p", { class: s.halted ? "neg" : "warn" }, s.status),
        h("dl", { class: "stats" }, facts.flatMap(([name, v, cls, title]) => [h("dt", { title }, name), h("dd", { class: cls }, v)]),
          Object.entries(s.params ?? {}).flatMap(([k, v]) => [h("dt", {}, k.replaceAll("_", " ")), h("dd", {}, String(v))]))));
    this.values();
  }

  book() {
    const s = this.list[this.pick], tab = (id, name) => h("button", { type: "button", role: "tab", "aria-selected": String(this.tab === id), onclick: () => { this.tab = id; this.book(); } }, name);
    const count = this.focus().reduce((n, x) => n + x.at.length, 0);
    fill(this.tabs, tab("compare", "Results, full period"), tab("trades", `Trades of ${s ? s.label : "all strategies"} (${number(count, 0)})`));
    const { scrollTop, scrollLeft } = this.table;
    fill(this.table, this.tab === "trades" ? this.trades() : this.compare());
    Object.assign(this.table, { scrollTop, scrollLeft });
  }
  trades() {
    const every = this.pick === null, rows = this.focus().flatMap(s => s.at.map(t => ({ ...t, s }))).sort((x, y) => y.t - x.t);
    if (!rows.length) return h("p", { class: "empty" }, "No trades yet.");
    const shown = this.all ? rows : rows.slice(0, 200), q = quote(this.r);
    return [
      h("table", {},
        h("thead", {}, h("tr", {}, h("th", {}, "Time"), every && h("th", { class: "left" }, "Strategy"), h("th", { class: "left" }, "Side"), ["Price", "Quantity", `Amount, ${q}`, `Fee, ${q}`, `Profit, ${q}`].map(t => h("th", {}, t)), h("th", { class: "left" }, "Reason"))),
        h("tbody", {}, shown.map(t => h("tr", { class: "pick", title: "Show on the chart", onclick: () => this.locate(t.i) },
          h("td", {}, minute(t.t)), every && h("td", { class: "left" }, h("div", { class: "name" }, h("span", { class: "key", style: { background: color(t.s.i) } }), t.s.label)), h("td", { class: "left" }, t.side === "Buy" ? "▲ Buy" : "▼ Sell"), h("td", {}, price(t.price)), h("td", {}, plain(t.qty, 6)), h("td", {}, plain(t.amount)), h("td", {}, plain(t.fee)),
          h("td", { class: t.side === "Sell" && tone(t.pnl) }, t.side === "Sell" ? plain(t.pnl) : "–"), h("td", { class: "left" }, t.reason))))),
      rows.length > shown.length && h("p", { class: "empty" }, h("button", { type: "button", onclick: () => { this.all = true; this.book(); } }, `Show all ${number(rows.length, 0)} trades`)),
    ];
  }
  // locate shows a candle on the charts, which may be out of view.
  locate(i) {
    this.stack.center(i);
    this.tools.scrollIntoView({ block: "start", behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
  }
  compare() {
    const { r, sort } = this, rows = [...this.list];
    if (sort) {
      const { get } = columns[sort.col];
      rows.sort((a, b) => ((get(b, r) ?? -Infinity) - (get(a, r) ?? -Infinity)) * sort.dir || a.i - b.i);
    }
    return h("table", {},
      h("thead", {}, h("tr", {}, h("th", {}, "Strategy"), columns.map((c, i) => {
        const on = sort?.col === i;
        return h("th", { title: c.title, "aria-sort": on && (sort.dir > 0 ? "descending" : "ascending") },
          h("button", { type: "button", onclick: () => { this.sort = { col: i, dir: on ? -sort.dir : 1 }; this.book(); } }, c.name + (on ? (sort.dir > 0 ? " ↓" : " ↑") : "")));
      }))),
      h("tbody", {}, rows.map(s => this.row(s, columns.map(c => { const v = c.get(s, r); return h("td", { class: c.tone && tone(v) }, c.show(v)); })))));
  }
}

const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));

// indexOf finds the candle a time belongs to.
function indexOf(bars, t) {
  let lo = 0, hi = bars.length - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (bars[mid].t <= t) lo = mid; else hi = mid - 1;
  }
  return lo;
}

// holding returns the stretches in which something was held, and what is left.
function holding(trades, cash, last) {
  const held = [];
  let position = 0, since = null;
  for (const t of trades) {
    position += t.side === "Buy" ? t.qty : -t.qty;
    const open = position * t.price > 1e-3 * cash; // ignore rounding leftovers
    if (!open) position = 0;
    if (open && since === null) since = t.i;
    if (!open && since !== null) { held.push([since, t.i]); since = null; }
  }
  if (since !== null) held.push([since, last]);
  return { held, position };
}
