// Run with Node's test runner and Playwright on the module path; see README.md.
// A routing group copied and pasted between magpies, here alone (laincatx
// and earayu on X). A group's menu has Share…, a sheet that copies the
// group as text (groups/share) and nothing else: no link, no publish,
// nothing sent anywhere. A group magpie found can't be copied.
// Import opens a box that takes only that text: it is previewed first
// (groups/preview), each member as it would be here, sent to another
// provider's same model or left out from its menu, and Import adds what
// the preview showed (groups/import, with the picks). Text that is no
// copied group is refused in the reader's language. No click moves the
// page. At 420px, in every language, Chromium and WebKit.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const models = [
  { id: "a/m", name: "m", providerName: "A", icon: "generic" },
  { id: "a/x", name: "x", providerName: "A", icon: "generic" },
  { id: "b/x", name: "x", providerName: "B", icon: "generic" },
];
const info = (ids) => ids.map((id) => ({ id, ready: true }));
const group = (id, name, members, more = {}) => ({ id, name, members, ready: true, memberInfo: info(members), ...more });
const LANGS = ["en", "zh", "zh-TW", "ja", "de"];
const KEYS = ["Share…", "Share {name}", "Copy as text", "Done", "Found by magpie: change it first to make it yours",
  "Its models, routing and rules go; never a key, account or folder",
  "{name} copied: paste it into Import on another magpie's Routing page", "Couldn't copy {name}",
  "Import", "A routing group copied from another magpie", "Paste a group copied as text",
  "A routing group copied as text: its models, routing and rules come with it, never a key", "Preview", "Back", "Cancel",
  "This is not a routing group copied from magpie: paste the text from Copy as text",
  "Not in your magpie", "Leave out", "Left out", "Not in your magpie, left out: {models}", "Added {name}",
  "1 rule left out with them", "1 model left out: not in your magpie"];
const SHARED = '{"magpie":"routing-group","version":1,"group":{"name":"One","members":["a/x","a/m"]}}';
// the calls a copy and a paste make, and none of the sharing that is gone
const CALLS = new Set(["share", "preview", "import"]);

// plan is the preview of a copied group here: a/x is here, with b/x the
// same model; custom/y isn't; a pick in use goes with it
function plan(use) {
  const m = [{ shared: "a/x", here: "a/x", same: ["b/x"] }, { shared: "custom/y", here: "" }];
  if (use && "a/x" in use) m[0].here = use["a/x"];
  return { name: "One", routing: "order", members: m, rules: 1, dropped: 1, empty: !m[0].here };
}

function serve(lang, posts, asked) {
  let list = [
    group("one", "One", ["a/x", "a/m"], { routing: "order" }),
    group("two", "Two", ["a/m"]),
    group("auto-x", "x", ["a/x", "b/x"], { auto: true }),
  ];
  const groups = () => ({ models, pools: [], deciders: [], found: true, groups: list, links: {}, from: {} });
  const state = { agents: [{ id: "claude", name: "Claude Code", path: "/test/claude", fields: [] }], profiles: [], settings: { lang, theme: "light" } };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data, status = 200) => r.fulfill({ status, json: data });
    const body = () => JSON.parse(r.request().postData() || "{}");
    // the editor's dry plan of where requests would go: a read, not a save
    if (url.pathname === "/api/groups/plan") return json({});
    const act = url.pathname.startsWith("/api/groups/") && url.pathname.slice(12);
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return r.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {});
      return json({ mine: true, now: new Date().toISOString(), seq: 1, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/groups") return json(groups());
    if (url.pathname === "/api/copy") { posts.push(["copy", body().text]); return json({}); }
    if (act) {
      asked.push(url.pathname);
      const b = body();
      // what the page reads on its own (a card's savings) isn't a step taken
      if (CALLS.has(act)) posts.push([act, b]);
      switch (act) {
        case "share": return json({ ...groups(), shared: SHARED });
        case "preview": case "import": {
          if (!String(b.text || "").includes("routing-group")) return json({ error: "not shared", code: "share", share: "not_shared", format: "0", models: "" }, 400);
          if (act === "preview") return json({ text: b.text, plan: plan(b.use) });
          list = [...list, group("one-2", "One 2", ["b/x"])];
          return json({ ...groups(), imported: { id: "one-2", name: "One 2", missing: ["custom/y"], instead: [], rules: 1 } });
        }
      }
    }
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await r.fulfill({ body: await fs.readFile(file), contentType });
  };
}

