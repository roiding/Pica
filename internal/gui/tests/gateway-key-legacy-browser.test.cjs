// Legacy keys carrying "browser": true from older Magpie stores or backups
// show a clear retired marker in Pica, omit copy/rename/permission badges,
// and only offer allowed cleanup actions (disable while on, reorder, remove).
const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { fixture, confirmKeyAction } = require("./fixtures/caller-keys.cjs");
const { watchSettingsReads, settingsDrawn } = require("./reader.cjs");

const words = {
  en: { tag: "Browser (retired)", more: "Key actions", disable: "Disable key", remove: "Remove", copy: "Copy gateway key" },
  zh: { tag: "浏览器（已停用）", more: "密钥操作", disable: "停用密钥", remove: "移除", copy: "复制网关密钥" },
  "zh-TW": { tag: "瀏覽器（已停用）", more: "金鑰操作", disable: "停用金鑰", remove: "移除", copy: "複製閘道金鑰" },
  ja: { tag: "ブラウザ（廃止）", more: "キーの操作", disable: "キーを無効化", remove: "削除", copy: "ゲートウェイキーをコピー" },
  de: { tag: "Browser (veraltet)", more: "Schlüsselaktionen", disable: "Schlüssel deaktivieren", remove: "Entfernen", copy: "Zugangsschlüssel kopieren" },
};

const keys = () => [
  { id: "server", name: "Server", masked: "sk-magpie-key-…222222" },
  { id: "ext-on", name: "Magpie Browser", masked: "sk-magpie-key-…555555", readOnly: true, browser: true },
  { id: "ext-off", name: "Magpie Browser Off", masked: "sk-magpie-key-…666666", off: true, browser: true, admin: "any", library: "any", models: ["openai/gpt-5"], mcp: ["github"], quotas: true, maxConcurrency: 2, maxSessions: 3 },
];

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const width of [1100, 420]) {
    for (const [lang, w] of Object.entries(words)) {
      test(`${engine} ${width} ${lang}: legacy browser keys show retired marker and only cleanup actions`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const page = await (await browser.newContext({ viewport: { width, height: 700 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(6000);
        page.setDefaultNavigationTimeout(60000);
        const events = [], errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", fixture(lang, "light", events, { lan: true, keys: keys() }));
        await watchSettingsReads(page);
        await page.goto("http://magpie.test/?view=gateway");
        await settingsDrawn(page);
        await page.locator("#gatewayKeys .acc[data-key]").last().waitFor();
        const rows = page.locator("#gatewayKeys .acc[data-key]");
        const row = (id) => page.locator(`#gatewayKeys .acc[data-key="${id}"]`);
        const menuItems = () => page.locator(".row-menu [role=menuitem]").evaluateAll((bs) => bs.map((b) => b.querySelector(".rm-name").firstChild.textContent.trim()));
        const openMenu = async (id) => {
          await row(id).hover();
          await row(id).getByRole("button", { name: w.more, exact: true }).click();
          await page.locator(".row-menu").waitFor();
        };

        await page.mouse.move(0, 0);
        for (const id of ["ext-on", "ext-off"]) {
          const tag = row(id).locator(".key-browser");
          assert.equal((await tag.textContent()).trim(), w.tag);
          assert.ok((await tag.getAttribute("title")).length > 10, "the retired tag explains why");
          assert.equal(await row(id).locator(".rename").count(), 0, `${id} must not allow inline rename`);
          assert.equal(await row(id).getByRole("button", { name: w.copy, exact: true }).count(), 0, `${id} must not offer copy`);
          assert.equal(await row(id).locator(".key-admin, .key-library, .key-models, .key-out, .key-mcp, .key-quotas, .key-conc, .key-sessions, .key-tier, .key-routing, .key-redact, .limit").count(), 0, `${id} must not render editable permission or limit badges`);
        }
        assert.equal(await row("server").getByRole("button", { name: w.copy, exact: true }).count(), 1);

        // Connect must never pick a legacy browser key (copy-key is refused).
        assert.equal(events.filter((e) => e.action === "copy-key" && (e.body.key === "ext-on" || e.body.key === "ext-off")).length, 0);

        // ext-on: menu only has Disable key + Remove, and disabling locks tick and leaves only Remove.
        await openMenu("ext-on");
        assert.deepEqual(await menuItems(), [w.disable, w.remove]);
        assert.equal(await page.locator(".row-menu .rm-sep").count(), 1);
        await page.locator(".row-menu [role=menuitem]").filter({ hasText: w.disable }).click();
        await page.waitForFunction(() => document.querySelector('#gatewayKeys .acc[data-key="ext-on"]')?.classList.contains("off"));
        assert.equal(await row("ext-on").locator(".tick").isDisabled(), true);
        await openMenu("ext-on");
        assert.deepEqual(await menuItems(), [w.remove]);
        assert.equal(await page.locator(".row-menu .rm-sep").count(), 0);
        await page.keyboard.press("Escape");

        // ext-off: tick is disabled and menu only has Remove.
        assert.equal(await row("ext-off").locator(".tick").isDisabled(), true);
        await row("ext-off").locator(".tick").click({ force: true });
        assert.equal(events.filter((e) => e.action === "on-key").length, 0);

        // Reordering and removal remain available for cleanup.
        await row("ext-off").focus();
        await page.keyboard.press("Alt+ArrowUp");
        await page.waitForFunction(() => [...document.querySelectorAll("#gatewayKeys .acc[data-key]")].map((r) => r.dataset.key).join(",") === "server,ext-off,ext-on");
        await confirmKeyAction(page, row("ext-off"), w.remove);
        await page.waitForFunction(() => !document.querySelector('#gatewayKeys .acc[data-key="ext-off"]'));
        assert.equal(await rows.count(), 2);

        assert.deepEqual(events.filter((e) => e.action === "off-key").map((e) => e.body), [{ key: "ext-on" }]);
        assert.deepEqual(events.filter((e) => e.action === "move-key").map((e) => e.body), [{ key: "ext-off", index: 1 }]);
        assert.deepEqual(events.filter((e) => e.action === "remove-key").map((e) => e.body), [{ key: "ext-off" }]);
        assert.equal(events.filter((e) => ["copy-key", "rename-key", "rotate-key", "on-key", "access-key", "admin-key", "library-key", "models-key", "mcp-key"].includes(e.action) && (e.body?.key === "ext-on" || e.body?.key === "ext-off")).length, 0);

        const over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
        assert.ok(over <= 0, `the page scrolls sideways by ${over}px`);
        const rowBox = await row("ext-on").boundingBox(), b = await row("ext-on").locator(".key-browser").boundingBox();
        assert.ok(b.x >= rowBox.x && b.x + b.width <= rowBox.x + rowBox.width + 1, "the retired tag runs out of its row");
        assert.deepEqual(errors, []);
      });
    }
  }
}
