// Run with Node's test runner and Playwright on the module path; see README.md.
// The request archive is local-only: its switch sits at the top right of
// the Usage page's request list, beside the requests' sum, off unless
// turned on, its tooltip the folder and the size kept under. A separate
// Request debug switch and local viewer sit beside it, with their own
// status, action and error. Neither switch changes the other, a failed
// save is said beside the switch that failed, and no click moves the page.
// The Gateway page has no switch any more, and its recent calls show their
// own bodies with nothing of the archive under them, even one it kept:
// reading a call back from the archive is the Usage page's
// (request-archive-usage.test.cjs). In English and Chinese, Chromium and
// WebKit.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const reader = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const now = Date.now();
const DATE = new Date(now).toISOString().slice(0, 10);
const KEPT = `${DATE}/101500-0123456789abcdef`;
const call = (i, model, archive) => ({
  time: new Date(now - (i + 1) * 60e3).toISOString(), agent: "claude", model, from: "anthropic", to: "anthropic", status: 200, ms: 900,
  requestBody: JSON.stringify({ model, messages: [{ role: "user", content: "hi" }] }), responseBody: JSON.stringify({ id: "msg_1", content: [{ type: "text", text: "hello" }] }),
  ...(archive ? { archive } : {}),
});
const row = (i, model, archive) => ({
  t: new Date(now - (i + 1) * 3600e3).toISOString(), agent: "claude", agentName: "Claude Code", icon: "claudecode-color", provider: "relay", providerName: "Relay",
  req: model, model, served: model, in: 300, out: 40, ms: 2000, status: 200, rid: "req_" + i, ep: "/v1/messages", cost: 0.01, priced: true, ...(archive ? { archive } : {}),
});
const ROWS = [row(0, "kept", KEPT), row(1, "plain")];

