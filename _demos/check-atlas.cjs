const assert = require("node:assert/strict")
const { chromium } = require("playwright")

async function checkJumps(page, links, selected) {
  const targets = await page.locator(links).evaluateAll(items => items.map(item => item.hash))
  assert.ok(targets.length, links)
  for (const target of targets) {
    await page.locator(links + '[href="' + target + '"]').click()
    const panel = page.locator(target)
    await panel.waitFor({state: "visible"})
    await page.waitForFunction(hash => document.activeElement === document.querySelector(hash), target)
    assert.equal(await page.locator(selected).getAttribute("href"), target)
    assert.ok(await panel.evaluate(element => {
      const bounds = element.getBoundingClientRect()
      return bounds.top >= 0 && bounds.top < innerHeight
    }), target + " should be in view")
  }
}

async function check(origin) {
  if (!origin) throw new Error("Provide the URL of a local Pages build")
  const browser = await chromium.launch({channel: "chrome"})
  try {
    const issues = []
    const page = await browser.newPage({viewport: {width: 1280, height: 800}, reducedMotion: "no-preference"})
    page.setDefaultTimeout(5000)
    page.on("pageerror", error => issues.push(error.message))
    page.on("response", response => {
      if (response.status() >= 400) issues.push(response.url())
    })
    await page.goto(origin)
    await page.evaluate(() => document.fonts.ready)
    assert.equal(await page.locator("h1").textContent(), "Memory for agents, knowledge for teams")
    await page.locator(".motion-toggle").press("Space")
    assert.equal(await page.locator(".motion-toggle").getAttribute("aria-label"), "Play animation")
    await page.emulateMedia({reducedMotion: "reduce"})
    await page.locator(".motion-toggle").waitFor({state: "hidden"})
    await checkJumps(page, ".atlas .label", ".chapter-index [aria-selected=true]")
    await page.locator("#chapter-universe").press("ArrowDown")
    assert.equal(await page.locator(".chapters section:visible").getAttribute("id"), "soul")
    await checkJumps(page, ".partners a", ".agent-picker [aria-selected=true]")
    await page.reload()
    const section = new URL(page.url()).hash
    assert.equal(await page.locator(".agent-picker [aria-selected=true]").getAttribute("href"), section)
    assert.deepEqual(issues, [])
    console.log("Atlas motion, chapter navigation and agent setup links passed.")
  } finally {
    await browser.close()
  }
}

check(process.argv[2])
