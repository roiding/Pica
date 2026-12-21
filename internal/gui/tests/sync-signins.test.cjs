// Run with Node's test runner and Playwright on the module path; see README.md.
// Sign-ins in sync and backups (qianxunji and curtinp118 on Discord: a VPS
// restored from a backup had to sign in to every subscription again).
// Pica carries every sign-in with sync and with whole backups; the forms no
// longer offer a sign-ins tick:
// - Sync's form: the line under Advanced says every sync carries sign-ins,
//   and Save posts no signIns flag.
// - Export: the passphrase's line says all keys and sign-ins are in it, and
//   Export posts no signIns flag. Moving the ones a copy can't carry stays
//   under Advanced, off unless picked; Export posts moveSignIns true and
//   says which moved.
// - Import: the result says how many sign-ins were added, updated and kept
//   as they are here.
// - Back up by itself: every backup carries sign-ins; turning backups on
//   with no passphrase set asks for one (twice, the same), posting on
//   true with the hours and passphrase; the head line says what the
//   backup carries and that anyone with a backup and the passphrase can
//   use accounts and keys, there is no Sign-ins in backups row, each
//   version that has them says so, and a restore says what its sign-ins
//   did, or that another passphrase sealed them.
// In all five languages, at 1100 and 420px, Chromium and WebKit, nothing
// wider than the window. The API is faked; nothing is synced or backed up.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { reach, openPart } = require("./reader.cjs");
const { strings } = require("./strings.cjs");

const assets = path.resolve(__dirname, "../assets");
const { I18N } = strings();
const tr = (lang, k, vars = {}) => {
  const s = lang === "en" ? k : I18N[lang][k];
  assert.equal(typeof s, "string", `${lang} has ${JSON.stringify(k)}`);
  return s.replace(/\{(\w+)\}/g, (_, v) => vars[v]);
};

const hourAgo = new Date(Date.now() - 3600e3).toISOString();
const base = { on: true, kind: "webdav", url: "https://dav.jianguoyun.com/dav/", user: "me", passwordSet: true, passphraseSet: true, keys: true, agents: true, library: true, signIns: true, last: new Date(Date.now() - 60000).toISOString() };
const backups = [{ name: "magpie-20261102-010000-auto.json", made: hourAgo, reason: "auto", providers: 3, size: 900, signIns: true }];
// stay: sign-ins their vendor lets one computer use, left where the file
// was made (EKvan on Discord: WorkBuddy, Huawei Cloud, MiniMax and Qoder
// looked lost after an import)
// local: sign-ins taken from the vendor's app there, renewed only from it
// (EKvan on Discord: his CodeArts accounts lapsed after a move)
const signInsResult = { added: 2, updated: 1, kept: 1, codex: true, stay: ["Qoder", "WorkBuddy"], local: ["Huawei Cloud CodeArts"] };

