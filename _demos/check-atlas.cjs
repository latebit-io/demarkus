const assert = require("node:assert/strict")
const { chromium } = require("playwright")

async function headerPositions(page) {
  await page.evaluate(() => document.fonts.ready)
  return page.locator(".masthead a").evaluateAll(links => links.map(link => {
    const {x, y, width, height} = link.getBoundingClientRect()
    return [x, y, width, height]
  }))
}

async function checkNavigation(page) {
  await page.setViewportSize({width: 1440, height: 1200})
  const initial = await headerPositions(page)
  const sections = page.locator(".nav-sections a")
  assert.ok(await sections.evaluateAll(links => {
    const bounds = links.map(link => link.getBoundingClientRect())
    return bounds.length > 1 && bounds.every((box, i) => !i || box.left === bounds[i - 1].right)
  }), "Pointer should move directly between adjacent links")
  const destinations = page.locator(".nav-sections a, .nav-install")
  const routes = await destinations.evaluateAll(links => links.map(link => link.href))
  for (const [index, route] of routes.entries()) {
    await destinations.nth(index).click()
    await page.waitForURL(route)
    assert.deepEqual(await headerPositions(page), initial, route)
    assert.equal(await destinations.nth(index).getAttribute("aria-current"), "page")
  }
  let blocked = 0
  await page.route("**/*.woff2", route => {
    blocked++
    return route.abort()
  })
  await page.locator(".masthead .brand").click()
  assert.deepEqual(await headerPositions(page), initial, "Header without web fonts")
  assert.ok(blocked, "Expected to block a web font request")
}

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
  const browser = await chromium.launch({channel: "chrome", ignoreDefaultArgs: ["--hide-scrollbars"]})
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
    const headline = await page.locator("h1").textContent()
    assert.equal(headline, "Your knowledge, organized.")
    assert.equal(await page.locator('meta[property="og:title"]').getAttribute("content"), headline)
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
    await page.locator(".masthead .brand").click()
    await checkNavigation(page)
    assert.deepEqual(issues, [])
    console.log("Header stability, atlas motion, chapter navigation and agent setup links passed.")
  } finally {
    await browser.close()
  }
}

check(process.argv[2])
