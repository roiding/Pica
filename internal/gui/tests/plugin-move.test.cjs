// Run with Node's test runner and Playwright on the module path; see README.md.
// Current Pica manual move: a retired built-in with old accounts has no
// provider row; its quiet line over the list names what is waiting, moves
// only when the reader presses Move, and sends only the provider id — no
// unsaved model picks. A successful move takes the line away, replaces the
// providers state with the plugin's, and says what moved. English and
// Chinese; the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const pkg = "@magpie-community/opencode-zed-auth";

function serve(lang, posts) {
  let moved = false;
  const candidate = () => ({ id: "zed", name: "Zed", package: pkg, accounts: 2 });
  const zed = () => ({
    id: "zed", name: "Zed", icon: "zed", chat: "plugin://zed/v1", responses: "", anthropic: "plugin://zed", catalog: "",
    models: [{ id: "m0", name: "Model 0", on: true }],
    agents: [], fallback: [], headers: {}, keyList: [], key: {},
    account: { agent: "zed", agentName: "Zed", user: "ada", logins: [{ user: "ada", active: true, on: true, own: true }, { user: "bob", on: true }] },
  });
  const payload = () => ({
    providers: moved ? [zed()] : [], presets: [], excluded: [], gateway: { running: true, window: true },
    plugins: moved ? [{ id: "zed", pid: "zed", name: "Zed", icon: "zed", spec: pkg, signedIn: true, models: 1, methods: [] }] : [],
    onPlugins: moved ? ["zed"] : [],
    unmoved: moved ? [] : [candidate()],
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
      moved = true;
      return json(payload());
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
    move: "Move to the plugin", busy: "Installing the plugin and checking each account…",
    done: "Zed now runs on its plugin — 2 accounts, 1 model." },
  zh: { line: "Zed 的内置订阅已下线，它的账号还没迁移到插件",
    why: "迁移之前，它们无法使用。迁移会保留你的账号、模型和智能体设置。",
    move: "迁移到插件", busy: "正在安装插件并逐个检查账号…",
    done: "Zed 已改由插件运行：2 个账号，1 个模型。" },
};

const launch = (engine) => engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" });

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of Object.keys(L)) {
    test(`${engine} ${lang}: a retired built-in moves to its plugin from the line`, async (t) => {
      const w = L[lang];
      const browser = await launch(engine);
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width: 900, height: 700 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [], posts = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang, posts));
      await page.goto("http://magpie.test/?view=providers");

      const line = page.locator("#movable .unmoved[data-id='zed']");
      const go = line.locator("button.action");
      await go.waitFor();
      const text = await line.innerText();
      assert.ok(text.includes(w.line), `no line: ${text}`);
      assert.ok(text.includes(w.why), `no explanation: ${text}`);
      assert.equal(await go.innerText(), w.move);
      assert.equal(await go.getAttribute("title"), pkg, "the package isn't in the tooltip");
      assert.ok(!text.includes(pkg), "names the npm package in the sentence");
      assert.equal(await page.locator('#providers .row.provider[data-id="zed"]').count(), 0, "a row for the retired built-in");
      assert.equal(await page.locator("#modal .editor").count(), 0, "the line opens an editor");

      let release;
      const held = new Promise((r) => (release = r));
      await page.unroute("**/*");
      await page.route("**/*", async (route) => {
        if (new URL(route.request().url()).pathname === "/api/provider/move") await held;
        await serve(lang, posts)(route);
      });
      await go.click();
      await page.waitForFunction((busy) => document.querySelector("#movable .unmoved button.action")?.textContent === busy, w.busy);
      assert.equal(await go.isDisabled(), true, "Move can be pressed again mid-move");
      const box = await line.boundingBox();
      const b = await go.boundingBox();
      assert.ok(b.x >= box.x && b.x + b.width <= box.x + box.width && b.y >= box.y && b.y + b.height <= box.y + box.height, "the busy button runs outside the line");
      release();
      await page.waitForFunction(() => !document.querySelector("#movable .unmoved"));
      await page.waitForFunction((s) => document.querySelector("#status")?.textContent.includes(s), w.done);
      assert.deepEqual(posts, [{ id: "zed" }], "a move sent more than the provider id");
      const movedPayload = await page.evaluate(() => providers);
      assert.deepEqual(movedPayload.onPlugins, ["zed"], "the returned plugin state wasn't kept");
      assert.equal(movedPayload.providers.find((p) => p.id === "zed")?.chat, "plugin://zed/v1", "the returned plugin provider wasn't kept");
      assert.deepEqual(errors, []);
    });
  }
}
