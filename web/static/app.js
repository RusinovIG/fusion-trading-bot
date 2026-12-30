// Navigation: the list of runs, the pages and the theme.

import { showForm, showSessionForm, showStart } from "./forms.js";
import { closeRun, showRun } from "./run.js";
import { showSuite } from "./suite.js";
import { api, fill, h, local, main, state } from "./util.js";

const nav = document.getElementById("nav"), theme = document.getElementById("theme");
let setups = [];
let waitingFor = null; // the session whose start page is open

// parse reads the address: #/new/backtest, #/new/session, #/session/<id>,
// #/backtest/<id> or #/backtest/<id>/<run>.
function parse() {
  const [, page, id, run] = location.hash.split("/");
  return { page, id, run };
}

async function sidebar() {
  const [runs, configs] = await Promise.all([api("/api/runs"), api("/api/sessions")]);
  setups = configs;
  const at = parse(), here = (page, id) => at.page === page && at.id === id && "page";
  const item = (page, id, name, ...detail) => h("a", { href: `#/${page}/${id}`, title: name, "aria-current": here(page, id) }, h("b", {}, name), h("small", {}, detail));
  const list = (name, page, empty, ...items) => h("section", {},
    h("header", {}, h("h2", {}, name), h("a", { class: "button", href: "#/new/" + page, "aria-label": "New " + page, "aria-current": here("new", page) }, "+ New")),
    items.flat().length ? h("div", { class: "items" }, items) : h("p", {}, empty));
  const sessions = runs.filter(r => r.kind === "session"), waiting = setups.filter(s => !runs.some(r => r.id === s.id));
  const suites = Object.values(Object.groupBy(runs.filter(r => r.kind === "backtest"), r => r.suite));
  fill(nav,
    list("Sessions", "session", "Compare strategies on live prices.",
      waiting.map(s => item("session", s.id, s.name, h("span", { class: "dot not" }), `${s.pair} ${s.interval} · not started`)),
      sessions.map(r => item("session", r.id, r.name, h("span", { class: "dot " + state(r) }),
        `${r.pair} ${r.interval} · ${r.strategies.some(s => s.mode === "live") ? "live, " : ""}${state(r)}`))),
    list("Backtests", "backtest", "Compare strategies on historical prices.",
      suites.map(g => item("backtest", g[0].suite, g[0].name, `${g.length > 1 ? g.length + " datasets" : g[0].pair + " " + g[0].interval} · ${local(g[0].createdAt)}`))));
  return runs;
}

async function route() {
  closeRun();
  const hash = location.hash, { page, id, run } = parse();
  waitingFor = null;
  try {
    const runs = await sidebar();
    if (location.hash !== hash) return; // the user has moved on
    const setup = setups.find(s => s.id === id), group = runs.filter(r => r.suite === id).sort((a, b) => a.id < b.id ? -1 : 1);
    if (page === "new" && id === "session") await showSessionForm();
    else if (page === "new" || (!page && !runs.length)) await showForm();
    else if (page === "session" && setup && !runs.some(r => r.id === id)) {
      showStart(setup);
      waitingFor = id;
    } else if (page === "session") await showRun(id, { setups });
    else if (page === "backtest" && !group.length) throw new Error("There is no such backtest.");
    else if (page === "backtest" && !run && group.length > 1) showSuite(group);
    else if (page === "backtest") await showRun(run ?? group[0].id, { group });
    else {
      const first = runs.find(r => r.running) ?? runs[0];
      if (!first) { location.replace("#/new/backtest"); return; }
      location.replace(first.kind === "session" ? "#/session/" + first.id : "#/backtest/" + first.suite);
      return;
    }
  } catch (err) {
    fill(main, h("div", { class: "page" }, h("h1", {}, "This page could not be loaded"), h("p", { class: "error" }, err.message)));
  }
  main.scrollTop = 0;
}

function setTheme(name) {
  document.documentElement.dataset.theme = name;
  theme.title = `Switch to the ${name === "dark" ? "light" : "dark"} theme`;
  theme.setAttribute("aria-label", theme.title);
}
theme.addEventListener("click", () => {
  const next = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
  localStorage.setItem("theme", next);
  setTheme(next);
});
setTheme(localStorage.getItem("theme") === "light" ? "light" : "dark");

addEventListener("hashchange", route);
route();

// Sessions start and stop in the terminal, so keep the list current.
setInterval(async () => {
  if (document.hidden) return;
  const runs = await sidebar().catch(() => []);
  if (waitingFor && runs.some(r => r.id === waitingFor)) route();
}, 5000);
