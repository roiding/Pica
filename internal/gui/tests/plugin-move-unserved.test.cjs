// Run with Node's test runner and Playwright on the module path; see README.md.
// A manual move refused because the plugin doesn't serve a model says which
// account and plan the built-in still serves it for (and the shorter form
// when there is no account). The direct line is the whole control: it does
// not open the editor, and every retry still sends only {id} — no stale or
// unsaved model picks. English and Chinese; the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const pkg = "@magpie-community/opencode-zed-auth";

function serve(lang, posts, why) {
  let tries = 0;
  const payload = () => ({
    providers: [], presets: [], excluded: [], gateway: { running: true, window: true }, plugins: [], onPlugins: [],
    unmoved: [{ id: "zed", name: "Zed", package: pkg, accounts: 2,
      ...(tries ? { why, error: "unserved" } : {}) }],
  });
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/providers") return json(payload());
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/provider/move") {
      posts.push(route.request().postDataJSON());
      tries++;
      return route.fulfill({ status: 400, json: { error: "unserved", why } });
    }
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const L = {
  en: { move: "Move to the plugin", again: "Try again",
    withUser: "Nothing serves them until they move: the plugin doesn't serve Model 0 for ada (Zed Pro), though the built-in does. Untick them under Models, or keep the built-in.",
    bare: "Nothing serves them until they move: the plugin doesn't serve Model 0. Untick them under Models, or keep the built-in." },
  zh: { move: "迁移到插件", again: "重试",
    withUser: "迁移之前，它们无法使用：插件没有为 ada (Zed Pro) 提供 Model 0（内置提供）。可在「模型」里取消勾选，或继续使用内置。",
    bare: "迁移之前，它们无法使用：插件不提供 Model 0。可在「模型」里取消勾选，或继续使用内置。" },
};

const launch = (engine) => engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" });

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of Object.keys(L)) {
    for (const [kind, why] of [
      ["withUser", { code: "unserved", args: { models: "Model 0", user: "ada (Zed Pro)" } }],
      ["bare", { code: "unserved", args: { models: "Model 0" } }],
    ]) {
      test(`${engine} ${lang}: an unserved model is explained on the line (${kind})`, async (t) => {
        const w = L[lang];
        const browser = await launch(engine);
        t.after(() => browser.close());
        const page = await (await browser.newContext({ viewport: { width: 900, height: 700 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [], posts = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang, posts, why));
        await page.goto("http://magpie.test/?view=providers");

        const line = page.locator("#movable .unmoved[data-id='zed']");
        const go = line.locator("button.action");
        await go.waitFor();
        assert.equal(await go.innerText(), w.move);
        await go.click();
        await page.waitForFunction((said) => document.querySelector("#movable .unmoved")?.innerText.includes(said), w[kind]);
        assert.equal(await go.innerText(), w.again);
        assert.equal(await go.isDisabled(), false);
        assert.equal(await page.locator("#modal .editor").count(), 0, "the failure opened an editor");
        const redrawn = await page.evaluateHandle(() => {
          const card = unmovedLine(providers.unmoved[0]);
          document.querySelector("#movable").append(card);
          return card;
        });
        await redrawn.asElement().waitFor();
        const again = redrawn.asElement();
        assert.ok((await again.innerText()).includes(w[kind]), "a redraw forgot why the move failed");

        // Retry: still no editor or model chips; the POST stays {id}.
        await again.locator("button.action").click();
        await page.waitForFunction(() => document.querySelectorAll("#movable .unmoved button.action.busy").length === 2);
        assert.deepEqual(posts, [{ id: "zed" }, { id: "zed" }], "a retry sent stale model picks");
        assert.equal(await page.locator("#modal .editor .mchip").count(), 0, "the line has unsaved model chips");
        assert.deepEqual(errors, []);
      });
    }
  }
}
