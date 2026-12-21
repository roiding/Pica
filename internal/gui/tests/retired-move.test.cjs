// Run with Node's test runner and Playwright on the module path; see README.md.
// A retired built-in with accounts nobody serves has no provider row: the
// line over the Providers list marks the old accounts, says they stay
// unusable, and is the reader's way to start a manual move. A failed move
// keeps the line with the reason and Try again; the retry succeeds and
// closes the state. English and Chinese; the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const pkg = "@magpie-community/opencode-zed-auth";

function serve(lang, posts, hold) {
  let tries = 0;
  const failed = () => ({ id: "zed", name: "Zed", package: pkg, accounts: 2,
    why: { code: "offline" }, error: "magpie couldn't reach npm to install the plugin." });
  const payload = () => ({
    providers: [], presets: [], excluded: [], gateway: { running: true, window: true }, plugins: [], onPlugins: [],
    unmoved: tries === 1 ? [failed()] : tries ? [] : [{ id: "zed", name: "Zed", package: pkg, accounts: 2 }],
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
      // hold the first move until the test has read the busy button
      if (!tries) await new Promise((r) => (hold.release = r));
      tries++;
      if (tries === 1) return route.fulfill({ status: 400, json: { error: failed().error, why: failed().why } });
      return json({ ...payload(), providers: [], unmoved: [] });
    }
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const L = {
  en: { line: "Zed's built-in subscription is retired, and its accounts haven't moved to its plugin yet",
    why: "Nothing serves them until they move. Moving keeps your accounts, models and agents as they are.",
    move: "Move to the plugin", busy: "Installing the plugin and checking each account…", again: "Try again",
    failed: "Nothing serves them until they move: magpie couldn't reach npm to install the plugin. Check the network or proxy, then try again." },
  zh: { line: "Zed 的内置订阅已下线，它的账号还没迁移到插件",
    why: "迁移之前，它们无法使用。迁移会保留你的账号、模型和智能体设置。",
    move: "迁移到插件", busy: "正在安装插件并逐个检查账号…", again: "重试",
    failed: "迁移之前，它们无法使用：无法连接 npm 安装插件，请检查网络或代理后重试。" },
};

const launch = (engine) => engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" });

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of Object.keys(L)) {
    test(`${engine} ${lang}: a retired built-in's accounts are moved by hand from the line`, async (t) => {
      const w = L[lang];
      const browser = await launch(engine);
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width: 900, height: 700 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [], posts = [], hold = {};
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang, posts, hold));
      await page.goto("http://magpie.test/?view=providers");

      const line = page.locator("#movable .unmoved[data-id='zed']");
      const go = line.locator("button.action");
      await go.waitFor();
      const text = await line.innerText();
      assert.ok(text.includes(w.line), `no line marking old accounts: ${text}`);
      assert.ok(text.includes(w.why), `no explanation: ${text}`);
      assert.equal(await go.innerText(), w.move);
      assert.equal(await page.locator('#providers .row.provider[data-id="zed"]').count(), 0, "a row for the retired built-in");

      await go.click();
      await page.waitForFunction((busy) => document.querySelector("#movable .unmoved button.action")?.textContent === busy, w.busy);
      assert.equal(await go.isDisabled(), true, "Move can be pressed again mid-move");
      for (let i = 0; !hold.release && i < 250; i++) await page.waitForTimeout(20);
      assert.ok(hold.release, "the move was never asked");
      hold.release();
      await page.waitForFunction((said) => document.querySelector("#movable .unmoved")?.innerText.includes(said), w.failed);
      assert.equal(await go.innerText(), w.again);
      assert.equal(await go.isDisabled(), false);
      const redrawn = await page.evaluateHandle(() => {
        const card = unmovedLine(providers.unmoved[0]);
        document.querySelector("#movable").append(card);
        return card;
      });
      const again = redrawn.asElement();
      assert.ok((await again.innerText()).includes(w.failed), "a redraw forgot why the move failed");

      await again.locator("button.action").click();
      await page.waitForFunction(() => document.querySelectorAll("#movable .unmoved button.action.busy").length === 2);
      assert.deepEqual(posts, [{ id: "zed" }, { id: "zed" }], "a retry sent more than the provider id");
      assert.deepEqual(errors, []);
    });
  }
}
