import { Group, candleChart, color, lineChart } from "./charts.js";

const main = document.getElementById("main"), nav = document.getElementById("nav"), tip = document.getElementById("tip");

// h builds an element. Strings become text nodes, so data is never parsed as HTML.
function h(tag, props, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props ?? {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "style") Object.assign(el.style, v);
    else if (k in el && typeof v !== "string") el[k] = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  el.append(...children.flat().filter(keep));
  return el;
}

// fill replaces an element's content, leaving out what h would leave out.
const keep = c => c !== null && c !== undefined && c !== false;
const fill = (el, ...children) => el.replaceChildren(...children.flat().filter(keep));

async function api(path, body) {
  const res = await fetch(path, body && { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  const data = await res.json();
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

const number = (v, digits) => v.toLocaleString("en-US", { minimumFractionDigits: digits, maximumFractionDigits: digits });
const minus = s => s.replace("-", "−");
const percent = (v, digits = 1) => v === null || v === undefined ? "–" : minus(number(v * 100, digits)) + "%";
const signed = v => v === null || v === undefined ? "–" : (v > 0.00005 ? "+" : "") + percent(v);
// A difference between two percentages is in percentage points, not percent.
const points = v => (v > 0.00005 ? "+" : "") + minus(number(v * 100, 1)) + " pts";
const plain = (v, digits = 2) => v === null || v === undefined ? "–" : minus(number(v, digits));
const price = v => plain(v, v >= 1000 ? 0 : v >= 10 ? 2 : 5);
const tone = v => v > 0.00005 ? "pos" : v < -0.00005 ? "neg" : "";
const dates = new Intl.DateTimeFormat(undefined, { timeZone: "UTC", dateStyle: "medium" });
const times = new Intl.DateTimeFormat(undefined, { timeZone: "UTC", dateStyle: "medium", timeStyle: "short", hourCycle: "h23" });
const day = t => dates.format(t * 1000);
const moment = (t, seconds) => seconds >= 86400 ? day(t) : times.format(t * 1000);
const local = iso => new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
const quote = r => r.pair.split("-")[1];
const stale = r => r.running && Date.now() - Date.parse(r.updatedAt) > 120000;

const synthetic = () => h("span", { class: "tag" }, "Synthetic data");
const live = () => h("span", { class: "tag live" }, "Live · real money");

/* Sidebar */

let setups = [];

async function sidebar() {
  const [runs, configs] = await Promise.all([api("/api/runs"), api("/api/sessions")]);
  setups = configs;
  const waiting = setups.filter(s => !runs.some(r => r.id === s.id));
  const here = location.hash;
  const item = (href, name, detail) => h("a", { href, "aria-current": here === href && "page" }, name, h("small", {}, detail));
  const sessions = runs.filter(r => r.kind === "session");
  const suites = Object.values(Object.groupBy(runs.filter(r => r.kind === "backtest"), r => r.suite || r.id));
  nav.replaceChildren(
    h("h2", {}, "Sessions"),
    ...sessions.length || waiting.length ? [] : [h("p", { class: "sub" }, "Compare strategies on live prices with a new session.")],
    ...waiting.map(s => item("#/start/" + s.id, s.name, `${s.pair} ${s.interval} · not started`)),
    ...sessions.map(r => item("#/run/" + r.id, r.name,
      `${r.pair} ${r.interval} · ${stale(r) ? "not responding" : r.running ? "running" : "stopped"}${r.strategies.some(s => s.mode === "live") ? " · live" : ""}`)),
    ...suites.length ? [h("h2", {}, "Backtests")] : [],
    ...suites.map(g => item(g.length > 1 ? "#/suite/" + g[0].suite : "#/run/" + g[0].id, g[0].name,
      `${g.length > 1 ? g.length + " datasets" : g[0].pair + " " + g[0].interval} · ${local(g[0].createdAt)}`)),
  );
  return runs;
}

/* One comparison */

function columns(r) {
  const m = f => s => f(s.metrics);
  return [
    { name: "Return", get: m(x => x.return), show: signed, tone: true },
    { name: "vs market", get: m(x => x.return - r.market), show: points, tone: true, title: "Return minus the price change over the same period, in percentage points" },
    { name: "Per year", get: m(x => x.cagr), show: signed, title: "Annualised return, shown for periods of 90 days or more" },
    { name: "Max drawdown", get: m(x => x.maxDrawdown), show: percent, title: "Worst fall from a previous peak" },
    { name: "Sharpe", get: m(x => x.sharpe), show: plain, title: "Annualised return per unit of volatility, shown for periods of 30 days or more" },
    { name: "Trades", get: m(x => x.trades), show: v => plain(v, 0) },
    { name: "Win rate", get: m(x => x.winRate), show: v => percent(v, 0), title: "Share of sells that made a profit after fees" },
    { name: "Time invested", get: m(x => x.exposure), show: v => percent(v, 0) },
    { name: "Fees", get: m(x => x.fees), show: v => plain(v), title: "Total fees in " + quote(r) },
  ];
}

// What the user picked, kept while a running session refreshes.
let view = {};

async function showRun(id, refresh) {
  const r = await api("/api/runs/" + encodeURIComponent(id));
  r.strategies ??= [];
  // Start with the first strategy that isn't just the benchmark.
  const first = Math.max(0, r.strategies.findIndex(s => s.strategy !== "buy-and-hold"));
  if (!refresh || view.id !== id) view = { id, hidden: new Set(), pick: first, sort: null, all: false, range: null };
  view.group?.destroy();
  document.title = `${r.name} · ${r.pair}`;

  const bars = r.bars ?? [], started = bars.length > r.lead;
  const lead = Array(r.lead).fill(null);
  const base = started ? bars[r.lead].o : 1;
  const list = r.strategies.map((s, i) => ({
    ...s, i, stroke: `--s${i + 1}`, trades: s.trades ?? [],
    returns: [...lead, ...(s.equity ?? []).map(e => e / s.cash - 1)], drops: [...lead, ...(s.drawdown ?? [])],
  }));
  const group = view.group = new Group(bars.map(b => b.t), (i, e) => hover(r, list, bars, i, e));
  const lines = field => list.map(s => ({ label: s.label, stroke: s.stroke, values: s[field], get hidden() { return view.hidden.has(s.i); }, get on() { return view.pick === s.i; } }));
  const marketLine = { label: "Market", stroke: "--ink-2", dash: true, values: bars.map((b, i) => i < r.lead ? null : b.c / base - 1), get hidden() { return view.hidden.has("market"); } };
  list.market = marketLine;

  for (const s of list) {
    // Candle index of each trade, and the stretches in which something was held.
    s.at = s.trades.map(t => ({ ...t, i: indexOf(bars, t.t) }));
    s.held = [];
    let qty = 0, since = null;
    for (const t of s.at) {
      qty += t.side === "Buy" ? t.qty : -t.qty;
      const open = qty * t.price > 1e-3 * s.cash;
      if (open && since === null) since = t.i;
      if (!open && since !== null) { s.held.push([since, t.i]); since = null; }
    }
    if (since !== null) s.held.push([since, bars.length - 1]);
  }

  const pct = (v, step) => percent(v, step < 0.001 ? 2 : step < 0.01 ? 1 : 0);
  const wide = main.clientWidth > 700;
  const returns = lineChart(group, { height: 320, label: "Return over time per strategy", format: pct, labels: wide }, [marketLine, ...lines("returns")]);
  const drops = lineChart(group, { height: 150, label: "Drawdown over time per strategy", format: pct, pinTop: 0, right: 16 }, lines("drops"));
  if (wide) drops.right = returns.right;
  const candles = candleChart(group, { height: 300, label: "Price candles with trades", format: (v, step) => plain(v, Math.max(0, -Math.floor(Math.log10(step)))), right: wide ? returns.right : 16 }, bars,
    () => { const s = list[view.pick]; return s && { trades: s.at, held: s.held, stroke: s.stroke }; });

  const table = h("div", { class: "scroll" }), trades = h("section", { class: "card" }), priceNote = h("span", { class: "sub" });
  const ranges = h("div", { class: "bar" });
  const update = () => {
    table.replaceChildren(leaderboard(r, list, update));
    tradeTable(trades, r, list[view.pick], update);
    priceNote.textContent = `▲ buys and ▼ sells of ${list[view.pick]?.label}. Shaded while it holds a position.`;
    group.draw();
  };
  group.onRange = () => {
    view.range = group.zoomed() ? group.range : null;
    const n = bars.length, [a, b] = group.range;
    const preset = (name, f) => {
      const from = Math.round(n * (1 - f));
      return h("button", { type: "button", "aria-pressed": String(a === from && b === n - 1), onclick: () => group.setRange(from, n - 1) }, name);
    };
    ranges.replaceChildren(preset("Full period", 1), preset("Last half", .5), preset("Last quarter", .25), preset("Last tenth", .1),
      h("span", { class: "sub" }, n ? `${moment(bars[a].t, r.barSeconds)} to ${moment(bars[b].t, r.barSeconds)}. Drag across a chart to zoom, double-click to reset.` : ""));
  };

  const modes = r.kind === "session";
  fill(main, 
    h("h1", {}, r.name, r.synthetic && synthetic(), list.some(s => s.mode === "live") && live()),
    h("p", { class: "sub" }, `${r.pair}, ${r.interval} candles${r.description ? " · " + r.description : ""}`,
      started ? ` · ${moment(r.from, r.barSeconds)} to ${moment(r.to, r.barSeconds)} · ${number(r.barCount, 0)} candles` : ""),
    h("p", { class: "sub" }, modes
      ? `${stale(r) ? "Not responding" : r.running ? "Running" : "Stopped"}, updated ${local(r.updatedAt)} · fee ${percent(r.fee, 2)} · times in UTC`
      : `Fee ${percent(r.fee, 2)} and slippage ${percent(r.slippage, 2)} per trade · times in UTC`,
      r.suite && !modes ? [" · ", h("a", { href: "#/suite/" + r.suite }, "All datasets of this run")] : ""),
    stale(r) && h("p", { class: "note" }, "This session has stopped updating. Check the terminal it runs in."),
    modes && (!r.running || stale(r)) && command(setups.find(s => s.id === r.id)?.command, "Continue this session in a terminal:"),
    !started && h("p", { class: "note" }, `Waiting for the first ${r.interval} candle to close. The charts show the time before the start.`),
    h("section", { class: "card" }, h("header", {}, h("h2", {}, "Strategies"), h("span", { class: "sub" }, `Whole period. The market moved ${signed(r.market)}.`)), table),
    ranges,
    h("section", { class: "card" }, h("header", {}, h("h2", {}, "Return")), returns.el),
    h("section", { class: "card" }, h("header", {}, h("h2", {}, "Drawdown"), h("span", { class: "sub" }, "How far each strategy is below its previous peak")), drops.el),
    h("section", { class: "card" }, h("header", {}, h("h2", {}, r.pair + " price"), priceNote), candles.el),
    trades,
  );
  update();
  if (view.range) group.setRange(...view.range); else group.onRange();

  clearTimeout(timer);
  if (r.running) timer = setTimeout(async () => {
    // Don't pull the chart away from under the pointer.
    while (group.hover !== null && group === view.group) await new Promise(f => setTimeout(f, 500));
    if (group !== view.group || location.hash !== "#/run/" + id) return;
    const y = scrollY;
    await showRun(id, true).catch(console.error);
    scrollTo(0, y);
  }, 5000);
}
let timer;

function indexOf(bars, t) {
  let lo = 0, hi = bars.length - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (bars[mid].t <= t) lo = mid; else hi = mid - 1;
  }
  return lo;
}

function leaderboard(r, list, update) {
  const cols = columns(r), modes = r.kind === "session";
  const rows = [...list];
  if (view.sort) {
    const { get } = cols[view.sort.col];
    rows.sort((a, b) => ((get(b) ?? -Infinity) - (get(a) ?? -Infinity)) * view.sort.dir || a.i - b.i);
  }
  const toggle = (key, label) => h("input", {
    type: "checkbox", checked: !view.hidden.has(key), "aria-label": "Show " + label,
    onclick: e => e.stopPropagation(), onchange: e => { view.hidden[e.target.checked ? "delete" : "add"](key); update(); },
  });
  return h("table", {},
    h("thead", {}, h("tr", {}, h("th", {}, "Strategy"), modes && h("th", { class: "left" }, "Mode"),
      cols.map((c, i) => h("th", { title: c.title, "aria-sort": view.sort?.col === i && (view.sort.dir > 0 ? "descending" : "ascending") },
        h("button", { type: "button", onclick: () => { view.sort = { col: i, dir: view.sort?.col === i ? -view.sort.dir : 1 }; update(); } },
          c.name + (view.sort?.col === i ? (view.sort.dir > 0 ? " ↓" : " ↑") : "")))))),
    h("tbody", {},
      rows.flatMap(s => [
        h("tr", { class: "pick" + (view.hidden.has(s.i) ? " off" : ""), "aria-selected": String(view.pick === s.i), onclick: () => { view.pick = s.i; update(); } },
          h("td", {}, h("div", { class: "name" }, toggle(s.i, s.label), h("span", { class: "key", style: { background: color(s.i) } }),
            h("button", { type: "button", title: describe(s) }, s.label))),
          modes && h("td", { class: "left" }, s.mode === "live" ? h("span", { class: "tag live", style: { marginLeft: 0 } }, "Live") : "Paper"),
          cols.map(c => { const v = c.get(s); return h("td", { class: c.tone && tone(v) }, c.show(v)); })),
        s.status && h("tr", {}, h("td", { class: "status " + (s.halted ? "neg" : ""), colSpan: cols.length + 2 }, s.status)),
      ]),
      h("tr", { class: view.hidden.has("market") ? "off" : "" },
        h("td", {}, h("div", { class: "name" }, toggle("market", "market"), h("span", { class: "key dash" }), "Market, no costs")),
        modes && h("td"), h("td", { class: tone(r.market) }, signed(r.market)), h("td", { colSpan: cols.length - 1 }))));
}

const describe = s => [s.strategy, ...Object.entries(s.params ?? {}).map(([k, v]) => `${k} ${v}`)].join(", ");

function tradeTable(el, r, s, update) {
  if (!s) return fill(el);
  const all = [...s.trades].reverse(), shown = view.all ? all : all.slice(0, 100);
  fill(el,
    h("header", {}, h("h2", {}, "Trades of " + s.label), h("span", { class: "sub" }, `${describe(s)} · newest first`)),
    all.length ? h("div", { class: "scroll tall" }, h("table", {},
      h("thead", {}, h("tr", {}, ["Time (UTC)", "Side", "Price", "Quantity", `Amount (${quote(r)})`, "Fee", "Profit"].map(t => h("th", {}, t)), h("th", { class: "left" }, "Reason"))),
      h("tbody", {}, shown.map(t => h("tr", {}, h("td", {}, times.format(t.t * 1000)), h("td", {}, t.side), h("td", {}, price(t.price)), h("td", {}, plain(t.qty, 6)),
        h("td", {}, plain(t.amount)), h("td", {}, plain(t.fee)), h("td", { class: t.side === "Sell" && tone(t.pnl) }, t.side === "Sell" ? plain(t.pnl) : "–"), h("td", { class: "left" }, t.reason)))))) 
      : h("p", { class: "sub" }, "No trades yet."),
    all.length > shown.length && h("p", {}, h("button", { type: "button", onclick: () => { view.all = true; update(); } }, `Show all ${number(all.length, 0)} trades`)),
  );
}

function hover(r, list, bars, i, e) {
  if (i === null || !e) { tip.hidden = true; return; }
  const b = bars[i], row = (key, value, label) => h("div", {}, key, h("b", {}, value), h("span", {}, label));
  const lines = list.filter(s => !view.hidden.has(s.i) && s.returns[i] !== null && s.returns[i] !== undefined)
    .sort((x, y) => y.returns[i] - x.returns[i])
    .map(s => row(h("span", { class: "key", style: { background: color(s.i) } }), signed(s.returns[i]), s.label));
  if (!view.hidden.has("market") && list.market.values[i] !== null) lines.push(row(h("span", { class: "key dash" }), signed(list.market.values[i]), "Market"));
  const s = list[view.pick];
  const here = s ? s.at.filter(t => t.i === i) : [];
  tip.replaceChildren(h("p", {}, moment(b.t, r.barSeconds)), ...lines,
    h("p", { style: { margin: "4px 0 0" } }, `Open ${price(b.o)}, high ${price(b.h)}, low ${price(b.l)}, close ${price(b.c)}`),
    ...here.slice(0, 4).map(t => h("p", { style: { margin: "4px 0 0" } }, `${t.side === "Buy" ? "▲ Buy" : "▼ Sell"} at ${price(t.price)}: ${t.reason}`)));
  tip.hidden = false;
  const box = tip.getBoundingClientRect(), x = e.clientX + 16;
  tip.style.left = (x + box.width > innerWidth - 8 ? Math.max(8, e.clientX - box.width - 16) : x) + "px";
  tip.style.top = Math.max(8, Math.min(e.clientY + 16, innerHeight - box.height - 8)) + "px";
}

/* One set of strategies over several datasets */

const matrixMetrics = {
  edge: { name: "Return vs market", get: (s, r) => s.metrics.return - r.market, show: points },
  return: { name: "Return", get: s => s.metrics.return, show: signed },
  drawdown: { name: "Max drawdown", get: s => s.metrics.maxDrawdown, show: percent },
  sharpe: { name: "Sharpe", get: s => s.metrics.sharpe, show: plain },
};

async function showSuite(id, runs) {
  const group = runs.filter(r => r.suite === id).sort((a, b) => a.id < b.id ? -1 : 1);
  if (!group.length) throw new Error("not found");
  document.title = group[0].name;
  const card = h("section", { class: "card" });
  const draw = key => {
    const m = matrixMetrics[key];
    const cells = group[0].strategies.map((_, i) => group.map(r => m.get(r.strategies[i], r)));
    const top = Math.max(1e-9, ...cells.flat().map(v => Math.abs(v ?? 0)));
    card.replaceChildren(
      h("header", {}, h("h2", {}, "Strategies by dataset"), h("label", { class: "sub" }, "Show ",
        h("select", { onchange: e => draw(e.target.value) }, Object.entries(matrixMetrics).map(([k, x]) => h("option", { value: k, selected: k === key }, x.name))))),
      h("div", { class: "scroll" }, h("table", { class: "heat" },
        h("thead", {}, h("tr", {}, h("th", {}, "Strategy"), group.map(r => h("th", {}, h("a", { href: "#/run/" + r.id }, r.description || `${r.pair} ${r.interval}`))), h("th", { title: "Datasets on which the strategy returned more than the market" }, "Beat the market"))),
        h("tbody", {}, group[0].strategies.map((s, i) => h("tr", {},
          h("td", {}, h("div", { class: "name", title: describe(s) }, h("span", { class: "key", style: { background: color(i) } }), s.label)),
          group.map((r, j) => {
            const v = cells[i][j], a = Math.abs(v ?? 0) / top * 0.55;
            return h("td", { style: { background: `rgba(var(--heat-${v < 0 ? "neg" : "pos"}), ${a.toFixed(3)})` } }, h("a", { href: "#/run/" + r.id }, m.show(v)));
          }),
          h("td", {}, h("span", {}, `${group.filter(r => r.strategies[i].metrics.return > r.market).length} of ${group.length}`))))))));
  };
  draw("edge");
  fill(main, 
    h("h1", {}, group[0].name, group.some(r => r.synthetic) && synthetic()),
    h("p", { class: "sub" }, `${group[0].strategies.length} strategies on ${group.length} datasets, ${local(group[0].createdAt)}. Select a dataset to see its charts.`),
    card,
    h("p", { class: "sub", style: { marginTop: "12px" } }, "A strategy that only does well on one dataset has probably been fitted to it."));
}

/* Forms */

const field = (label, props) => {
  const input = h("input", props);
  return { input, el: h("label", { class: "field", title: props.title }, label, input) };
};

// strategyPicker is the list of strategies with their parameters.
function strategyPicker(defs, names) {
  const chosen = h("div");
  const add = name => {
    const params = h("div", { class: "grid" }), text = h("p", { class: "sub" });
    const select = h("select", { "aria-label": "Strategy", onchange: () => describeRow() }, defs.map(d => h("option", { value: d.name, selected: d.name === name }, d.name)));
    const row = h("div", { class: "strat" }, h("header", {}, select, text, h("button", { type: "button", onclick: () => { row.remove(); count(); } }, "Remove")), params);
    const describeRow = () => {
      const d = defs.find(x => x.name === select.value);
      text.textContent = d.description;
      row.fields = d.params.map(p => ({ p, ...field(p.description, { type: "number", min: String(p.min), max: String(p.max), step: p.integer ? "1" : "any", value: String(p.default), required: true }) }));
      params.replaceChildren(...row.fields.map(x => x.el));
    };
    row.read = () => ({ strategy: select.value, params: Object.fromEntries(row.fields.map(x => [x.p.name, Number(x.input.value)])) });
    describeRow();
    chosen.append(row);
    count();
  };
  const more = h("button", { type: "button", onclick: () => add("sma-cross") }, "Add strategy");
  const count = () => { more.disabled = chosen.children.length >= 8; };
  names.forEach(add);
  return {
    el: h("section", { class: "card" }, h("header", {}, h("h2", {}, "Strategies"), h("span", { class: "sub" }, "Up to 8. Add the same one twice to compare settings.")), chosen, more),
    read: () => [...chosen.children].map(r => r.read()),
  };
}

/* New backtest */

async function showForm() {
  const [datasets, defs] = await Promise.all([api("/api/datasets"), api("/api/strategies")]);
  document.title = "New backtest";
  if (!datasets.length) {
    fill(main, h("h1", {}, "New backtest"), h("p", {}, "There are no candles stored yet. Generate demo data, or download real candles with your Fusion API key:"),
      h("pre", {}, "fusionbot demo\nfusionbot fetch --pair BTC-EUR --interval 1d --since 2022-01-01"));
    return;
  }
  const f = {
    name: field("Name", { value: "My comparison", required: true, maxlength: "80" }),
    from: field("From", { type: "date" }), to: field("To", { type: "date" }),
    cash: field("Starting cash", { type: "number", min: "1", step: "any", value: "10000", required: true }),
    fee: field("Fee, %", { type: "number", min: "0", max: "9", step: "any", value: "0.25", required: true }),
    slip: field("Slippage, %", { type: "number", min: "0", max: "9", step: "any", value: "0.05", required: true, title: "How much worse than the candle's open each order fills" }),
  };
  const checks = datasets.map(d => ({ d, input: h("input", { type: "checkbox" }) }));
  checks[0].input.checked = true;

  const picker = strategyPicker(defs, ["buy-and-hold", "sma-cross", "rsi-reversion"]);
  const error = h("p", { class: "error", role: "alert" }), submit = h("button", { class: "primary" }, "Run backtest");
  fill(main, h("h1", {}, "New backtest"), h("p", { class: "sub" }, "Every strategy starts with the same cash and trades the same candles."),
    h("form", {
      onsubmit: async e => {
        e.preventDefault();
        error.textContent = "";
        submit.disabled = true;
        submit.textContent = "Running…";
        const range = { from: f.from.input.value, to: f.to.input.value };
        try {
          const res = await api("/api/backtests", {
            name: f.name.input.value, cash: Number(f.cash.input.value), fee: Number(f.fee.input.value) / 100, slippage: Number(f.slip.input.value) / 100,
            datasets: checks.filter(c => c.input.checked).map(c => ({ pair: c.d.pair, interval: c.d.interval, ...range })),
            strategies: picker.read(),
          });
          location.hash = res.ids.length > 1 ? "#/suite/" + res.suite : "#/run/" + res.ids[0];
        } catch (err) {
          error.textContent = err.message;
        } finally {
          submit.disabled = false;
          submit.textContent = "Run backtest";
        }
      },
    },
      h("section", { class: "card" }, h("header", {}, h("h2", {}, "Data")),
        checks.map(({ d, input }) => h("label", { class: "check" }, input, h("span", {}, `${d.pair} ${d.interval}`, d.synthetic && synthetic(), " ", h("span", { class: "sub" }, `${day(d.from)} to ${day(d.to)}, ${number(d.bars, 0)} candles`)))),
        h("div", { class: "grid", style: { marginTop: "10px" } }, f.from.el, f.to.el)),
      picker.el,
      h("section", { class: "card" }, h("header", {}, h("h2", {}, "Settings")), h("div", { class: "grid" }, f.name.el, f.cash.el, f.fee.el, f.slip.el)),
      h("div", { class: "bar" }, submit), error));
}

/* New session */

const intervals = ["1m", "5m", "10m", "15m", "30m", "1h", "4h", "1d"];

async function showSessionForm() {
  const [datasets, defs] = await Promise.all([api("/api/datasets"), api("/api/strategies")]);
  document.title = "New session";
  const pairs = [...new Set(["BTC-EUR", "ETH-EUR", "SOL-EUR", ...datasets.filter(d => !d.synthetic).map(d => d.pair)])];
  const f = {
    name: field("Name", { required: true, maxlength: "50", value: "Paper " + new Date().toLocaleDateString("en-GB", { day: "numeric", month: "short" }) }),
    pair: field("Pair", { required: true, value: "BTC-EUR", list: "pairs", pattern: "[A-Za-z0-9]{1,10}-[A-Za-z0-9]{1,10}", title: "For example BTC-EUR" }),
    cash: field("Starting cash per strategy", { type: "number", min: "1", step: "any", value: "1000", required: true }),
  };
  const interval = h("select", {}, intervals.map(i => h("option", { value: i, selected: i === "5m" }, i)));
  const picker = strategyPicker(defs, ["buy-and-hold", "sma-cross", "rsi-reversion", "breakout"]);
  const error = h("p", { class: "error", role: "alert" }), submit = h("button", { class: "primary" }, "Create session");
  fill(main, h("h1", {}, "New session"),
    h("p", { class: "sub" }, "Strategies run side by side on live prices. Orders are simulated from the live order book, so no money is at risk."),
    h("form", {
      onsubmit: async e => {
        e.preventDefault();
        error.textContent = "";
        submit.disabled = true;
        try {
          const s = await api("/api/sessions", {
            name: f.name.input.value, pair: f.pair.input.value.toUpperCase(), interval: interval.value,
            cash: Number(f.cash.input.value), strategies: picker.read(),
          });
          location.hash = "#/start/" + s.id;
        } catch (err) {
          error.textContent = err.message;
        } finally {
          submit.disabled = false;
        }
      },
    },
      h("section", { class: "card" }, h("header", {}, h("h2", {}, "Market")), h("datalist", { id: "pairs" }, pairs.map(p => h("option", { value: p }))),
        h("div", { class: "grid" }, f.name.el, f.pair.el, h("label", { class: "field" }, "Candle size", interval), f.cash.el),
        h("p", { class: "sub", style: { marginTop: "10px" } }, "Strategies decide once per candle. On short candles they trade more often and pay more fees.")),
      picker.el, h("div", { class: "bar" }, submit), error));
}

// command shows a shell command with a button to copy it.
function command(text, label) {
  if (!text) return null;
  const copy = h("button", { type: "button", onclick: async () => {
    try {
      await navigator.clipboard.writeText(text);
      copy.textContent = "Copied";
    } catch {
      copy.textContent = "Select and copy the text";
    }
    setTimeout(() => { copy.textContent = "Copy"; }, 2000);
  } }, "Copy");
  return h("div", { class: "command" }, h("p", {}, label), h("div", {}, h("pre", {}, text), copy));
}

// showStart explains how to start a session, and opens it once it runs.
async function showStart(id, runs) {
  if (runs.some(r => r.id === id)) { location.replace("#/run/" + id); return; }
  const s = setups.find(x => x.id === id);
  if (!s) throw new Error("not found");
  document.title = s.name;
  fill(main, h("h1", {}, s.name), h("p", { class: "sub" }, `${s.pair}, ${s.interval} candles · paper · not started`),
    h("section", { class: "card" }, h("header", {}, h("h2", {}, "Start it in a terminal"), h("span", { class: "sub" }, "Open one in the folder the dashboard was started from")),
      h("p", {}, "You need a Fusion API key. Create one on the Fusion tab of ", h("a", { href: "https://app.bitpanda.com/my-account/apikey", target: "_blank", rel: "noreferrer" }, "your Bitpanda account"), ". The Read scope is enough. The dashboard never sees the key."),
      command("read -rs FUSION_API_KEY && export FUSION_API_KEY", "1. Paste the key and press Enter. Nothing is shown while you paste."),
      command(s.command, "2. Start the session. It runs until you press Ctrl+C or close the terminal.")),
    h("p", { class: "sub", role: "status", style: { marginTop: "12px" } }, "Waiting for the session. This page opens it as soon as it runs."));
}

/* Routing */

async function route() {
  clearTimeout(timer);
  tip.hidden = true;
  const [, page, id] = location.hash.split("/");
  try {
    const runs = await sidebar();
    if (page === "run") await showRun(id);
    else if (page === "suite") await showSuite(id, runs);
    else if (page === "session") await showSessionForm();
    else if (page === "start") await showStart(id, runs);
    else if (page === "new" || !runs.length) await showForm();
    else {
      const first = runs.find(r => r.running) ?? runs[0];
      const many = first.suite && runs.filter(r => r.suite === first.suite).length > 1;
      location.replace(many ? "#/suite/" + first.suite : "#/run/" + first.id);
      return;
    }
  } catch (err) {
    fill(main, h("h1", {}, "This page could not be loaded"), h("p", { class: "error" }, err.message));
  }
  scrollTo(0, 0);
}
addEventListener("hashchange", route);
route();

// Sessions start and stop in the terminal, so keep the list current.
setInterval(async () => {
  if (document.hidden) return;
  const runs = await sidebar().catch(() => []);
  const [, page, id] = location.hash.split("/");
  if (page === "start" && runs.some(r => r.id === id)) location.replace("#/run/" + id);
}, 5000);
