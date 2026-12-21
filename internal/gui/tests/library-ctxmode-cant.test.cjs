// Run with Node's test runner and Playwright on the module path; see README.md.
// jtbbtnt54249 on X (Windows): context-mode's tab said none of their
// agents could take it, while billion-context's listed Claude Code. Their
// Claude Code was here by its folder alone (Claude Desktop's Code tab, no
// claude command), and an agent in WSL was left out with no reason. Now
// such a Claude Code and an agent in WSL, and one whose command isn't here,
// are listed with why and no switch, never "none of your agents"; Pica
// never downloads Claude Code to install context-mode. In every language,
// both engines, at a phone's width too. No backend: the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(process.env.MAGPIE_ASSETS || path.join(__dirname, "../assets"));
const HOME = "C:\\Users\\jt";
const lib = () => ({
  dir: `${HOME}\\.magpie\\library`, backups: `${HOME}\\.magpie\\backups`, home: HOME,
  agents: [{ id: "claude", name: "Claude Code", icon: "", skills: `${HOME}\\.claude\\skills`, mcp: `${HOME}\\.claude.json` }],
  instructions: { agents: [], sets: [] }, foundServers: [], projects: [], foundSkills: [], skills: [], servers: [],
});
const view = () => ({
  node: "24.16.0", nodeMin: "24.15.0", nodeOK: true, url: "https://github.com/mksglu/context-mode",
  stats: { calls: 0, produced: 0, returned: 0, saved: 0, projects: 0 },
  agents: [
    { id: "claude", name: "Claude Code", icon: "", on: false, noCLI: true },
    { id: "claude@wsl:Ubuntu", name: "Claude Code", icon: "", on: false, wsl: "Ubuntu" },
    { id: "zcode", name: "ZCode", icon: "", on: false, noCLI: true },
  ],
});

function server(lang, calls) {
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return route.fulfill({ json: { agents: [], profiles: [], settings: { lang, theme: "light" } } });
    if (url.pathname === "/api/plugins") return route.fulfill({ json: { plugins: [] } });
    if (url.pathname === "/api/library") return route.fulfill({ json: lib() });
    if (url.pathname === "/api/library/ctxmode") {
      if (req.method() === "POST") calls.push(req.postDataJSON());
      return route.fulfill({ json: view() });
    }
    if (url.pathname === "/api/usage/quotas") return route.fulfill({ json: [] });
    if (url.pathname === "/api/groups") return route.fulfill({ json: { groups: [] } });
    if (url.pathname === "/api/providers") return route.fulfill({ json: { providers: [], presets: [], excluded: [], gateway: { url: "http://127.0.0.1:3425", running: true, window: true } } });
    if (url.pathname.startsWith("/api/")) return route.fulfill({ json: {} });
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const words = {
  en: { wsl: "Not in WSL", wslWhy: "Claude Code in WSL Ubuntu runs the distro's own Node.js and commands, so magpie can't switch context-mode on there.", cli: "CLI not found", cliWhy: "context-mode is installed with Claude Code's own command line, which isn't on this computer.", zcodeWhy: "context-mode is installed with ZCode's own command line, which isn't on this computer." },
  zh: { wsl: "WSL 中不可用", wslWhy: "WSL Ubuntu 中的 Claude Code 使用该发行版自己的 Node.js 和命令，magpie 无法在那里为它开启 context-mode。", cli: "未找到 CLI", cliWhy: "context-mode 要用 Claude Code 自己的命令行安装，而这台电脑上没有它。", zcodeWhy: "context-mode 要用 ZCode 自己的命令行安装，而这台电脑上没有它。" },
  "zh-TW": { wsl: "WSL 中不可用", wslWhy: "WSL Ubuntu 中的 Claude Code 使用該發行版自己的 Node.js 和命令，magpie 無法在那裡為它開啟 context-mode。", cli: "未找到 CLI", cliWhy: "context-mode 要用 Claude Code 自己的命令列安裝，而這台電腦上沒有它。", zcodeWhy: "context-mode 要用 ZCode 自己的命令列安裝，而這台電腦上沒有它。" },
  ja: { wsl: "WSL では不可", wslWhy: "WSL Ubuntu の Claude Code はディストリビューション自身の Node.js とコマンドで動くため、magpie はそこで context-mode をオンにできません。", cli: "CLI が見つかりません", cliWhy: "context-mode は Claude Code 自身のコマンドラインでインストールしますが、このコンピュータにはありません。", zcodeWhy: "context-mode は ZCode 自身のコマンドラインでインストールしますが、このコンピュータにはありません。" },
  de: { wsl: "Nicht in WSL", wslWhy: "Claude Code in WSL Ubuntu nutzt Node.js und Befehle der Distribution, daher kann magpie context-mode dort nicht einschalten.", cli: "CLI nicht gefunden", cliWhy: "context-mode wird mit der eigenen Kommandozeile von Claude Code installiert, die auf diesem Computer fehlt.", zcodeWhy: "context-mode wird mit der eigenen Kommandozeile von ZCode installiert, die auf diesem Computer fehlt." },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": an agent context-mode can't reach from here says why", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    const errors = [];
    t.after(async () => {
      if (errors.length) console.log(errors);
      await browser.close();
    });
    for (const lang of Object.keys(words)) for (const width of [980, 380]) {
      await t.test(`${lang} at ${width}px`, async () => {
        const w = words[lang], calls = [];
        const ctx = await browser.newContext({ viewport: { width, height: 900 } });
        await ctx.addInitScript(() => { try { localStorage.setItem("magpie.libTab", "ctxmode"); } catch {} });
        const page = await ctx.newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", server(lang, calls));
        await page.goto("http://magpie.test/");
        await page.locator('button[data-view="library"]').click();
        const v = page.locator("#view-library");
        await v.locator(".lib-ctx").waitFor();
        const named = (name, tagText) => v.locator(".lib-row")
          .filter({ has: page.locator(".name", { hasText: new RegExp(`^${name}$`) }) })
          .filter({ has: page.locator(".lib-tag", { hasText: tagText }) });

        assert.equal(await named("Claude Code", w.cli).count(), 1);
        assert.equal(await named("Claude Code", w.wsl).count(), 1);
        assert.equal(await named("ZCode", w.cli).count(), 1);
        assert.equal(await v.locator(".lib-none").count(), 0, "never 'none of your agents' while agents are listed");

        for (const [name, tagText, why] of [
          ["Claude Code", w.cli, w.cliWhy],
          ["Claude Code", w.wsl, w.wslWhy],
          ["ZCode", w.cli, w.zcodeWhy],
        ]) {
          const r = named(name, tagText);
          assert.equal(await r.getByRole("switch").count(), 0, `${name} (${tagText}) has no switch`);
          const tg = r.locator(".lib-tag");
          assert.equal((await tg.textContent()).trim(), tagText, name);
          assert.equal(await tg.getAttribute("title"), why, name);
        }
        assert.equal(await v.locator(".lib-row [role=switch]").count(), 0, "no switchable context-mode rows");
        assert.deepEqual(calls, [], "context-mode never posts for a row with no CLI");
        const over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
        assert(over <= 0, `the page scrolls sideways by ${over}px`);
        await ctx.close();
      });
    }
    assert.deepEqual(errors, []);
  });
}