function serve(lang, posts) {
  const settings = {
    theme: "light", lang, tray: "panel", version: "test", dir: "/tmp/magpie",
    gateway: "http://127.0.0.1:3425", visionModels: [], imageGenModels: [],
    fx: { rate: 7.2, stale: false },
  };
  let sync = { ...base };
  let auto = { on: false, needsPassphrase: true, passphrase: false, signIns: true, hours: 24, keep: 7, dir: "/home/me/auto-backups", custom: false, backups };
  return async (route) => {
    const request = route.request();
    const pathname = new URL(request.url()).pathname;
    const json = (data) => route.fulfill({ json: data });
    const post = () => { const body = request.postDataJSON(); posts.push({ path: pathname, body }); return body; };
    if (pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (pathname === "/api/settings") return json(settings);
    if (pathname === "/api/usage/quotas") return json([]);
    if (pathname === "/api/groups") return json({ groups: [], models: [] });
    if (pathname === "/api/plugins") return json({ plugins: [] });
    if (pathname === "/api/davsync") return json(sync);
    if (pathname === "/api/davsync/save") {
      const b = post();
      sync = { ...sync, signIns: b.signIns ?? sync.signIns };
      return json(sync);
    }
    if (pathname === "/api/backup/export") {
      const b = post();
      // moved: the sign-ins a copy can't carry go in the file, and this
      // computer lets them go (EKvan on Discord)
      if (b.moveSignIns) return json({ path: "/home/me/magpie-2.magpie-backup", signIns: 3, signInsMoved: ["MiniMax Code", "Qoder"], signInsLocal: ["Huawei Cloud CodeArts"] });
      return json({ path: "/home/me/magpie.magpie-backup", signIns: 3, signInsStay: ["MiniMax Code", "Qoder"] });
    }
    if (pathname === "/api/backup/import") { post(); return json({ Added: 1, Replaced: 0, Profiles: 0, Agents: 0, SignIns: signInsResult, Usage: 12 }); }
    if (pathname === "/api/autobackup") return json(auto);
    if (pathname.startsWith("/api/autobackup/")) {
      const b = post();
      if (pathname.endsWith("/set") && (b.signIns !== undefined || b.on !== undefined || b.passphrase)) {
        auto = { ...auto, signIns: b.signIns ?? auto.signIns, on: b.on ?? auto.on, hours: b.hours ?? auto.hours,
          passphrase: auto.passphrase || !!b.passphrase, needsPassphrase: b.passphrase ? false : auto.needsPassphrase };
      }
      if (pathname.endsWith("/restore")) return json({ view: auto, before: "", result: { Added: 0, Replaced: 1, Profiles: 0, Agents: 0, SignInsLocked: true } });
      return json(auto);
    }
    if (pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, pathname === "/" ? "index.html" : pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    return route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

async function noneWider(page) {
  const wide = await page.evaluate(() => {
    const out = [];
    if (document.scrollingElement.scrollWidth > innerWidth) out.push("page " + document.scrollingElement.scrollWidth);
    for (const r of document.querySelectorAll("#syncList .row.pref, #syncList .sync-form")) {
      const b = r.getBoundingClientRect();
      if (b.right > innerWidth + 0.5) out.push((r.querySelector(".name")?.textContent || r.className) + " " + b.right);
    }
    return out;
  });
  assert.deepEqual(wide, [], "wider than the window");
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const width of [1100, 420]) {
    for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
      const w = (k, vars) => tr(lang, k, vars);
      test(`${engine} ${width}px ${lang}: sign-ins always go with sync and automatic backups, and each place says what they let in`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        const page = await (await browser.newContext({ viewport: { width, height: 800 }, reducedMotion: "reduce" })).newPage();
        const errors = [], posts = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang, posts));
        t.after(async () => {
          if (process.env.ARTIFACT_DIR) {
            await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
            await page.screenshot({ path: path.join(process.env.ARTIFACT_DIR, `${engine}-${width}-${lang}-sync-signins.png`), fullPage: true });
          }
          await browser.close();
        });
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const posted = (p) => posts.filter((x) => x.path === p).at(-1)?.body;
        const waitPost = async (p) => {
          for (let i = 0; i < 250 && !posted(p); i++) await page.waitForTimeout(20);
          return posted(p);
        };
        const click = async (loc) => { await reach(page, loc); await loc.click(); };

        await page.goto("http://magpie.test/");
        await page.locator("#prefs").click();
        await openPart(page, "sync");
        const list = page.locator("#syncList");
        const exact = (s) => new RegExp("^" + s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "$");
        const rowNamed = (name) => list.locator(".row.pref").filter({ has: page.locator(".name", { hasText: exact(name) }) });
        const first = list.locator(".row.pref").first();
        await first.waitFor({ state: "visible" });
        assert.ok(!(await first.textContent()).includes(w("sign-ins")), "the synced row's status does not list its parts");

        // Sync's form: sign-ins are always carried, and the hint says so
        await click(first.locator("button", { hasText: exact(w("Edit")) }));
        let form = list.locator(".sync-form");
        assert.equal(await form.locator("label.tick", { hasText: w("Sign-ins: subscription accounts and plugin sign-ins") }).count(), 0, "the removed sign-ins tick is still shown");
        assert.equal(await form.locator("details.sync-advanced").evaluate((d) => d.open), false, "Advanced open with nothing in it set");
        await click(form.locator("details.sync-advanced summary"));
        const say = form.locator(".sync-signins-say");
        await say.waitFor({ state: "visible" });
        assert.equal(await say.textContent(), w("Every sync carries subscription and plugin sign-ins, sealed with the passphrase. Anyone with the passphrase and the server's file can use those accounts. An account used on two computers can be signed out on one when the other renews it."));
        await noneWider(page);
        await form.locator("input[type=password]").last().fill("correct horse");
        await click(form.locator("button.primary"));
        assert.equal(Object.hasOwn(await waitPost("/api/davsync/save"), "signIns"), false, "the form posted a removed signIns flag");
        await form.waitFor({ state: "detached" });
        // opened again, no tick came back and the hint still says what sync carries
        await click(first.locator("button", { hasText: exact(w("Edit")) }));
        form = list.locator(".sync-form");
        assert.equal(await form.locator("label.tick", { hasText: w("Sign-ins: subscription accounts and plugin sign-ins") }).count(), 0);
        await click(form.locator("details.sync-advanced summary"));
        assert.equal(await form.locator(".sync-signins-say").isVisible(), true);
        await click(first.locator("button", { hasText: exact(w("Close")) }));
        await form.waitFor({ state: "detached" });

        // Export
        const exportRow = rowNamed(w("Export"));
        await click(exportRow.locator("button"));
        form = list.locator(".sync-form");
        assert.equal(await form.locator("label.tick", { hasText: w("With the sign-ins: subscription accounts and plugin sign-ins") }).count(), 0, "the removed export sign-ins tick is still shown");
        const passHint = form.locator(".hint", { hasText: w("Needed to open the file: all keys and sign-ins are in it, sealed. Anyone with the file and the passphrase can use those accounts, so pick a strong one.") });
        await passHint.waitFor();
        const [p1, p2] = [form.locator("input[type=password]").nth(0), form.locator("input[type=password]").nth(1)];
        // the usage history goes unless unticked (JasonLeeForOnly on Discord)
        assert.equal(await form.locator("label.tick", { hasText: w("With the usage history") }).locator("input").isChecked(), true);
        await p1.fill("correct horse");
        await p2.fill("correct horse");
        await noneWider(page);
        await click(form.locator("button.primary"));
        const exported = await waitPost("/api/backup/export");
        assert.deepEqual(exported, { pass: "correct horse", library: true, skills: true, mcp: true, moveSignIns: false, usage: true, agentFiles: false });
        assert.equal(Object.hasOwn(exported, "signIns"), false, "Pica's export no longer sends a removed sign-ins flag");
        assert.equal(Object.hasOwn(exported, "memory"), false, "Pica's export keeps no memory part");
        await form.locator(".done").first().waitFor();
        const saved = await form.locator(".done").allTextContents();
        const stayEx = w("Not in the file: the sign-ins of {names}. Each works on one computer at a time, so they stay signed in here. To take them along, export with Advanced › Move the sign-ins ticked.", { names: ["MiniMax Code", "Qoder"].join(w(", ")) });
        assert.ok(saved.includes(stayEx), `${stayEx} in ${saved.join(" | ")}`);
        // the line points at the move, in the fold's own name: asked to sign
        // in again, EKvan (Discord) read an import as having signed him out
        assert.ok(stayEx.includes(w("Advanced")), `${stayEx} names ${w("Advanced")}`);
        await noneWider(page);
        await click(exportRow.locator("button"));

        // Export, moving the sign-ins a copy can't carry: one tick under
        // Advanced, off unless picked, and shown without another tick.
        await click(exportRow.locator("button"));
        form = list.locator(".sync-form");
        const adv = form.locator("details.sync-library-parts");
        assert.equal(await adv.evaluate((d) => d.open), false, "Export's Advanced open");
        await click(adv.locator("summary"));
        const mvLabel = form.locator("label.tick.sync-move-signins");
        const mv = mvLabel.locator("input");
        assert.equal(await mv.count(), 1, "the move-signins tick is under Export's Advanced");
        assert.equal(await mvLabel.isVisible(), true, "the move-signins tick shows without another tick");
        assert.equal(await mv.isChecked(), false, "the move on before picked");
        const libTick = form.locator("label.tick", { hasText: w("With the library: instructions, MCP servers, skills, hooks, subagents and Claude plugins") }).locator("input");
        await click(libTick);
        assert.equal(await adv.isVisible(), true, "Advanced stays for the move-signins tick with the library off");
        assert.equal(await mvLabel.isVisible(), true, "the move-signins tick stays with the library off");
        await click(libTick);
        await click(mvLabel);
        assert.equal(await mv.isChecked(), true, "the move-signins tick did not turn on");
        await form.locator("input[type=password]").nth(0).fill("correct horse");
        await form.locator("input[type=password]").nth(1).fill("correct horse");
        await noneWider(page);
        posts.length = 0;
        await click(form.locator("button.primary"));
        const movedPost = await waitPost("/api/backup/export");
        assert.equal(Object.hasOwn(movedPost, "signIns"), false, "the moved export posted a removed sign-ins flag");
        assert.equal(movedPost?.moveSignIns, true);
        await form.locator(".done").first().waitFor();
        const movedSaid = await form.locator(".done").allTextContents();
        const movedLine = w("Moved into the file: the sign-ins of {names}. This computer no longer uses them. Import the file on one computer only.", { names: ["MiniMax Code", "Qoder"].join(w(", ")) });
        assert.ok(movedSaid.includes(movedLine), `${movedLine} in ${movedSaid.join(" | ")}`);
        const localLine = w("{names}: the sign-ins taken from the vendor's app on this computer renew only from that app, so they stay here. On the other computer, sign in to them in Providers › Add a provider, with the browser or with the app there.", { names: "Huawei Cloud CodeArts" });
        assert.ok(movedSaid.includes(localLine), `${localLine} in ${movedSaid.join(" | ")}`);
        assert.equal(movedSaid.length, 3, `only where it was saved, what moved and what can't: ${movedSaid.join(" | ")}`);
        await noneWider(page);
        await click(exportRow.locator("button"));

        // Import
        await click(rowNamed(w("Import")).locator("button"));
        form = list.locator(".sync-form");
        assert.equal(await form.locator("label.tick", { hasText: w("Bring in the sign-ins too, when the file has them") }).count(), 0, "the removed import sign-ins tick is still shown");
        assert.equal(await form.locator("label.tick", { hasText: w("Bring in the usage history too, merged with the one here") }).locator("input").isChecked(), true);
        await form.locator("input[type=file]").setInputFiles({ name: "magpie.magpie-backup", mimeType: "application/octet-stream", buffer: Buffer.from("sealed") });
        await form.locator(".fname", { hasText: "magpie.magpie-backup" }).waitFor();
        await form.locator("input[type=password]").fill("correct horse");
        await click(form.locator("button.primary"));
        const imported = await waitPost("/api/backup/import");
        assert.equal(Object.hasOwn(imported, "signIns"), false, "import no longer sends a removed sign-ins flag");
        assert.equal(imported?.usage, true);
        const done = form.locator(".done");
        await done.first().waitFor();
        const lines = await done.allTextContents();
        for (const l of [w("Sign-ins: {added} added, {updated} updated, {kept} kept as they are here", { added: 2, updated: 1, kept: 1 }),
          w("One kept as it is here was renewed later here, or is the account the agent itself is signed in with."),
          w("Codex is signed in with the backup's account."),
          w("Not in the file: the sign-ins of {names}. Each works on one computer at a time, so they are still signed in on the computer the file was made on. To use them here, export there with Advanced › Move the sign-ins ticked, or sign in to them in Providers › Add a provider.", { names: ["Qoder", "WorkBuddy"].join(w(", ")) }),
          w("{names}: the sign-ins taken from the vendor's app on the computer the file was made on renew only from that app, so they don't last here. Sign in to them here in Providers › Add a provider, with the browser or with the app on this computer.", { names: "Huawei Cloud CodeArts" }),
          w("Usage history: {n} calls added", { n: 12 })]) assert.ok(lines.includes(l), `${l} in ${lines.join(" | ")}`);
        const stayIm = lines.find((l) => l.includes("Qoder") && l.includes("WorkBuddy"));
        assert.ok(stayIm?.includes(w("Advanced")), `${stayIm} names ${w("Advanced")}`);
        await noneWider(page);
        await click(rowNamed(w("Import")).locator("button"));

        // Back up by itself
        const auto = rowNamed(w("Back up by itself"));
        await auto.waitFor();
        assert.equal(await auto.locator(".who > .sub").textContent(), w("Off until a passphrase is set: every backup is sealed with it"));
        assert.equal(await rowNamed(w("Sign-ins in backups")).count(), 0, "the removed sign-ins toggle is still shown");
        await click(auto.locator(".segs .opt", { hasText: exact(w("1 week")) }));
        const ask = list.locator(".auto-backup-phrase");
        await ask.waitFor();
        assert.equal(posts.filter((p) => p.path === "/api/autobackup/set").length, 0, "turned on before a passphrase");
        await ask.locator("input[type=password]").nth(0).fill("pp");
        await ask.locator("input[type=password]").nth(1).fill("other");
        await click(ask.locator("button.primary"));
        await ask.locator(".editor-error", { hasText: w("The two passphrases differ") }).waitFor();
        await ask.locator("input[type=password]").nth(1).fill("pp");
        await noneWider(page);
        await click(ask.locator("button.primary"));
        assert.deepEqual(await waitPost("/api/autobackup/set"), { on: true, hours: 168, passphrase: "pp" });
        await page.waitForFunction((s) => [...document.querySelectorAll("#syncList .auto-backup .sub")].some((x) => x.textContent === s),
          w("Your providers, settings and profiles with their API keys, and the sign-ins, sealed with a passphrase, into a folder on this computer. Anyone with a backup and the passphrase can use those accounts and keys."));
        assert.equal(await ask.count(), 0);
        assert.equal(await rowNamed(w("Sign-ins in backups")).count(), 0, "the removed sign-ins toggle came back");
        // the versions are folded under Versions until it is clicked
        await click(rowNamed(w("Versions")).locator(".auto-backup-fold"));
        const version = list.locator(".auto-backup-version").first();
        assert.ok((await version.locator(".sub").textContent()).includes(w("sign-ins")));
        // a restore: asked, then says the sign-ins were sealed with another
        await click(version.locator("button"));
        const confirm = page.locator(".auto-backup-ask");
        await confirm.waitFor();
        assert.ok((await confirm.textContent()).includes(w("Its sign-ins are put in where they were renewed later than the ones here; none here is removed.")));
        await confirm.locator("button.primary").click();
        await page.locator(".auto-backup-said", { hasText: w("This backup's sign-ins are sealed with another passphrase, so they were left out.") }).first().waitFor();
        await noneWider(page);
        assert.deepEqual(errors, []);
      });
    }
  }
}
