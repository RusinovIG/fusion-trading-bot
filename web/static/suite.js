// One set of strategies over several datasets.

import { color, describe, fill, h, local, page, percent, plain, points, signed, synthetic } from "./util.js";

const matrixMetrics = {
  edge: { name: "Return vs market", get: (s, r) => s.metrics.return - r.market, show: points },
  return: { name: "Return", get: s => s.metrics.return, show: signed },
  drawdown: { name: "Max drawdown", get: s => s.metrics.maxDrawdown, show: percent },
  sharpe: { name: "Sharpe", get: s => s.metrics.sharpe, show: plain },
};

export async function showSuite(id, runs) {
  const group = runs.filter(r => r.suite === id).sort((a, b) => a.id < b.id ? -1 : 1);
  if (!group.length) throw new Error("not found");
  document.title = group[0].name;
  const card = h("section", { class: "panel" });
  const draw = key => {
    const m = matrixMetrics[key];
    const cells = group[0].strategies.map((_, i) => group.map(r => m.get(r.strategies[i], r)));
    const top = Math.max(1e-9, ...cells.flat().map(v => Math.abs(v ?? 0)));
    fill(card,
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
  page(
    h("h1", {}, group[0].name, group.some(r => r.synthetic) && synthetic()),
    h("p", { class: "sub" }, `${group[0].strategies.length} strategies on ${group.length} datasets, ${local(group[0].createdAt)}. Select a dataset to see its charts.`),
    card,
    h("p", { class: "sub", style: { marginTop: "12px" } }, "A strategy that only does well on one dataset has probably been fitted to it."));
}
