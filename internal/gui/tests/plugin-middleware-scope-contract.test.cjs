// Pica contract: a middleware's production range is configured in the
// Plugins page, not by asking the reader to hand-edit JSON. The form uses
// the app's provider fields and menu, keeps every other options field,
// writes scope back into options, and saves no scope when every dimension
// is empty (an old plugin and a fresh one are global). Not run here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const ALIAS = "/Users/x/mw/scope.middleware.js";
const state = { bun: true, bunVersion: "1.3.0", plugins: [
  { spec: ALIAS, providers: [], moved: [], isMiddleware: true, middlewareOnly: true, options: { mapping: { fast: "deepseek-chat" }, scope: { providers: ["relay"], models: ["relay/m1", "relay/m2"] } }, middleware: { hooks: ["onAttempt"], calls: 0, avgMicros: 0, failures: 0 } },
] };

function server(lang, current) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [{ id: "codex", name: "Codex" }], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/providers") return json({ providers: [{ id: "relay", name: "Relay", icon: "generic", models: [{ id: "relay/m1", name: "Model 1", on: true }, { id: "relay/m2", name: "Model 2", on: true }] }], presets: [], excluded: [], gateway: { running: true, window: true }, plugins: [] });
    if (url.pathname === "/api/groups") return json({ groups: [{ id: "team", name: "Team", ref: "group/team", memberInfo: [] }], models: [], pools: [] });
    if (url.pathname === "/api/caller-keys") return json({ keys: [{ id: "laptop", name: "Laptop", masked: "sk-…111111" }], accountNames: {} });
    if (url.pathname === "/api/plugins/options") return json(current());
    if (url.pathname === "/api/plugins" || url.pathname === "/api/plugins/listings") return json(url.pathname === "/api/plugins" ? current() : { listings: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const L = {
  en: { installed: "Installed", options: "Options", scope: "Middleware scope", save: "Save", providers: "Providers", groups: "Routing groups", models: "Models", clients: "Clients", keys: "Gateway keys", protocols: "Protocols", anyProtocol: "Any protocol", chat: "OpenAI", anthropic: "Anthropic", none: "Runs on every request when no filter is set" },
  zh: { installed: "已安装", options: "选项", scope: "中间件生效范围", save: "保存", providers: "供应商", groups: "路由组", models: "模型", clients: "客户端", keys: "网关密钥", protocols: "协议", anyProtocol: "任意协议", chat: "OpenAI", anthropic: "Anthropic", none: "未设置筛选时对所有请求生效" },
  "zh-TW": { installed: "已安裝", options: "選項", scope: "中介軟體生效範圍", save: "儲存", providers: "供應商", groups: "路由群組", models: "模型", clients: "客戶端", keys: "網關密鑰", protocols: "通訊協定", anyProtocol: "任意通訊協定", chat: "OpenAI", anthropic: "Anthropic", none: "未設定篩選時對所有請求生效" },
  ja: { installed: "インストール済み", options: "オプション", scope: "ミドルウェアの適用範囲", save: "保存", providers: "プロバイダー", groups: "ルーティンググループ", models: "モデル", clients: "クライアント", keys: "ゲートウェイキー", protocols: "プロトコル", anyProtocol: "すべてのプロトコル", chat: "OpenAI", anthropic: "Anthropic", none: "フィルターがない場合はすべてのリクエストに適用されます" },
  de: { installed: "Installiert", options: "Optionen", scope: "Geltungsbereich der Middleware", save: "Speichern", providers: "Anbieter", groups: "Weiterleitungsgruppen", models: "Modelle", clients: "Clients", keys: "Zugangsschlüssel", protocols: "Protokolle", anyProtocol: "Beliebiges Protokoll", chat: "OpenAI", anthropic: "Anthropic", none: "Ohne Filter gilt sie für jede Anfrage" },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": Pica configures a middleware's scope in the GUI", async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
      await t.test(lang, async () => {
        const w = L[lang];
        const page = await (await browser.newContext({ viewport: { width: 1100, height: 900 } })).newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [], posted = [];
        page.on("pageerror", (e) => errors.push(e.message));
        let plugins = structuredClone(state);
        await page.route("**/*", server(lang, () => plugins));
        await page.route("**/api/plugins/options", (r) => {
          const body = r.request().postDataJSON();
          posted.push(body);
          plugins.plugins[0].options = body.options;
          return r.fulfill({ json: plugins });
        });
        await page.goto("http://magpie.test/?view=plugins");
        const view = page.locator("#view-plugins");
        await view.page().locator(":is(.lib-tabs .opt, .nav-s):visible", { hasText: w.installed }).click();
        const row = view.locator(".pm-row").filter({ has: page.locator(".name", { hasText: "scope.middleware.js" }) });
        await row.waitFor();
        await row.locator("button", { hasText: w.options }).click();
        const form = row.locator(".mw-scope");
        await page.waitForFunction(() => !!window.provField && !!window.picaMiddlewareScope && !!window.openProtoMenu, null, { timeout: 5000 });
        await form.waitFor();
        assert.equal(await row.locator(".mw-scope-head b").innerText(), w.scope);
        assert.match(await row.locator(".mw-scope-head .note").innerText(), new RegExp(w.none));
        assert.deepEqual((await form.locator(".mw-scope-label").allInnerTexts()).map((x) => x.trim()), [w.providers, w.groups, w.models, w.clients, w.keys, w.protocols]);
        assert.equal(await view.locator("select").count(), 0, "no native select");
        const ta = row.locator(".mw-scope textarea");
        assert.deepEqual(JSON.parse(await ta.inputValue()), { mapping: { fast: "deepseek-chat" }, scope: { providers: ["relay"], models: ["relay/m1", "relay/m2"] } });
        await row.locator(".mw-scope-line").filter({ has: page.locator(".mw-scope-label", { hasText: w.protocols }) }).locator("button[aria-haspopup=menu]").click();
        const menu = page.locator(".pop.proto-menu.mw-scope-opts");
        await menu.waitFor();
        await menu.locator("button.pm-item", { hasText: w.chat }).click();
        await menu.locator("button.pm-item", { hasText: w.anthropic }).click();
        await page.keyboard.press("Escape");
        assert.deepEqual(JSON.parse(await ta.inputValue()).scope.protocols, ["chat", "anthropic"], "same dimension holds alternatives");
        const cross = form.locator(".mw-scope-line").filter({ has: page.locator(".mw-scope-label", { hasText: w.providers }) });
        assert.ok((await cross.locator(".pc-chip").allInnerTexts()).some((x) => x.includes("Relay")), "cross-dimension picks stay visible while another is chosen");
        await row.locator(".pm-opts button", { hasText: w.save }).click();
        await row.locator(".pm-opts").waitFor({ state: "detached" });
        const saved = posted.at(-1).options;
        assert.deepEqual(saved.mapping, { fast: "deepseek-chat" }, "other options fields survive");
        assert.deepEqual(saved.scope, { providers: ["relay"], models: ["relay/m1", "relay/m2"], protocols: ["chat", "anthropic"] });

        // clearing every dimension drops scope instead of leaving a filter
        await row.locator("button", { hasText: w.options }).click();
        const form2 = row.locator(".mw-scope");
        await form2.waitFor();
        for (const label of [w.providers, w.models, w.protocols]) {
          const line = form2.locator(".mw-scope-line").filter({ has: page.locator(".mw-scope-label", { hasText: label }) });
          for (const x of await line.locator(".pc-x").all()) await x.click();
        }
        await row.locator(".pm-opts button", { hasText: w.save }).click();
        await row.locator(".pm-opts").waitFor({ state: "detached" });
        assert.deepEqual(posted.at(-1).options, { mapping: { fast: "deepseek-chat" } }, "an empty scope is global and absent");
        assert.deepEqual(errors, []);
      });
    }
  });
}
