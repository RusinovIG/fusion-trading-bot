// The pages that set up backtests and sessions.

import { api, day, h, number, page, panel, synthetic } from "./util.js";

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
    el: panel("Strategies", "Up to 8. Add the same one twice to compare settings.", chosen, more),
    read: () => [...chosen.children].map(r => r.read()),
  };
}

/* New backtest */

export async function showForm() {
  const [datasets, defs] = await Promise.all([api("/api/datasets"), api("/api/strategies")]);
  document.title = "New backtest";
  if (!datasets.length) {
    page(h("h1", {}, "New backtest"), h("p", {}, "There are no candles stored yet. Generate demo data, or download real candles with your Fusion API key:"),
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
  page(h("h1", {}, "New backtest"), h("p", { class: "sub" }, "Every strategy starts with the same cash and trades the same candles."),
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
      panel("Data", null,
        checks.map(({ d, input }) => h("label", { class: "check" }, input, h("span", {}, `${d.pair} ${d.interval}`, d.synthetic && synthetic(), " ", h("span", { class: "sub" }, `${day(d.from)} to ${day(d.to)}, ${number(d.bars, 0)} candles`)))),
        h("div", { class: "grid", style: { marginTop: "10px" } }, f.from.el, f.to.el)),
      picker.el,
      panel("Settings", null, h("div", { class: "grid" }, f.name.el, f.cash.el, f.fee.el, f.slip.el)),
      h("div", { class: "actions" }, submit), error));
}

/* New session */

const intervals = ["1m", "5m", "10m", "15m", "30m", "1h", "4h", "1d"];

export async function showSessionForm() {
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
  page(h("h1", {}, "New session"),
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
      panel("Market", null, h("datalist", { id: "pairs" }, pairs.map(p => h("option", { value: p }))),
        h("div", { class: "grid" }, f.name.el, f.pair.el, h("label", { class: "field" }, "Candle size", interval), f.cash.el),
        h("p", { class: "sub", style: { marginTop: "10px" } }, "Strategies decide once per candle. On short candles they trade more often and pay more fees.")),
      picker.el, h("div", { class: "actions" }, submit), error));
}

// command shows a shell command with a button to copy it.
export function command(text, label) {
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
export async function showStart(id, runs, setups) {
  if (runs.some(r => r.id === id)) { location.replace("#/run/" + id); return; }
  const s = setups.find(x => x.id === id);
  if (!s) throw new Error("not found");
  document.title = s.name;
  page(h("h1", {}, s.name), h("p", { class: "sub" }, `${s.pair}, ${s.interval} candles · paper · not started`),
    panel("Start it in a terminal", "Open one in the folder the dashboard was started from",
      h("p", {}, "You need a Fusion API key. Create one on the Fusion tab of ", h("a", { href: "https://app.bitpanda.com/my-account/apikey", target: "_blank", rel: "noreferrer" }, "your Bitpanda account"), ". The Read scope is enough. The dashboard never sees the key."),
      command("read -rs FUSION_API_KEY && export FUSION_API_KEY", "1. Paste the key and press Enter. Nothing is shown while you paste."),
      command(s.command, "2. Start the session. It runs until you press Ctrl+C or close the terminal.")),
    h("p", { class: "sub", role: "status", style: { marginTop: "12px" } }, "Waiting for the session. This page opens it as soon as it runs."));
}
