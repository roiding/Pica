// Run with Node's test runner and Playwright on the module path; see README.md.
// yyhhyyyyyy on X: Usage › Sessions sat on its loading skeleton and never
// drew. The tab's open and the window's first refresh each began a first
// read: /api/sessions and its stats twice, beside the tab's other calls.
// Here the first read is held, and asked for once while it is under way.
// A first read that failed was never asked again, by the reload or the
// timer, so the tab stayed on its skeleton: here the reload reads it.
// The API is faked.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const today = new Date().toISOString().slice(0, 10);
const at = today + "T08:00:00Z";
const session = (agent, id, name) => ({ agent, id, name, title: name + " work", cwd: "/work", start: at, last: at, models: [], input: 10, output: 1, cost: 0 });

// fake answers the API; seen counts the reads, hold has /api/sessions wait
// for a held answer, and failing has it answer 500
function fake(lang, seen, opts) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs={lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window={};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/sessions") {
      seen.sessions++;
      if (opts.failing) return route.fulfill({ status: 500, contentType: "text/plain", body: "the gateway sessions couldn't be read" });
      const body = { sessions: [session("claude", "a", "Claude Code"), session("codex", "b", "Codex")] };
      if (opts.hold) return new Promise((resolve) => opts.held.push(() => resolve(json(body))));
      return json(body);
    }
    if (url.pathname === "/api/sessions/stats") {
      seen.stats++;
      return json({ from: today, to: today, days: [], agents: { claude: "Claude Code", codex: "Codex" } });
    }
    if (url.pathname === "/api/sessions/overview") return json({ count: 2, days: [], top: { tokens: [], cost: [], active: [] } });
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const body = await fs.readFile(file).catch(() => null);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml" }[path.extname(file)];
    return body ? route.fulfill({ body, contentType }) : route.fulfill({ status: 404, body: "" });
  };
}

const wait = (ms) => new Promise((r) => setTimeout(r, ms));

async function open(t, engine, lang, width, seen, opts) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width, height: 760 } });
  page.setDefaultTimeout(8000);
  page.setDefaultNavigationTimeout(60000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route("**/*", fake(lang, seen, opts));
  await page.addInitScript(() => { localStorage.setItem("magpie.usageTab", "sessions"); localStorage.setItem("magpie.sessRange", "today"); });
  await page.goto("http://magpie.test/?view=usage");
  return { page, errors };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const [lang, width] of [["en", 1100], ["zh", 1100], ["zh-TW", 900], ["ja", 900], ["de", 420]]) {
    test(`${engine} ${lang} ${width}px: a first read under way is asked for once`, async (t) => {
      const seen = { sessions: 0, stats: 0 }, opts = { hold: true, held: [], failing: false };
      const { page, errors } = await open(t, engine, lang, width, seen, opts);
      for (let i = 0; i < 200 && !opts.held.length; i++) await wait(20);
      assert.ok(opts.held.length >= 1, "the page asked for the sessions");
      // the window's first refresh has come and gone
      await page.locator("#sessList .sess-sk").first().waitFor();
      await wait(1500);
      assert.equal(seen.sessions, 1, "the sessions were asked for again while the first read was under way");
      assert.equal(seen.stats, 1, "the stats were asked for again while the first read was under way");
      for (const answer of opts.held.splice(0)) answer();
      await page.waitForFunction(() => document.querySelectorAll("#sessList .row.sess").length === 2);
      assert.deepEqual(errors, []);
    });

    test(`${engine} ${lang} ${width}px: a first read that failed is read again by the reload`, async (t) => {
      const seen = { sessions: 0, stats: 0 }, opts = { hold: false, held: [], failing: true };
      const { page, errors } = await open(t, engine, lang, width, seen, opts);
      for (let i = 0; i < 200 && seen.sessions < 1; i++) await wait(20);
      await wait(800);
      assert.equal(await page.locator("#sessList .row.sess").count(), 0);
      opts.failing = false;
      await page.locator("#usageReload").click();
      await page.waitForFunction(() => document.querySelectorAll("#sessList .row.sess").length === 2);
      assert.deepEqual(errors, []);
    });
  }
}
