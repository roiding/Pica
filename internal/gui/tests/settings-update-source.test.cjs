// Run with Node's test runner and Playwright on the module path; see README.md.
// Pica's update source is its GitHub Releases only, with an optional mirror
// under Settings › About › Download source. The removed Update source menu
// (Automatic / usemagpie.ai only / GitHub only) is gone from About and
// Network, and opening the page saves nothing.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { strings } = require("./strings.cjs");

const assets = path.resolve(__dirname, "../assets");
const { I18N } = strings();
const tr = (lang, key) => {
  const s = lang === "en" ? key : I18N[lang]?.[key];
  assert.equal(typeof s, "string", `${lang} has ${JSON.stringify(key)}`);
  return s;
};
const ROW = "Download source";
const VIA_GITHUB = "Updates come from Pica's GitHub Releases, each checked against GitHub's SHA-256 digest; a mirror can stand in for GitHub where it is slow";
const USE = "Use a mirror…";

function server(lang, posts) {
  let cur = {
    theme: "light", lang, tray: "panel", currency: "usd", textSize: 100,
    proxy: "direct", proxyNow: "", proxySource: "off", pluginProxy: "", updateProxy: "", syncProxy: "",
    trayUsageEvery: 3, version: "test", dir: "/test", lanURLs: [],
    visionModels: [], imageGenModels: [], workbuddyCheckins: [],
    fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
  };
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = ${JSON.stringify({ lang, theme: "light", web: true })};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" }, fx: cur.fx });
    if (url.pathname === "/api/settings") {
      if (req.method() === "POST") {
        const body = req.postDataJSON();
        posts.push(body);
        cur = { ...cur, ...body };
      }
      return json(cur);
    }
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    return route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
    for (const width of [1100, 420]) {
      test(`${engine} ${lang} ${width}px: update source is Pica's GitHub Releases, with only an optional mirror`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const context = await browser.newContext({ viewport: { width, height: 760 }, reducedMotion: "reduce" });
        const page = await context.newPage();
        page.setDefaultTimeout(4000);
        page.setDefaultNavigationTimeout(60000);
        const posts = [], errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", server(lang, posts));
        await page.goto("http://magpie.test/?view=settings&tab=about");
        const row = page.locator("#about > .update-mirror-row");
        await row.waitFor();
        assert.equal(await row.count(), 1, "one Download source row");
        assert.equal((await row.locator(".name").innerText()).trim(), tr(lang, ROW));
        assert.equal(await page.locator("#updateSourceRow, #updateSourcePick").count(), 0, "the removed Update source menu is still drawn");
        assert.equal(await page.locator("#setPage-network #updateSourceRow, #setPage-network #updateSourcePick").count(), 0, "the removed Update source menu is on Network");
        assert.equal(await page.locator(".proto-menu").count(), 0, "an update source menu is open");
        assert.equal(await row.locator("select").count(), 0, "no native select");
        const sub = await row.locator(".sub").innerText();
        assert.ok(sub.includes(tr(lang, VIA_GITHUB)), `Download source says: ${sub}`);
        assert.ok(!sub.toLowerCase().includes("usemagpie.ai"), "Download source still names usemagpie.ai");
        assert.equal((await row.locator("code").innerText()).trim(), "github.com");
        assert.equal(await row.locator("button", { hasText: tr(lang, USE) }).count(), 1, "the optional mirror control is missing");
        assert.equal(posts.length, 0, "opening About saves no update source");
        const over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
        assert.ok(over <= 0, `the page scrolls sideways by ${over}px`);
        assert.deepEqual(errors, []);
        await context.close();
      });
    }
  }
}