async function open(t, engine, lang) {
  const errors = [], posts = [], asked = [];
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  const page = await (await browser.newContext({ viewport: { width: 420, height: 1800 }, reducedMotion: "reduce" })).newPage();
  t.after(async () => {
    // a step that timed out says what the page threw on the way
    if (errors.length) t.diagnostic("page errors: " + errors.join(" | "));
    if (process.env.ARTIFACT_DIR) {
      await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
      await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${t.name.replace(/\W+/g, "-")}.png`) });
    }
    await browser.close();
  });
  page.setDefaultTimeout(5000);
  page.setDefaultNavigationTimeout(60000);
  // WebKit reports a ResizeObserver round left to the next frame as a
  // page error; see group-duplicate.test.cjs
  page.on("pageerror", (e) => { if (!/^ResizeObserver loop completed with undelivered notifications/.test(e.message)) errors.push(e.stack || e.message); });
  await page.route("**/*", serve(lang, posts, asked));
  // the found groups shown, not folded below the user's (group-pin-found.test.cjs)
  await page.addInitScript(() => localStorage.setItem("magpie.routingFoundOpen", "1"));
  await page.goto("http://magpie.test/?view=groups");
  await page.locator(".rt-groups > .rt-group").nth(1).waitFor();
  // the page settles its own scroll as it loads
  await page.waitForTimeout(500);
  const say = (k, v) => page.evaluate(([k, v]) => t(k, v), [k, v || {}]);
  const status = async (k, v) => {
    const m = await say(k, v);
    await page.waitForFunction((m) => document.querySelector("#status").textContent.includes(m), m);
  };
  const scrolled = () => page.evaluate(() => [...document.querySelectorAll("*")].filter((e) => e.scrollTop).map((e) => [e.id || e.className, e.scrollTop]).join(";") + "|" + scrollX);
  return { page, errors, posts, asked, say, status, scrolled };
}

async function within(loc, what) {
  const b = await loc.boundingBox();
  assert(b && b.x >= 0 && b.x + b.width <= 420, `${what} off the window: ${JSON.stringify(b)}`);
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of LANGS) {
    test(`${engine} ${lang}: a group is copied as text, and nothing leaves this computer`, async (t) => {
      const { page, errors, posts, asked, say, status, scrolled } = await open(t, engine, lang);
      const before = await scrolled();
      const menu = page.locator(".row-menu");

      // a group magpie found isn't the user's to copy
      await page.locator(".rt-group[data-id=auto-x] .main").click({ button: "right" });
      await menu.waitFor();
      // off, saying why under its name
      const off = menu.locator("[role=menuitem].has-why", { hasText: await say("Share…") });
      assert(await off.isDisabled(), "a found group can be copied");
      assert.equal(await off.locator(".rm-why").textContent(), await say("Found by magpie: change it first to make it yours"));
      await page.keyboard.press("Escape");
      await menu.waitFor({ state: "detached" });

      await page.locator(".rt-group[data-id=one] .main").click({ button: "right" });
      await menu.waitFor();
      await within(menu, "menu");
      await menu.getByRole("menuitem", { name: await say("Share…"), exact: true }).click();
      const sheet = page.locator("#modal .rt-gshare");
      await sheet.waitFor();
      await within(sheet, "share sheet");
      assert.equal(await sheet.locator(".ehead b").textContent(), await say("Share {name}", { name: "One" }));
      // nothing to publish, and nothing shared before: no fields, no Stop
      assert.equal(await sheet.locator("input").count(), 0, "a field to publish with");
      assert.equal(await sheet.locator(".rt-gshare-stop").count(), 0, "Stop sharing on a group not shared");
      assert.equal(await sheet.locator(".rt-gshare-link").count(), 0, "a link to the group");
      // the group as text, read from the server and only there
      const text = sheet.locator("textarea.rt-gshare-text");
      await page.waitForFunction(() => document.querySelector(".rt-gshare-text")?.value.includes("routing-group"));
      assert.equal(await text.inputValue(), SHARED);
      assert.equal(await text.getAttribute("readonly"), "");
      assert((await sheet.locator(".hint").textContent()).includes(await say("Its models, routing and rules go; never a key, account or folder")));
      await within(text, "the text");
      assert.equal(await page.evaluate(() => document.querySelector(".rt-gshare-text").scrollWidth <= document.querySelector(".rt-gshare-text").clientWidth + 1), true, "the text runs sideways");

      await sheet.locator(".rt-gshare-copy").click();
      await status("{name} copied: paste it into Import on another magpie's Routing page", { name: "One" });
      assert.deepEqual(posts.splice(0), [["share", { id: "one" }], ["copy", SHARED]]);
      await sheet.getByRole("button", { name: await say("Done"), exact: true }).click();
      await page.waitForFunction(() => !document.querySelector("#modal .rt-gshare"));

      const gone = ["community", "like", "publish", "unpublish", "updates", "passover", "public"];
      assert.deepEqual(asked.filter((p) => gone.some((a) => p.endsWith("/" + a))), [], "a call to the sharing that is gone");
      assert.equal(await scrolled(), before, "a click moved the page");
      if (lang !== "en") {
        const missing = await page.evaluate(([l, ks]) => ks.filter((k) => !I18N[l][k]), [lang, KEYS]);
        assert.deepEqual(missing, [], `every string has its ${lang}`);
      }
      assert.deepEqual(errors, []);
    });

    test(`${engine} ${lang}: a copied group is previewed, picked and imported`, async (t) => {
      const { page, errors, posts, asked, say, status, scrolled } = await open(t, engine, lang);
      const before = await scrolled();
      await page.locator(".rt-gimportbtn").click();
      const text = page.locator(".rt-gimport-text");
      await text.waitFor();
      await within(page.locator(".rt-gimport"), "import box");
      // text only: no link, no card of anybody else's group
      assert.equal(await text.getAttribute("placeholder"), await say("Paste a group copied as text"));
      assert.equal(await page.locator(".rt-gimport .rt-gal-card").count(), 0, "a card in the box");
      assert.equal(await page.locator(".rt-gimport input:not(.rt-gimport-text)").count(), 0, "another way in");
      await text.fill("a group, honest");
      await page.locator(".rt-gfilter").fill("o");
      await page.locator(".rt-gfilter").fill("");
      assert.equal(await text.inputValue(), "a group, honest", "the redraw lost the text");
      await page.locator(".rt-gimport-go").click();
      await status("This is not a routing group copied from magpie: paste the text from Copy as text");
      assert.equal(await text.count(), 1, "a refused text closed the box");
      posts.length = 0;

      await text.fill("```\n" + SHARED + "\n```");
      await page.locator(".rt-gimport-go").click();
      const rows = page.locator(".rt-gimp-m");
      await rows.nth(1).waitFor();
      assert.deepEqual(posts.splice(0), [["preview", { use: {}, text: "```\n" + SHARED + "\n```" }]]);
      assert.equal(await rows.nth(1).locator(".rt-gimp-pick").textContent(), await say("Not in your magpie"));
      const notes = await page.locator(".rt-gimport .rt-gimport-note").allTextContents();
      for (const w of [await say("1 rule left out with them"), await say("1 model left out: not in your magpie")]) assert(notes.includes(w), `${notes.join(" | ")} lacks ${w}`);
      await within(page.locator(".rt-gimport"), "preview");
      // a/x to B's x, then left out: each pick is previewed again
      const pick = rows.nth(0).locator(".rt-gimp-pick");
      const menu = page.locator(".row-menu");
      await pick.click();
      await menu.waitFor();
      await menu.getByRole("menuitem", { name: "B · x", exact: true }).click();
      await page.waitForFunction(() => document.querySelector(".rt-gimp-m .rt-gimp-pick")?.textContent.startsWith("B"));
      assert.deepEqual(posts.splice(0)[0][1].use, { "a/x": "b/x" });
      await pick.click();
      await menu.waitFor();
      await menu.getByRole("menuitem", { name: await say("Leave out"), exact: true }).click();
      await page.waitForFunction((w) => document.querySelector(".rt-gimp-m .rt-gimp-pick")?.textContent === w, await say("Left out"));
      assert(await page.locator(".rt-gimport-go").isDisabled(), "Import with nothing of the group here");
      assert.deepEqual(posts.splice(0)[0][1].use, { "a/x": "" });
      await pick.click();
      await menu.waitFor();
      await menu.getByRole("menuitem", { name: "B · x", exact: true }).click();
      await page.waitForFunction(() => document.querySelector(".rt-gimport-go") && !document.querySelector(".rt-gimport-go").disabled);
      posts.length = 0;

      await page.locator(".rt-gimport-go").click();
      await page.locator(".rt-gimport-done").waitFor();
      assert.deepEqual(posts.splice(0), [["import", { use: { "a/x": "b/x" }, text: "```\n" + SHARED + "\n```" }]]);
      assert.equal(await page.locator(".rt-gimport-done").textContent(), await say("Added {name}", { name: "One 2" }));
      assert.equal(await page.locator(".rt-gimport-missing").textContent(), await say("Not in your magpie, left out: {models}", { models: "custom/y" }));
      await page.locator(".rt-gimport").getByRole("button", { name: await say("Done"), exact: true }).click();
      assert.equal(await page.locator(".rt-gimport").count(), 0, "Done left the box");
      assert((await page.locator(".rt-groups > .rt-group").evaluateAll((rs) => rs.map((r) => r.dataset.id))).includes("one-2"));

      // nothing of the sharing that is gone was asked for
      const gone = ["community", "like", "publish", "unpublish", "updates", "passover", "public"];
      assert.deepEqual(asked.filter((p) => gone.some((a) => p.endsWith("/" + a))), [], "a call to the sharing that is gone");
      assert.equal(await scrolled(), before, "a click moved the page");
      assert.deepEqual(errors, []);
    });
  }
}