function serve(lang, seen) {
  const here = { folder: "~/.config/pica/request-archive", cap: 1 << 30 };
  const gateway = {
    running: true, window: true, mine: true, url: "http://127.0.0.1:3999", groups: [],
    archive: { on: false, ...here },
    requestDebug: { on: false, local: true, count: 0 },
    calls: [call(0, "fixture/kept", KEPT), call(1, "fixture/plain")],
  };
  const providers = { providers: [{ id: "fixture", name: "Fixture", icon: "generic", models: [{ id: "kept", name: "Kept", on: true }], agents: [] }], gateway };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data, status = 200) => route.fulfill({ status, json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    // the list leaves the bodies out, and an opened row asks for its own by id (#1521)
    if (url.pathname === "/api/providers") return json({ ...providers, gateway: { ...providers.gateway, calls: providers.gateway.calls.map(({ requestBody, responseBody, ...c }, i) => ({ id: i + 1, ...c })) } });
    if (url.pathname === "/api/gateway/call") return json(providers.gateway.calls[Number(url.searchParams.get("id")) - 1]);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) await new Promise((r) => setTimeout(r, 20e3));
      return json({ mine: true, now: new Date(now).toISOString(), seq: 1, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    }
    if (url.pathname === "/api/settings/archive") {
      const body = route.request().postDataJSON();
      seen.archive.push(body);
      await new Promise((r) => setTimeout(r, 80));
      gateway.archive = { on: body.on, ...here, ...(body.on && seen.failingArchive ? { error: "disk full" } : {}) };
      return json(gateway.archive);
    }
    if (url.pathname === "/api/debug/status") {
      const body = route.request().postDataJSON();
      seen.debug.push(body);
      await new Promise((r) => setTimeout(r, 80));
      gateway.requestDebug = { on: body.on, local: true, count: body.on ? 3 : 0, ...(body.on && seen.failingDebug ? { error: "disk full" } : {}) };
      return json(gateway.requestDebug);
    }
    if (url.pathname === "/api/debug/requests") return json([]);
    if (url.pathname === "/api/debug/export") return json({ path: "~/Downloads/request-debug.json" });
    if (url.pathname === "/api/archive") {
      seen.fetched = true;
      return json({ error: "not asked for here" }, 400);
    }
    if (url.pathname === "/api/usage/requests") return json({ period: url.searchParams.get("period"), rows: ROWS, offset: 0, total: 2, calls: 2, errors: 0, input: 600, output: 80, cache_read: 0, cache_write: 0, reasoning: 0, cost: 0.02, unpriced: 0, agents: [{ id: "claude", name: "Claude Code", icon: "claudecode-color" }] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/usage") return json({ calls: 2, errors: 0, input: 600, output: 80, cache_read: 0, cache_write: 0, reasoning: 0, cost: 0.02, bucket: "day", series: [], agents: [], models: [], path: "~/.config/pica/usage.jsonl" });
    if (url.pathname === "/api/sessions") return json({ sessions: [] });
    if (url.pathname === "/api/sessions/stats") return json({ from: "", to: "", days: [], agents: {} });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const words = {
  en: {
    archive: "Request archive", debug: "Request debug",
    notSaved: "Not saved", notSavedWhy: "Last save failed: disk full",
    local: "Keeps each call’s headers and bodies, secrets taken out, on this computer in ~/.config/pica/request-archive, the oldest removed past 1.1 GB",
    debugTip: "Off by default. On: collect redacted gateway request and reply bodies locally; Agent turns it off when done. No client history or external upload",
  },
  zh: {
    archive: "请求存档", debug: "请求调试",
    notSaved: "未保存", notSavedWhy: "上次保存失败：disk full",
    local: "每次调用的请求/响应头和正文去除密钥后存到本机的 ~/.config/pica/request-archive，超过 1.1 GB 时先删除最早的",
    debugTip: "默认关闭。开启后会在本机收集经过脱敏的网关请求和回复内容；Agent 完成后会将其关闭。不读取客户端历史，也不会上传到外部。",
  },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: request archive and request debug switches stay separate over the Usage page's requests`, async (t) => {
      const w = words[lang];
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      const page = await (await browser.newContext({ viewport: { width: 1000, height: 760 }, reducedMotion: "reduce" })).newPage();
      t.after(() => browser.close());
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      const seen = { archive: [], debug: [], fetched: false };
      await page.route("**/*", serve(lang, seen));
      // brought into view by the wheel, as the reader would; the click itself
      // must not move the page
      const press = async (loc, view) => {
        await reader.inView(page, loc);
        const at = await page.locator(view).evaluate((v) => v.scrollTop);
        await loc.click();
        await page.waitForTimeout(250);
        assert.equal(await page.locator(view).evaluate((v) => v.scrollTop), at, "a click moved the page");
      };
      const wait = async (kind, n) => {
        for (let i = 0; i < 60 && seen[kind].length < n; i++) await page.waitForTimeout(50);
        assert.equal(seen[kind].length, n, `${kind} requests`);
      };

      // the Gateway page: no switch, and a call the archive kept shows its
      // bodies with nothing of the archive under them
      await page.goto("http://magpie.test/?view=gateway");
      const calls = page.locator("#activity .call-item");
      await calls.first().waitFor();
      assert.equal(await page.locator("#archiveList, #view-gateway [role=switch]:not(.gw-agents)").count(), 0, "no request switch on the Gateway page (a model's own switch for agents is not it)");
      await press(calls.nth(0).locator(".call"), "#view-gateway");
      const details = calls.nth(0).locator(".call-details");
      await details.waitFor();
      assert.equal(await details.locator(".call-body").count(), 2, "the call's own request and response bodies");
      assert.equal(await page.locator("#view-gateway .call-archive").count(), 0, "no archive panel under a recent call");
      assert.equal(await page.locator("#view-gateway").getByRole("button", { name: "Fetch from archive" }).count(), 0, "no Fetch from archive on the Gateway page");
      assert(!(await page.locator("#view-gateway").innerText()).includes(w.archive), "the Gateway page doesn't name the archive");

      // the Usage page's requests: the archive and debug switches at the
      // top right of their list
      await page.locator('[data-view="usage"]').first().click();
      await page.locator(":is(#usageTab .opt, .nav-s):visible").nth(1).click();
      await page.locator(".led tbody tr.led-row").first().waitFor();
      const sw = page.locator("#ledArchive .led-arch-sw");
      const debugSw = page.locator("#ledRequestDebug .led-arch-sw");
      await sw.waitFor();
      await debugSw.waitFor();
      assert.equal(await sw.getAttribute("role"), "switch");
      assert.equal(await sw.innerText(), w.archive);
      assert.equal(await sw.getAttribute("aria-checked"), "false", "archive off unless turned on");
      assert.equal(await sw.getAttribute("title"), w.local, "the local archive's folder and size");
      assert.equal(await debugSw.getAttribute("role"), "switch");
      assert.equal(await debugSw.innerText(), w.debug);
      assert.equal(await debugSw.getAttribute("aria-checked"), "false", "debug off unless turned on");
      assert.equal(await debugSw.getAttribute("title"), w.debugTip);
      const [swBox, sumBox, listBox] = await Promise.all([sw, page.locator("#ledSum"), page.locator("#ledWrap")].map((l) => l.boundingBox()));
      assert(Math.abs(swBox.x + swBox.width - (listBox.x + listBox.width)) <= 4, `the archive switch ends at the list's right edge: ${JSON.stringify([swBox, listBox])}`);
      assert(swBox.y + swBox.height <= listBox.y, "the archive switch is over the list");
      assert(Math.abs(swBox.y + swBox.height / 2 - (sumBox.y + sumBox.height / 2)) <= 3, "on the line of the requests' sum");

      // the archive switch changes only the local archive
      await press(sw, "#view-usage");
      await wait("archive", 1);
      assert.deepEqual(seen.archive[0], { on: true });
      await page.locator('#ledArchive .led-arch-sw[aria-checked="true"]:not([disabled])').waitFor();
      assert.equal(await page.locator("#ledArchive .led-arch-err").count(), 0);
      assert.equal(await page.locator("#ledRequestDebug .led-arch-sw").getAttribute("aria-checked"), "false");
      assert.equal(seen.debug.length, 0, "the archive switch touched request debug");
      await press(page.locator("#ledArchive .led-arch-sw"), "#view-usage");
      await wait("archive", 2);
      assert.deepEqual(seen.archive[1], { on: false });
      await page.locator('#ledArchive .led-arch-sw[aria-checked="false"]:not([disabled])').waitFor();

      // a failed archive save is said beside the archive switch only
      seen.failingArchive = true;
      await press(page.locator("#ledArchive .led-arch-sw"), "#view-usage");
      await wait("archive", 3);
      const archiveErr = page.locator("#ledArchive .led-arch-err");
      await archiveErr.waitFor();
      assert.equal(await archiveErr.innerText(), w.notSaved);
      assert.equal(await archiveErr.getAttribute("title"), w.notSavedWhy);
      assert.equal(await page.locator("#ledRequestDebug .led-arch-err").count(), 0);

      // the debug switch changes only request debug and keeps the archive
      seen.failingDebug = false;
      await press(debugSw, "#view-usage");
      await wait("debug", 1);
      assert.deepEqual(seen.debug[0], { on: true });
      await page.locator('#ledRequestDebug .led-arch-sw[aria-checked="true"]:not([disabled])').waitFor();
      assert.equal(seen.archive.length, 3, "the debug switch touched the request archive");
      assert.equal(await page.locator("#ledRequestDebug .led-arch-err").count(), 0);
      assert.equal(await page.locator("#ledArchive .led-arch-err").count(), 1, "the archive error stayed with the archive");
      await press(page.locator("#ledRequestDebug .led-arch-sw"), "#view-usage");
      await wait("debug", 2);
      assert.deepEqual(seen.debug[1], { on: false });
      await page.locator('#ledRequestDebug .led-arch-sw[aria-checked="false"]:not([disabled])').waitFor();

      // a failed debug save is said beside the debug switch only
      seen.failingDebug = true;
      await press(page.locator("#ledRequestDebug .led-arch-sw"), "#view-usage");
      await wait("debug", 3);
      const debugErr = page.locator("#ledRequestDebug .led-arch-err");
      await debugErr.waitFor();
      assert.equal(await debugErr.innerText(), w.notSaved);
      assert.equal(await debugErr.getAttribute("title"), w.notSavedWhy);
      assert.equal(await page.locator("#ledArchive .led-arch-err").innerText(), w.notSaved);
      assert.equal(seen.fetched, false, "switches read the archive");

      const border = await page.evaluate(() => [...document.querySelectorAll(".led-head, .led-head *")].map((e) => getComputedStyle(e).borderLeftWidth).filter((b) => parseFloat(b) > 1));
      assert.deepEqual(border, [], "no left-border accent");
      const missing = await page.evaluate(() => [
        "Request archive", "Request debug",
        "Off by default. On: collect redacted gateway request and reply bodies locally; Agent turns it off when done. No client history or external upload",
        "Not saved", "Last save failed: {e}",
        "Keeps each call’s headers and bodies, secrets taken out, on this computer in {where}, the oldest removed past {size}",
        "Not in the archive on this computer: it is saved just after the call, the oldest are removed past the archive's size, or the save failed (magpie's log says why)",
      ].flatMap((k) => ["zh", "zh-TW", "ja", "de"].filter((l) => !I18N[l][k]).map((l) => l + " " + k)));
      assert.deepEqual(missing, [], "every string has its Chinese, Japanese and German");
      assert.deepEqual(errors, []);
    });
  }
}
