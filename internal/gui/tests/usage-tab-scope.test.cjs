// Run with Node's test runner and Playwright on the module path; see README.md.
// The Usage page's tabs state their current Pica scope: Usage counts gateway
// and plugin-reported requests, Requests lists those sources, and Sessions
// groups gateway requests by session ID without reading conversation history.
// In every language, Chromium and WebKit, wide and narrow; no backend, the
// API is faked. MAGPIE_ASSETS selects older assets to see it fail.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.resolve(__dirname, "../assets"));
const tot = (calls, tokens, cost) => ({ calls, errors: 0, input: tokens * 0.2, output: tokens * 0.1, cache_write: 0, cache_read: tokens * 0.7, cost });

function ledger(q) {
  return {
    period: q.get("period") || "today", rows: [], offset: 0, total: 0, ...tot(25, 1e7, 10), reasoning: 0, unpriced: 0,
    bucket: "hour", series: [], by: { provider: [], agent: [], model: [] }, agents: [], providers: [],
    through: tot(13, 4e6, 4),
  };
}

function server(lang, width, { calls = 13 } = {}) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"${width < 600 ? "dark" : "light"}",web:false};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang }, fx: { rate: 7.2, at: new Date().toISOString() } });
    if (url.pathname === "/api/usage/requests") return json(ledger(url.searchParams));
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/usage") return json({ ...tot(calls, calls * 3e5, calls * 0.3), reasoning: 0, unpriced: 0, bucket: "hour", series: [], agents: [], models: [], path: "~/.config/magpie/usage.jsonl" });
    if (url.pathname === "/api/sessions") return json({ sessions: [] });
    if (url.pathname === "/api/sessions/stats") return json({ from: "", to: "", days: [], keys: [], agents: {} });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    const body = await fs.readFile(file).catch(() => null);
    return body ? route.fulfill({ body, contentType }) : route.fulfill({ status: 404, body: "" });
  };
}

