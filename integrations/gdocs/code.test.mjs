// Run with: node --test integrations/gdocs/code.test.mjs
// Loads Code.js the way Apps Script does (one global scope) with stand-ins
// for the services the tested functions touch.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

function load() {
  const store = new Map();
  const props = {
    getProperty: (k) => (store.has(k) ? store.get(k) : null),
    setProperty: (k, v) => store.set(k, String(v)),
    setProperties: (o) => Object.entries(o).forEach(([k, v]) => store.set(k, String(v))),
    deleteProperty: (k) => store.delete(k),
  };
  const context = {
    PropertiesService: {
      getDocumentProperties: () => props,
      getUserProperties: () => props,
      getScriptProperties: () => props,
    },
  };
  vm.createContext(context);
  vm.runInContext(readFileSync(new URL("./Code.js", import.meta.url), "utf8"), context);
  return { g: context, store };
}

test("document data survives chunking, including multi-byte text", () => {
  const { g, store } = load();
  const data = { version: 1, style: "apa", clusters: { c1: ["d1"] }, items: { d1: { id: "d1", title: "Ångström ".repeat(1500) } } };
  g.saveData(data);
  assert.ok(Number(store.get("technorag.data.n")) > 1, "expected several chunks");
  for (const [k, v] of store) if (k !== "technorag.data.n") assert.ok(Buffer.byteLength(v) <= 9 * 1024, `${k} over 9 KB`);
  assert.deepEqual(JSON.parse(JSON.stringify(g.loadData())), data);

  // Shrinking the data drops the chunks it no longer needs.
  g.saveData({ version: 1, style: "apa", clusters: {}, items: {} });
  assert.equal(store.get("technorag.data.n"), "1");
  assert.equal(store.has("technorag.data.1"), false);
});

test("reading order compares child indices level by level, then offset", () => {
  const { g } = load();
  const sorted = [[0, 3, 5], [0, 1, 9], [0, 3, 1], [0, 1, 0, 2]].sort(g.comparePositions_);
  assert.deepEqual(sorted, [[0, 1, 0, 2], [0, 1, 9], [0, 3, 1], [0, 3, 5]]);
});

test("italic runs are read out of citeproc HTML with entities decoded", () => {
  const { g } = load();
  const html = '<div class="csl-entry">Hu, E. (2021). <i>LoRA &amp; friends</i>. <span style="font-style:normal"><i>Proc. ICML</i></span>, 1.</div>';
  assert.deepEqual([...g.italicRuns_(html)], ["LoRA & friends", "Proc. ICML"]);
});

test("the instance address must be a bare https origin", () => {
  const { g } = load();
  assert.throws(() => g.setInstanceUrl("http://papers.example.org"));
  assert.throws(() => g.setInstanceUrl("https://papers.example.org/library"));
  // Declared with `function`, so the stub must replace the global binding.
  vm.runInContext("showSidebar = function () {}", g);
  g.setInstanceUrl("https://papers.example.org/");
  assert.equal(g.instanceUrl_(), "https://papers.example.org");
});
