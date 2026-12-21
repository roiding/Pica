// Run with Node's test runner and Playwright on the module path; see README.md.
// Pica only reads the agents' CLI versions. While a version query is still
// pending, the Agents page keeps the row the reader already had; once the
// pending read finishes, the new version is painted in place. No backend:
// the API is faked here, and nothing is installed or updated.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const models = ["model-a", "model-b"].map((m) => ({ value: m, label: m }));
const agent = (id) => ({ id, name: id, path: "/test/" + id, fields: [{ key: "model", label: "model", value: "model-a", options: models }] });
const AGENTS = [agent("codex"), agent("gemini")];

function server(lang, pending) {
  let asks = 0;
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return route.fulfill({ json: { agents: AGENTS, profiles: [], settings: { lang, theme: "light" } } });
    if (url.pathname === "/api/agents/cli" && req.method() === "GET") {
      asks++;
      const first = asks === 1;
      return route.fulfill({ json: { agents: { codex: { version: first ? "0.155.1" : "0.159.0" } }, pending: first && pending } });
    }
    if (url.pathname === "/api/usage/quotas") return route.fulfill({ json: [] });
    if (url.pathname === "/api/groups") return route.fulfill({ json: { groups: [] } });
    if (url.pathname === "/api/providers") return route.fulfill({ json: { providers: [], gateway: { running: true } } });
    if (url.pathname.startsWith("/api/")) return route.fulfill({ json: {} });
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const row = (id) => `.row.agent[data-id="${id}"]`;

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": a pending CLI version query keeps the old row, then repaints it", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    const errors = [];
    t.after(async () => {
      if (errors.length) console.log(errors);
      await browser.close();
    });
    const page = await (await browser.newContext({ viewport: { width: 980, height: 520 } })).newPage();
    page.setDefaultTimeout(5000);
    page.setDefaultNavigationTimeout(60000);
    page.on("pageerror", (e) => errors.push(e.message));
    await page.route("**/*", server("en", true));
    await page.goto("http://magpie.test/");
    const version = page.locator(`${row("codex")} .ag-ver`);
    await version.waitFor();
    assert.equal(await version.textContent(), "0.155.1");
    assert.equal(await page.locator(`${row("gemini")} .ag-ver`).count(), 0, "a row with no CLI got one");
    await page.waitForFunction(() => document.querySelector('.row.agent[data-id="codex"] .ag-ver')?.textContent === "0.159.0", null, { timeout: 10000 });
    assert.equal(await page.locator(`${row("codex")} .ag-ver`).count(), 1, "the retry made another row");
    assert.equal(await page.locator(`${row("gemini")} .ag-ver`).count(), 0, "the retry made a row for an agent with no CLI");
    assert.deepEqual(errors, []);
  });
}
