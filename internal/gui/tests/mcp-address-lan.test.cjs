// Run with Node's test runner and Playwright on the module path; see README.md.
// The gateway's own MCP server address still said 127.0.0.1 on a server
// shared over the local network. While magpie is shared, the address uses
// the network address, and a page other machines opened starts there.
// Chromium and WebKit, every language; no backend.
const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const fs = require("node:fs/promises");
const path = require("node:path");

const assets = path.resolve(__dirname, "../assets");

const LAN = "http://192.168.1.10:3999";
const MCP_PATH = "/mcp/magpie/tools";
const LANGS = ["en", "zh", "zh-TW", "ja", "de"];

function serve(lang, options) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:${!!options.web}};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: {
      lang, theme: "light", lan: !!options.lan, lanURLs: options.lan ? ["http://192.168.1.10:3999"] : [],
      gateway: "http://127.0.0.1:3999",
    } });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: {
      running: true, window: true, url: "http://127.0.0.1:3999", lan: !!options.lan,
      lanURLs: options.lan ? ["http://192.168.1.10:3999"] : [],
    } });
    if (url.pathname === "/api/plugins") return json({ bun: true, bunVersion: "1.4.2", plugins: [{ spec: "/plugins/weather-tools", named: true, tools: [{ name: "now", mcp: "weather_now" }] }], picker: false, movable: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    const body = await fs.readFile(file).catch(() => null);
    await (body ? route.fulfill({ body, contentType }) : route.fulfill({ status: 404, body: "" }));
  };
}

async function open(t, engine, lang, options) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  t.after(() => browser.close());
  const page = await (await browser.newContext({
    viewport: { width: 1100, height: 900 },
    reducedMotion: "reduce",
  })).newPage();
  page.setDefaultTimeout(6000);
  page.setDefaultNavigationTimeout(60000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route("**/*", serve(lang, options));
  await page.goto("http://magpie.test/?view=plugins");
  await page.locator("#view-plugins .pm-row").first().waitFor();
  return { page, errors };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of LANGS) {
    test(`${engine} ${lang}: a shared gateway's MCP tools address is the network address`, async (t) => {
      const { page, errors } = await open(t, engine, lang, { lan: true, web: true });
      await page.waitForFunction((p) => [...document.querySelectorAll(".pm-row .pm-tools .copy")]
        .some((b) => b.title.includes(p)), LAN + MCP_PATH);
      const copied = await page.evaluate((p) => {
        const b = [...document.querySelectorAll(".pm-row .pm-tools .copy")]
          .find((b) => b.title.includes(p));
        return b?.title || "";
      }, LAN + MCP_PATH);
      assert.ok(copied.includes(LAN + MCP_PATH), copied);
      assert.deepEqual(errors, []);
    });
  }
}
