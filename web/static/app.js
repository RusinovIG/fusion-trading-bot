// Navigation: the list of runs, the pages and the theme.

import { showForm, showSessionForm, showStart } from "./forms.js";
import { closeRun, showRun } from "./run.js";
import { showSuite } from "./suite.js";
import { api, fill, h, local, main, state } from "./util.js";

const nav = document.getElementById("nav"), theme = document.getElementById("theme");
let setups = [];

async function sidebar() {
  const [runs, configs] = await Promise.all([api("/api/runs"), api("/api/sessions")]);
  setups = configs;
  const item = (href, name, ...detail) => h("a", { href, title: name, "aria-current": location.hash === href && "page" }, h("b", {}, name), h("small", {}, detail));
  const sessions = runs.filter(r => r.kind === "session"), waiting = setups.filter(s => !runs.some(r => r.id === s.id));
  const suites = Object.values(Object.groupBy(runs.filter(r => r.kind === "backtest"), r => r.suite || r.id));
  fill(nav,
    h("h2", {}, "Sessions"),
    !sessions.length && !waiting.length && h("p", {}, "Compare strategies on live prices with a new session."),
    waiting.map(s => item("#/start/" + s.id, s.name, h("span", { class: "dot" }), `${s.pair} ${s.interval} · not started`)),
    sessions.map(r => item("#/run/" + r.id, r.name, h("span", { class: "dot " + state(r) }),
      `${r.pair} ${r.interval} · ${r.strategies.some(s => s.mode === "live") ? "live, " : ""}${state(r)}`)),
    suites.length > 0 && h("h2", {}, "Backtests"),
    suites.map(g => item(g.length > 1 ? "#/suite/" + g[0].suite : "#/run/" + g[0].id, g[0].name,
      `${g.length > 1 ? g.length + " datasets" : g[0].pair + " " + g[0].interval} · ${local(g[0].createdAt)}`)));
  return runs;
}

async function route() {
  closeRun();
  const hash = location.hash, [, page, id] = hash.split("/");
  try {
    const runs = await sidebar();
    if (location.hash !== hash) return; // the user has moved on
    if (page === "run") await showRun(id, setups);
    else if (page === "suite") await showSuite(id, runs);
    else if (page === "session") await showSessionForm();
    else if (page === "start") await showStart(id, runs, setups);
    else if (page === "new" || !runs.length) await showForm();
    else {
      const first = runs.find(r => r.running) ?? runs[0];
      const many = first.suite && runs.filter(r => r.suite === first.suite).length > 1;
      location.replace(many ? "#/suite/" + first.suite : "#/run/" + first.id);
      return;
    }
  } catch (err) {
    fill(main, h("div", { class: "page" }, h("h1", {}, "This page could not be loaded"), h("p", { class: "error" }, err.message)));
  }
  main.scrollTop = 0;
}

function setTheme(name) {
  document.documentElement.dataset.theme = name;
  theme.textContent = name === "dark" ? "Light" : "Dark";
  theme.setAttribute("aria-label", `Switch to the ${name === "dark" ? "light" : "dark"} theme`);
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
  const [, page, id] = location.hash.split("/");
  if (page === "start" && runs.some(r => r.id === id)) location.replace("#/run/" + id);
}, 5000);
