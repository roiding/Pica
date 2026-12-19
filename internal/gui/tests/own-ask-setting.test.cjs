// Run with Node's test runner and Playwright on the module path; see README.md.
// freefcw on X: under Magpie's own requests a request was translating the
// Plugins page's listings, and they asked what it was and why magpie sent
// it, and found no setting for it. It is Settings › Models › Advanced ›
// Translation, which nothing on the request named. Every request magpie
// makes by itself names, in its context window's card, what it was for
// and links the setting that picks its model or turns it off: a
// translation, a group drafted and a routing group's classifier.
// Historical image-description, web-search, page-read and Memory requests
// keep their name with no link. The translation's link opens Settings with the
// Advanced fold open on its row, a classifier's the Routing groups page.
// In every language, both engines, a phone's width and a desk's: nothing
// runs over. No backend: the API is faked here.
// MAGPIE_ASSETS picks another assets folder (the old code, to see it red).
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { strings } = require("./strings.cjs");
const { recordNavigationErrors } = require("./reader.cjs");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.join(__dirname, "../assets"));
const { I18N } = strings();
const tr = (lang, key) => {
  if (lang === "en") return key;
  assert.equal(typeof I18N[lang][key], "string", `${lang} has no ${JSON.stringify(key)}`);
  return I18N[lang][key];
};
const now = Date.now();
const iso = (ms) => new Date(ms).toISOString();
const seat = { id: "openai@me", provider: "openai", name: "OpenAI", who: "key", kind: "key", model: "gpt-5-mini", known: true };
const prompt = {
  window: 128000, tokens: 3000, counted: true, turns: 1,
  parts: [{ kind: "system", tokens: 1000, items: [{ name: "prompt", tokens: 1000 }] }, { kind: "chat", tokens: 2000, items: [{ name: "turn", tag: "turns", n: 1, tokens: 2000 }] }],
};
// magpie's own requests with a setting still to show; [kind, agent, the
// feature's name, the words of where it is set]
const S = ["Settings", "Models"];
const OWN = [
  ["translate", "magpie", "Translation", [...S, "Advanced", "Translation"]],
  ["group_draft", "magpie", "Group drafting", [...S, "Advanced", "Group drafting"]],
  ["routing", "magpie", "Routing classifier", ["Routing groups"]],
];
// their settings are gone, or the feature was removed: the card still
// names them, with no link
const UNLINKED = [
  ["vision", "magpie", "Image description"],
  ["web_search", "magpie", "Web search"],
  ["web_fetch", "magpie", "Read a page"],
];
// historical Memory requests use agent "memory"
const LEGACY = ["", "memory"];
const routes = [...OWN, ...UNLINKED, LEGACY].map(([kind, agent], i) => {
  const t0 = now - (60 - i) * 1000;
  return {
    id: 100 + i, seq: (100 + i) * 10, time: iso(t0), agent, ...(kind ? { kind } : {}), model: "own-" + (kind || agent), provider: "openai",
    order: [seat], tries: [{ id: seat.id, model: seat.model, start: iso(t0), done: true, status: 200, ms: 900 }],
    done: true, status: 200, ms: 900, tokens: 300, cost: 0.001, priced: true, usage: [{ in: 3000, out: 100 }], prompt,
  };
});
const settings = (lang) => ({
  theme: "light", lang, tray: "panel", currency: "usd", textSize: 100, version: "0.1.400", dir: "~/.config/magpie", gateway: "http://127.0.0.1:3425",
  proxyNow: "none", proxySource: "none", visionModels: [], lanURLs: [], vision: "", imageGen: "",
  titleModels: [{ id: "openai/gpt-5-mini", name: "GPT-5 mini", provider: "openai", providerName: "OpenAI", icon: "openai" }],
  translate: "", translateAuto: "openai/gpt-5-mini", fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
});

function serve(lang) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true,textSize:100};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [{ id: "codex", name: "Codex", path: "/test/codex", fields: [] }], profiles: [], settings: { lang, theme: "light", textSize: 100 } });
    if (url.pathname === "/api/settings") return json(settings(lang));
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return; // nothing more comes
      return json({ mine: true, now: new Date().toISOString(), seq: routes.at(-1).seq, totals: { requests: 0, rerouted: 0, errors: 0 }, routes });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [], pools: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/library") return json({ dir: "/h/.magpie/library", home: "/h", agents: [], instructions: { agents: [], sets: [{ id: "default", name: "", on: true, text: "" }] }, skills: [], foundSkills: [], projects: [], problems: [], foundServers: [], servers: [] });
    if (url.pathname.startsWith("/api/library/market/")) return json({ items: [] });
    if (url.pathname === "/api/window/fit") return route.fulfill({ status: 204 });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    const body = await fs.readFile(file).catch(() => null);
    await (body ? route.fulfill({ body, contentType }) : route.fulfill({ status: 404, body: "" }));
  };
}