// what each tab says it counts
const L = {
  en: {
    usage: "Only gateway requests and plugin-reported requests are counted. Local rejections are excluded from totals.",
    requests: "Gateway and plugin-reported requests are listed; local rejections are excluded from totals.",
    sessions: "This view groups Pica gateway requests by session ID; it does not read conversation history.",
  },
  zh: {
    usage: "只统计经网关处理和由插件上报的请求。本地拒绝的请求不计入汇总。",
    requests: "列出经网关处理和由插件上报的请求；本地拒绝的请求不计入汇总。",
    sessions: "此页按会话 ID 汇总经过 Pica 网关的请求，不读取客户端对话历史。",
  },
  "zh-TW": {
    usage: "只統計經閘道處理和由外掛回報的請求。本機拒絕的請求不計入彙總。",
    requests: "列出經閘道處理和由外掛回報的請求；本機拒絕的請求不計入彙總。",
    sessions: "此頁按會話 ID 彙總經過 Pica 閘道的請求，不讀取用戶端對話歷史。",
  },
  ja: {
    usage: "ゲートウェイ経由のリクエストとプラグインから報告されたリクエストのみを集計します。ローカルで拒否されたものは合計に含みません。",
    requests: "ゲートウェイ経由とプラグインから報告されたリクエストを表示します。ローカルで拒否されたリクエストは合計に含みません。",
    sessions: "この画面では Pica ゲートウェイ経由のリクエストをセッション ID ごとに集計します。会話履歴は読み取りません。",
  },
  de: {
    usage: "Gezählt werden nur Anfragen über das Gateway und von Plugins gemeldete Anfragen. Lokal abgelehnte Anfragen sind nicht in den Summen enthalten.",
    requests: "Aufgeführt werden Gateway-Anfragen und von Plugins gemeldete Anfragen; lokal abgelehnte Anfragen sind nicht in den Summen enthalten.",
    sessions: "Diese Ansicht gruppiert über das Pica-Gateway geleitete Anfragen nach Sitzungs-ID; Gesprächsverläufe werden nicht gelesen.",
  },
};
const LANGS = process.env.LANGS ? process.env.LANGS.split(",") : Object.keys(L);
const WIDTHS = process.env.WIDTHS ? process.env.WIDTHS.split(",").map(Number) : [1180, 420];

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": each Usage tab says what it counts", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const shots = process.env.ARTIFACT_DIR;
    if (shots) await fs.mkdir(shots, { recursive: true });

    const open = async (lang, width, opts) => {
      const errors = [];
      const context = await browser.newContext({ viewport: { width, height: 800 }, reducedMotion: "reduce" });
      t.after(() => context.close());
      const p = await context.newPage();
      p.setDefaultTimeout(5000);
      p.setDefaultNavigationTimeout(60000);
      p.on("pageerror", (e) => errors.push(e.message));
      await p.route("**/*", server(lang, width, opts));
      await p.goto("http://magpie.test/");
      await p.locator('[data-view="usage"]').first().click();
      await p.locator("#usagePane:not([hidden]) #stats .kpi:not(.loading-kpi), #usagePane:not([hidden]) #stats.empty").first().waitFor();
      return { p, errors };
    };
    const tab = (p, n) => p.locator(":is(#usageTab .opt, .nav-s):visible").nth(n).click();
    const text = (p, sel) => p.locator(sel).evaluate((e) => e.textContent.replace(/\s+/g, " ").trim());
    const fits = (p, sel) => p.locator(sel).evaluate((e) => {
      const r = e.getBoundingClientRect();
      return document.documentElement.scrollWidth <= innerWidth + 1 && r.left >= -1 && r.right <= innerWidth + 1 && e.scrollWidth <= e.clientWidth + 1;
    });
    for (const lang of LANGS) {
      const w = L[lang];
      for (const width of WIDTHS) {
        await t.test(`${lang} at ${width}`, async () => {
          const { p, errors } = await open(lang, width);

          // the Overview: what it counts, over its figures
          const scope = p.locator("#usageScope");
          await scope.waitFor();
          assert.equal(await text(p, "#usageScope"), w.usage);
          assert.equal(await scope.locator("button").count(), 0, "no link to native history calls");
          assert(await fits(p, "#usageScope"), "the note wraps inside the window");
          const before = await scope.evaluate((s) => s.compareDocumentPosition(document.querySelector("#stats")) & Node.DOCUMENT_POSITION_FOLLOWING);
          assert(before, "said over the figures");
          if (shots) await p.screenshot({ clip: await p.locator("#usagePane").boundingBox().then((b) => ({ ...b, height: Math.min(b.height, 320) })), path: path.join(shots, `scope-usage-${engine}-${lang}-${width}.png`) });

          await tab(p, 1);
          await p.locator("#ledgerPane:not([hidden])").waitFor();
          assert.equal(await text(p, "#ledScope"), w.requests);
          assert(await fits(p, "#ledScope"));
          if (shots) await p.screenshot({ path: path.join(shots, `scope-requests-${engine}-${lang}-${width}.png`) });

          // the Sessions view groups gateway requests by ID, not transcripts
          await tab(p, 2);
          const sess = p.locator("#sessionsPane:not([hidden]) #sessScope");
          await sess.waitFor();
          assert.equal(await text(p, "#sessScope"), w.sessions);
          assert(await fits(p, "#sessScope"));
          const top = await sess.evaluate((s) => s.compareDocumentPosition(document.querySelector("#sessStats")) & Node.DOCUMENT_POSITION_FOLLOWING);
          assert(top, "said over the figures");
          assert(!(await text(p, "#sessNote")).includes(w.sessions));
          if (shots) await p.screenshot({ path: path.join(shots, `scope-sessions-${engine}-${lang}-${width}.png`) });
          assert.deepEqual(errors, []);
        });
      }
    }

    await t.test("an empty Overview says it once, beside why it is empty", async () => {
      const { p, errors } = await open("en", 1180, { calls: 0 });
      await p.locator("#stats.empty").waitFor();
      assert.equal(await p.locator("#usageScope").isVisible(), false);
      assert.deepEqual(errors, []);
    });
  });
}
