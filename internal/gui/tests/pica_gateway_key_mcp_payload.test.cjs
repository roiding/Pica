// Pica keeps gateway keys able to use only the MCP servers and tools
// picked for them. The menu sends the exact "mcp-key" payload when it
// closes: a server whole, one tool, "No MCP server" and "All MCP servers".
// No built-in Image MCP tool is restored; only the generic UI contract.
const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { fixture } = require("./fixtures/caller-keys.cjs");

const words = {
  en: {
    item: "MCP servers",
    label: "MCP servers this key may use",
    all: "All MCP servers",
    none: "No MCP server",
    only: "Only these MCP servers and tools: github",
    withTool: "Only these MCP servers and tools: github, github/create_issue",
  },
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const width of [1100, 420]) {
    for (const [lang, w] of Object.entries(words)) {
      test(`${engine} ${width} ${lang}: a gateway key sends the MCP servers and tools picked for it`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width, height: 700 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(6000);
      page.setDefaultNavigationTimeout(60000);
      const events = [], errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", fixture(lang, "light", events, { lan: true, keyHolds: { server: { mcp: ["github"] } } }));
      await page.goto("http://magpie.test/?view=gateway");
      await page.locator("#gatewayKeys .acc[data-key]").last().waitFor();
      const row = (id) => page.locator(`#gatewayKeys .acc[data-key="${id}"]`);
      const badge = (id) => row(id).getByRole("button", { name: w.label, exact: true });

      // A key held to one server shows the badge; a free one has none,
      // not even on hover, and gets it from the row's menu.
      await page.mouse.move(0, 0);
      assert.equal((await badge("server").textContent()).trim(), "github");
      assert.equal(await badge("server").getAttribute("title"), w.only);
      await row("work").hover();
      assert.equal(await row("work").locator(".key-mcp").count(), 0);
      const view = page.locator("#view-gateway");
      const scrolled = async () => [await view.evaluate((v) => v.scrollTop), await page.evaluate(() => window.scrollY)];
      const at = await scrolled();

      await row("work").locator(".gw-key-more").click();
      await page.locator(".row-menu").getByRole("menuitem", { name: w.item, exact: true }).click();
      const menu = page.locator(".proto-menu");
      await menu.waitFor();
      assert.equal(await page.locator("select").count(), 0, "a native select");
      assert.equal((await menu.locator(".pm-head").textContent()).trim(), w.label);
      assert.equal(await menu.locator(".pm-item.on").count(), 1, "All MCP servers is ticked for a free key");

      await menu.locator('.pm-item:has(.pm-name:text-is("github"))').click();
      await menu.locator('.pm-item:has(.pm-note:text-is("github/create_issue"))').click();
      assert.equal(events.filter((e) => e.action === "mcp-key").length, 0, "a pick was sent before the menu closed");
      await page.keyboard.press("Escape");
      await menu.waitFor({ state: "detached" });
      assert.deepEqual(events.filter((e) => e.action === "mcp-key").map((e) => e.body), [{ key: "work", mcp: ["github", "github/create_issue"] }]);
      await page.waitForFunction((title) => document.querySelector('#gatewayKeys .acc[data-key="work"] .key-mcp')?.title === title, w.withTool);

      // "No MCP server" and "All MCP servers" are the two boundaries.
      await row("server").hover();
      await badge("server").click();
      await menu.waitFor();
      await menu.locator(".pm-item", { hasText: w.none }).click();
      await page.keyboard.press("Escape");
      await menu.waitFor({ state: "detached" });
      assert.deepEqual(events.filter((e) => e.action === "mcp-key").at(-1).body, { key: "server", mcp: ["-"] });
      await page.waitForFunction((none) => document.querySelector('#gatewayKeys .acc[data-key="server"] .key-mcp')?.textContent.trim() === none, w.none);
      assert.equal(await badge("server").getAttribute("title"), w.none);
      await badge("server").click();
      await menu.waitFor();
      await menu.locator(".pm-item", { hasText: w.all }).first().click();
      await menu.waitFor({ state: "detached" });
      assert.deepEqual(events.filter((e) => e.action === "mcp-key").at(-1).body, { key: "server", mcp: [] });
      await page.waitForFunction(() => !document.querySelector('#gatewayKeys .acc[data-key="server"] .key-mcp'));
      assert.deepEqual(await scrolled(), at, "a click moved the page");
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1), true, "the page scrolls sideways");
      assert.deepEqual(errors, []);
      });
    }
  }
}
