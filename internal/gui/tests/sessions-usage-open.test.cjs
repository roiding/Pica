// Run with Node's test runner and Playwright on the module path; see README.md.
// Usage › Sessions lists each session with its cost and where magpie routed
// it. A row is a button that unfolds its details in place (tokens and
// routing), and All sessions resets the filters within Usage. English and
// Chinese, Chromium and WebKit.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const at = (min) => new Date(Date.now() - min * 60e3).toISOString();
const sess = (agent, id, cwd, title, min, n) => ({
  agent, id, cwd, title, start: at(min + 5), last: at(min),
  models: [{ model: agent === "claude" ? "claude-opus-4" : "gpt-5", input: 1000 * n, output: 100 * n, cache_read: 500 * n, cache_write: 0, cost: 0.5 * n, priced: true }],
  input: 1000 * n, output: 100 * n, cache_read: 500 * n, cache_write: 0, cost: 0.5 * n, unpriced: 0,
  via: id === "a-12" ? [{ provider: "relay", model: "opus-x", effort: "high", calls: 3, tokens: 1300 }] : undefined,
});
const look = { claude: ["Claude Code", "claudecode-color"], codex: ["Codex", "openai"] };

function fixture() {
  const claude = [];
  for (let i = 0; i < 16; i++) claude.push(sess("claude", `a-${i}`, "/work/app", `older task ${i}`, 10 + i * 10, i + 1));
  claude.push(sess("claude", "b-1", "/work/blog", "write the post", 400, 2));
  const codex = [sess("codex", "c-1", "/work/tool", "port the parser", 5, 3)];
  return { claude, codex };
}

function serve(lang) {
  const store = fixture();
  const state = { agents: [], profiles: [], settings: { lang, theme: "light" } };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/sessions") {
      const all = [...store.codex, ...store.claude].map((s) => ({ ...s, name: look[s.agent][0], icon: look[s.agent][1] }));
      return json({ sessions: all });
    }
    if (url.pathname === "/api/sessions/stats") {
      const today = new Date().toISOString().slice(0, 10);
      const usage = [...store.claude, ...store.codex].map((s) => ({ agent: s.agent, cwd: s.cwd, model: s.models[0].model, input: s.input, output: s.output, cache_read: s.cache_read, cache_write: 0, cost: s.cost, priced: true }));
      return json({ from: today, to: today, days: [{ date: today, usage, active: [] }], agents: { claude: "Claude Code", codex: "Codex" } });
    }
    if (url.pathname === "/api/sessions/overview") return json({ count: 18, median: 5000, p90: 15000, days: [1], top: { tokens: [], cost: [], active: [] } });
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    const body = await fs.readFile(file).catch(() => null);
    await (body ? route.fulfill({ body, contentType }) : route.fulfill({ status: 404, body: "" }));
  };
}

const words = {
  en: { all: "All sessions", routed: "Routed" },
  zh: { all: "全部会话", routed: "路由到" },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    const w = words[lang];
    test(`${engine} ${lang}: Usage's session row shows its cost and routing in place`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      const page = await (await browser.newContext({ viewport: { width: 900, height: 560 }, reducedMotion: "reduce" })).newPage();
      t.after(async () => {
        if (process.env.ARTIFACT_DIR) {
          await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
          await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${lang}-sessions-usage-open.png`) });
        }
        await browser.close();
      });
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      page.on("console", (m) => { if (m.type() === "warning" && /refused/.test(m.text())) errors.push(m.text()); });
      await page.route("**/*", serve(lang));
      await page.addInitScript(() => { localStorage.setItem("magpie.usageTab", "sessions"); localStorage.setItem("magpie.sessRange", "all"); });
      await page.goto("http://magpie.test/?view=usage");

      const list = page.locator("#sessList");
      const usageRow = (title) => list.locator(".row.sess", { hasText: title });
      await usageRow("older task 12").waitFor();
      assert.equal(await usageRow("older task 12").getAttribute("role"), "button");
      assert.equal(await usageRow("older task 12").getAttribute("title"), null);
      assert.match(await usageRow("older task 12").locator(".num b").innerText(), /14\.3K/);
      assert(await page.locator("#sessListHead #sessAll").isVisible(), "All sessions beside the search");
      assert.equal((await page.locator("#sessAll").innerText()).trim(), w.all);

      await usageRow("older task 12").click();
      const item = list.locator(".sess-item.open", { hasText: "older task 12" });
      await item.waitFor();
      const det = item.locator(".sess-detail");
      await det.waitFor();
      assert.match(await det.locator(".sess-line .v").allInnerTexts().then((v) => v.join(" ")), /14\.3K/);
      assert((await det.locator(".sess-line .k").allInnerTexts()).includes(w.routed));
      assert.match(await det.innerText(), /relay\/opus-x · high/);

      await page.locator("#sessAll").click();
      await page.locator("#sessListHead .label").waitFor();
      assert.deepEqual(errors, []);
    });
  }
}
