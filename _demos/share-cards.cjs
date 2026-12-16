const { chromium } = require("playwright")
const { mkdirSync } = require("node:fs")
const { join } = require("node:path")

const origin = process.argv[2]
const output = join(__dirname, "..", "assets", "share")

async function render(page, url) {
  if (new URL(url).origin !== new URL(origin).origin) throw new Error(url)
  await page.goto(url)
  const card = await page.evaluate(async () => {
    const title = document.querySelector("h1")
    const logo = document.querySelector(".brand")
    const art = document.querySelector(".universe-plate, .hero-art")
    const category = document.querySelector(".hero .eyebrow")?.innerText || "The Demarkus blog"
    const label = document.createElement("p")
    label.className = "eyebrow"
    label.textContent = category
    const domain = document.createElement("span")
    domain.textContent = "demarkus.io"
    const header = document.createElement("header")
    header.append(logo, domain)
    const text = document.createElement("div")
    if (!document.querySelector(".home-hero")) text.append(label)
    text.append(title)
    const main = document.createElement("main")
    main.append(text, art)
    document.body.replaceChildren(header, main)
    await document.fonts.ready
    await logo.querySelector("img").decode()
    return document.querySelector('meta[property="og:image"]').content.split("/").pop()
  })
  await page.addStyleTag({content: `
    :root { scrollbar-gutter: auto; }
    body { padding: 0 54px; }
    header, main { display: flex; align-items: center; justify-content: space-between; }
    header { height: 120px; color: var(--accent); border-bottom: 1px solid var(--ink); font: 22px var(--mono); }
    header .brand { font-size: 38px; }
    header .brand img { width: 60px; height: 60px; }
    main { height: 485px; }
    main > div { width: 53%; }
    .eyebrow { font-size: 17px; margin-bottom: 27px; }
    h1 { font: 450 67px/1.1 var(--display); letter-spacing: -.035em; }
    h1 em { display: block; font-style: normal; }
    main > .hero-art, main > .universe-plate { width: 48%; flex-shrink: 0; }
    .label::after { display: none; }
  `})
  await page.evaluate(async () => {
    const title = document.querySelector("h1")
    await document.fonts.ready
    let size = 67
    while (title.offsetHeight > size * 2.3 && size > 46) title.style.fontSize = --size + "px"
    if (title.offsetHeight > size * 2.3) throw new Error(title.innerText)
  })
  await page.screenshot({ path: join(output, card), quality: 96, type: "jpeg" })
}

async function run() {
  if (!origin) throw new Error("Provide the URL of a local Pages build")
  mkdirSync(output, { recursive: true })
  const browser = await chromium.launch({channel: "chrome"})
  try {
    const page = await browser.newPage({viewport: {width: 1200, height: 630}, reducedMotion: "reduce"})
    await page.goto(origin)
    const routes = await page.locator(".nav-sections a, .nav-install").evaluateAll(links => links.map(a => a.href))
    await page.goto(new URL("/blog/", origin).href)
    const posts = await page.locator(".essays a").evaluateAll(links => links.map(a => a.href))
    for (const url of [origin, ...routes, ...posts]) await render(page, url)
  } finally {
    await browser.close()
  }
}

run()