// the reader scrolls to what they click, as at a phone's width the card
// is under the request list
async function click(page, b) {
  const h = page.viewportSize().height;
  for (let i = 0; i < 20; i++) {
    const r = await b.boundingBox();
    if (r && r.y >= 0 && r.y + r.height <= h) break;
    await page.mouse.move(page.viewportSize().width / 2, h / 2);
    await page.mouse.wheel(0, r && r.y < 0 ? -200 : 200);
    await page.waitForTimeout(100);
  }
  await b.click();
}
const pick = async (page, model) => {
  await click(page, page.locator(".rt-req", { hasText: model }).first());
  await page.waitForTimeout(300);
};
const foot = (page) => page.evaluate(() => {
  const card = document.querySelector(".rt-ctx .ctx-card"), link = card?.querySelector(".ctx-foot .ctx-own");
  return {
    crumbs: card?.querySelector(".ctx-crumbs")?.textContent ?? null,
    link: link ? link.textContent : null,
    linkShown: !!link && link.getClientRects().length > 0 && link.scrollWidth <= link.clientWidth + 1,
    overflow: card ? card.scrollWidth - card.clientWidth + (document.documentElement.scrollWidth - document.documentElement.clientWidth) : 0,
  };
});

const zhTranslate = "设置 › 模型 › 高级 › 翻译";

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: magpie's own requests name what they were for and link the setting`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) for (const [width, height] of [[420, 760], [1100, 760]]) {
      await t.test(`${lang}, ${width}x${height}`, async () => {
        const context = await browser.newContext({ viewport: { width, height }, reducedMotion: "reduce" });
        const page = await context.newPage();
        page.setDefaultTimeout(8000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        recordNavigationErrors(page, engine, errors);
        await page.route("**/*", serve(lang));
        const open = async () => {
          await page.goto("http://magpie.test/?view=routing");
          await page.locator(".rt-req").first().waitFor();
          await page.waitForTimeout(500);
        };
        await open();

        for (const [kind, agent, name, where] of OWN) {
          const model = "own-" + (kind || agent);
          await pick(page, model);
          await page.locator(".rt-ctx .ctx-card .ctx-crumbs").waitFor();
          const f = await foot(page);
          const want = where.map((w) => tr(lang, w)).join(" › ");
          assert(f.crumbs?.includes(tr(lang, name)), `${model}: the card says it was for ${tr(lang, name)}: ${f.crumbs}`);
          assert.equal(f.link, want, `${model}: the card links where it is set`);
          assert(f.linkShown, `${model}: the link is in sight, not cut: ${JSON.stringify(f)}`);
          assert(f.overflow <= 0, `${model}: nothing runs over at ${width}px: ${f.overflow}`);
          if (lang === "zh" && kind === "translate") assert.equal(f.link, zhTranslate);
        }
        for (const [kind, , name] of UNLINKED) {
          const model = "own-" + kind;
          await pick(page, model);
          await page.locator(".rt-ctx .ctx-card .ctx-crumbs").waitFor();
          const f = await foot(page);
          assert(f.crumbs?.includes(tr(lang, name)), `${model}: the card says it was for ${tr(lang, name)}: ${f.crumbs}`);
          assert.equal(f.link, null, `${model}: the card links nowhere`);
          assert(!f.linkShown, `${model}: no link is shown`);
          assert(f.overflow <= 0, `${model}: nothing runs over at ${width}px: ${f.overflow}`);
        }
        // a historical Memory request keeps its name, without a link to
        // the removed feature
        await pick(page, "own-memory");
        await page.locator(".rt-ctx .ctx-card .ctx-crumbs").waitFor();
        let f = await foot(page);
        assert.ok(f.crumbs?.trim(), `own-memory: the card still names the agent: ${f.crumbs}`);
        assert.equal(f.link, null, "own-memory: the card links nowhere");
        assert(!f.linkShown, "own-memory: no link is shown");
        assert(f.overflow <= 0, `own-memory: nothing runs over at ${width}px: ${f.overflow}`);

        // the translation's link opens Settings › Models on its row, the
        // Advanced fold opened to it
        await pick(page, "own-translate");
        await click(page, page.locator(".rt-ctx .ctx-own"));
        await page.locator("#translateRow").waitFor({ state: "visible" });
        const at = await page.evaluate(() => ({
          view: !document.querySelector("#view-settings").hidden,
          fold: document.querySelector("#modelsMore").open,
          tab: document.querySelector("#setTab-models").getAttribute("aria-selected"),
        }));
        assert.deepEqual(at, { view: true, fold: true, tab: "true" }, "Settings › Models, Advanced open on Translation");

        // a classifier's opens the Routing groups page
        await open();
        await pick(page, "own-routing");
        await click(page, page.locator(".rt-ctx .ctx-own"));
        await page.waitForFunction(() => !document.querySelector("#view-groups")?.hidden);

        assert.deepEqual(errors, []);
        await context.close();
      });
    }
  });
}
