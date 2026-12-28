// Small helpers shared by all pages.

export const main = document.getElementById("main");

const present = c => c !== null && c !== undefined && c !== false;

// h builds an element. Strings become text nodes, so data is never parsed as HTML.
export function h(tag, props, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props ?? {})) {
    if (!present(v)) continue;
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "style") Object.assign(el.style, v);
    else if (k in el && typeof v !== "string") el[k] = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  el.append(...children.flat(3).filter(present));
  return el;
}

// fill replaces an element's content, leaving out what h would leave out.
export const fill = (el, ...children) => el.replaceChildren(...children.flat(3).filter(present));

// page shows a scrolling page, panel a titled box on it.
export const page = (...children) => fill(main, h("div", { class: "page" }, children));
export const panel = (title, note, ...body) => h("section", { class: "panel" },
  h("header", {}, h("h2", {}, title), typeof note === "string" ? h("span", { class: "sub" }, note) : note), h("div", { class: "body" }, body));

// Every backtest has one address, whether it covers one dataset or several.
export const backtestLink = (suite, run) => "#/backtest/" + suite + (run ? "/" + run : "");

// datasetTabs leads from any part of a backtest to its other parts. One with a
// single dataset has no parts.
export const datasetTabs = (group, active) => group.length > 1 && h("nav", { class: "sets", "aria-label": "Datasets" },
  h("a", { href: backtestLink(group[0].suite), "aria-current": !active && "page" }, "Summary"),
  group.map(r => h("a", { href: backtestLink(r.suite, r.id), "aria-current": r.id === active && "page" }, datasetName(r))));
export const datasetName = r => `${r.pair} ${r.interval}${r.description ? " · " + r.description : ""}`;

export async function api(path, body) {
  const res = await fetch(path, body && { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  const data = await res.json();
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

const none = v => v === null || v === undefined;
const minus = s => s.replace(/^-(?=[0.]+$)/, "").replace("-", "−"); // no minus for what rounds to zero
export const number = (v, digits) => v.toLocaleString("en-US", { minimumFractionDigits: digits, maximumFractionDigits: digits });
export const plain = (v, digits = 2) => none(v) ? "–" : minus(number(v, digits));
export const percent = (v, digits = 1) => none(v) ? "–" : minus(number(v * 100, digits)) + "%";
const plus = v => v > 0.00005 ? "+" : "";
export const signed = (v, digits = 1) => none(v) ? "–" : plus(v) + percent(v, digits);
// A difference between two percentages is in percentage points, not percent.
export const points = v => plus(v) + minus(number(v * 100, 1)) + " pts";
export const price = v => plain(v, v >= 10000 ? 0 : v >= 10 ? 2 : 5);
export const tone = v => v > 0.00005 ? "pos" : v < -0.00005 ? "neg" : "";
export const compact = v => v.toLocaleString("en-US", { notation: "compact", maximumFractionDigits: 1 });

const utc = o => new Intl.DateTimeFormat("en-GB", { timeZone: "UTC", ...o });
const dates = utc({ day: "2-digit", month: "short", year: "numeric" });
const times = utc({ day: "2-digit", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
export const day = t => dates.format(t * 1000);
export const minute = t => times.format(t * 1000).replace(",", "");
export const moment = (t, barSeconds) => barSeconds >= 86400 ? day(t) : minute(t);
export const local = iso => new Date(iso).toLocaleString("en-GB", { day: "2-digit", month: "short", hour: "2-digit", minute: "2-digit" });

export const color = i => `var(--s${i + 1})`;
export const describe = s => [s.strategy, ...Object.entries(s.params ?? {}).map(([k, v]) => `${k} ${v}`)].join(", ");
export const quote = r => r.pair.split("-")[1];
export const stale = r => r.running && Date.now() - Date.parse(r.updatedAt) > 120000;
export const state = r => stale(r) ? "not responding" : r.running ? "running" : "stopped";
export const synthetic = () => h("span", { class: "tag" }, "Synthetic");
export const live = () => h("span", { class: "tag live" }, "Live");
