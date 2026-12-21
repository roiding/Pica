// Run with Node's test runner and Playwright on the module path; see README.md.
// A sync setup copied as text (WJaunita45604 on X): Copy setup in the open
// sync form copies the text magpie seals with the passphrase; on another
// computer, pasting the text into the form asks for that passphrase, says a
// wrong one in the reader's language, and with the right one opens the
// Nutstore WebDAV setup and saves it. The form has no backend picker any
// more, and nothing is saved until Turn on. The API is faked; nothing is
// synced or sealed here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { openPart } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const NUTSTORE = "https://dav.jianguoyun.com/dav/";
const TEXT = "magpie-sync:eyJmb3JtYXQiOiJtYWdwaWUtZGF0YSJ9AbCdEf0123456789";
const opened = { url: NUTSTORE, user: "me", "password": "app-pw", keys: true, agents: true, library: false, signIns: true };

function serve(lang, on, posts) {
  const settings = { theme: "light", lang, tray: "panel", version: "test", dir: "/tmp/magpie", gateway: "http://127.0.0.1:3425", visionModels: [], imageGenModels: [], fx: { rate: 7.2, stale: false } };
  const sync = on ? { on: true, kind: "webdav", url: NUTSTORE, user: "me", passwordSet: true, passphraseSet: true, keys: true, agents: true, library: true, last: "2026-11-13T08:00:00Z" }
    : { on: false, keys: true, agents: true, library: true };
  return async (route) => {
    const request = route.request();
    const pathname = new URL(request.url()).pathname;
    const json = (data, status = 200) => route.fulfill({ status, json: data });
    if (pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:${JSON.stringify(lang)},theme:"light",web:false};` });
    if (pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (pathname === "/api/settings") return json(settings);
    if (pathname === "/api/usage/quotas") return json([]);
    if (pathname === "/api/groups") return json({ groups: [], models: [] });
    if (pathname === "/api/plugins") return json({ plugins: [] });
    if (pathname === "/api/davsync") return json(sync);
    if (pathname.startsWith("/api/davsync/") || pathname === "/api/copy") {
      const body = request.postDataJSON();
      posts.push({ path: pathname, body });
      if (pathname === "/api/davsync/setup-text") return json({ text: TEXT });
      if (pathname === "/api/copy") return json({});
      if (pathname === "/api/davsync/setup-open") {
        if (body.passphrase !== "correct horse") return json({ error: "the passphrase doesn't open this setup: type the one sync uses on the other computer" }, 400);
        return json(opened);
      }
      if (pathname === "/api/davsync/save") return json({ ...sync, on: true, kind: "webdav", url: body.url, user: body.user, passwordSet: true, passphraseSet: true, keys: true, agents: body.agents, library: body.library });
      return json(sync);
    }
    if (pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, pathname === "/" ? "index.html" : pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    return route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const launch = (engine) => engine === "webkit" ? webkit.launch() : chromium.launch({ channel: process.env.PLAYWRIGHT_CHANNEL || "chromium" });
const press = (loc) => loc.evaluate((b) => b.click());

async function open(engine, lang, width, on, t) {
  const browser = await launch(engine);
  t.after(() => browser.close());
  const page = await (await browser.newContext({ viewport: { width, height: 700 }, reducedMotion: "reduce" })).newPage();
  page.setDefaultTimeout(5000);
  page.setDefaultNavigationTimeout(60000);
  const errors = [], posts = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route("**/*", serve(lang, on, posts));
  await page.goto("http://magpie.test/");
  await page.locator("#prefs").click();
  await openPart(page, "sync");
  const first = page.locator("#syncList .row.pref").first();
  await first.waitFor({ state: "visible" });
  await press(first.locator(".val button").last());
  const form = page.locator("#syncList .sync-form");
  await form.waitFor({ state: "visible" });
  return { page, form, errors, posts };
}

const said = (page, s) => page.evaluate((x) => t(x), s);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const [lang, width] of [["en", 900], ["zh", 900], ["zh-TW", 900], ["ja", 900], ["de", 900], ["en", 440], ["zh", 440]]) {
    test(`${engine} ${lang} ${width}px: Copy setup copies the sealed text`, async (t) => {
      const { page, form, errors, posts } = await open(engine, lang, width, true, t);
      const copy = form.locator(".bar .sync-copy");
      assert.equal((await copy.textContent()).trim(), await said(page, "Copy setup"));
      if (lang !== "en") assert.notEqual((await copy.textContent()).trim(), "Copy setup");
      await press(copy);
      for (let i = 0; i < 40 && !posts.some((p) => p.path === "/api/copy"); i++) await page.waitForTimeout(50);
      assert.deepEqual(posts.find((p) => p.path === "/api/copy")?.body, { text: TEXT });
      assert.ok(await form.evaluate((f) => f.scrollWidth <= f.clientWidth + 1), "the form's bar fits");
      assert.deepEqual(errors, []);
    });

    test(`${engine} ${lang} ${width}px: a pasted setup asks for its passphrase and saves the Nutstore setup`, async (t) => {
      const { page, form, errors, posts } = await open(engine, lang, width, false, t);
      // no Copy setup while sync is off: there is nothing to copy
      assert.equal(await form.locator(".bar .sync-copy").count(), 0);
      const field = form.locator("input").first();
      const serverPass = form.locator("input[type=password]").first();
      const phrase = form.locator("input[type=password]:visible").last();
      const note = form.locator(".editor-error");
      assert.equal(await serverPass.inputValue(), "", "the password is not guessed before the setup opens");
      const pasted = await field.evaluate((i, s) => {
        i.focus();
        const dt = new DataTransfer();
        dt.setData("text/plain", s);
        const e = new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true });
        i.dispatchEvent(e);
        return e.defaultPrevented;
      }, "on the other computer:\n" + TEXT.slice(0, 30) + "\n" + TEXT.slice(30));
      assert.equal(pasted, true);
      assert.equal(await field.inputValue(), "", "the text isn't typed into the form");
      const pastedSaid = await said(page, "Setup pasted: type the passphrase and save or preview");
      for (let i = 0; i < 40 && (await note.textContent()) !== pastedSaid; i++) await page.waitForTimeout(50);
      assert.equal(await note.textContent(), pastedSaid);
      assert.ok(await note.evaluate((n) => n.classList.contains("note")));
      assert.ok(!posts.some((p) => p.path === "/api/davsync/setup-open"), "nothing asked without a passphrase");

      await press(form.locator(".bar .primary"));
      const needPhrase = await said(page, "Type the passphrase for the setup you pasted");
      for (let i = 0; i < 40 && (await note.textContent()) !== needPhrase; i++) await page.waitForTimeout(50);
      assert.equal(await note.textContent(), needPhrase);
      assert.ok(await note.evaluate((n) => !n.classList.contains("note")));
      assert.ok(!posts.some((p) => p.path === "/api/davsync/setup-open"), "nothing asked before a passphrase is typed");

      await phrase.fill("wrong horse");
      await press(form.locator(".bar .primary"));
      const wrong = await said(page, "the passphrase doesn't open this setup: type the one sync uses on the other computer");
      if (lang !== "en") assert.notEqual(wrong, "the passphrase doesn't open this setup: type the one sync uses on the other computer");
      for (let i = 0; i < 40 && (await note.textContent()) !== wrong; i++) await page.waitForTimeout(50);
      assert.equal(await note.textContent(), wrong);
      assert.ok(await note.evaluate((n) => !n.classList.contains("note")));
      assert.ok(posts.some((p) => p.path === "/api/davsync/setup-open" && p.body.passphrase === "wrong horse"));
      assert.equal(await serverPass.inputValue(), "", "a failed open fills no password");

      // the right one, then straight to Turn on: the setup is opened first
      await phrase.fill("correct horse");
      await press(form.locator(".bar .primary"));
      for (let i = 0; i < 60 && !posts.some((p) => p.path === "/api/davsync/save"); i++) await page.waitForTimeout(50);
      const save = posts.find((p) => p.path === "/api/davsync/save")?.body;
      assert.ok(save, "saved");
      assert.equal(save.url, NUTSTORE);
      assert.equal(save.user, "me");
      assert.equal(save["password"], "app-pw");
      assert.equal(save.passphrase, "correct horse");
      assert.equal(save.agents, true);
      assert.equal(save.library, false, "the setup's library choice was filled in");
      for (const gone of ["endpoint", "region", "pathStyle", "keys", "signIns", "memory"]) {
        assert.equal(Object.hasOwn(save, gone), false, `save still sends removed ${gone}`);
      }
      const asks = posts.filter((p) => p.path === "/api/davsync/setup-open");
      assert.ok(asks.length >= 2 && asks.every((p) => p.body.text.includes(TEXT.slice(30))));
      assert.deepEqual(errors, []);
    });

    test(`${engine} ${lang} ${width}px: the form offers only the official Nutstore server`, async (t) => {
      const { page, form, errors } = await open(engine, lang, width, false, t);
      assert.equal(await form.locator(".segs").count(), 0, "a removed backend picker is still shown");
      assert.equal(await form.locator(".hint", { hasText: NUTSTORE }).count(), 1, "the fixed Nutstore address is not shown");
      assert.equal(await form.locator("label", { hasText: "Sync to" }).count(), 0, "the removed Sync to picker is still shown");
      assert.deepEqual(errors, []);
    });
  }
}
