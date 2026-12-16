const {chromium} = require("playwright")
const {join} = require("node:path")
const {mkdirSync, writeFileSync} = require("node:fs")

function engrave({size, ink, mode}) {
  const sheet = document.createElement("canvas")
  sheet.width = sheet.height = size
  const pen = sheet.getContext("2d")
  const image = pen.createImageData(size, size)
  let seed = 1983
  const grain = () => {
    seed = (1664525 * seed + 1013904223) >>> 0
    return seed / 4294967296
  }
  for (let row = 0; row < size; row++) {
    for (let col = 0; col < size; col++) {
      const x = 2 * (col + .5) / size - 1
      const y = 2 * (row + .5) / size - 1
      const r = x * x + y * y
      if (r > 1) continue
      const z = Math.sqrt(1 - r)
      const light = Math.max(0, .43 * z - .57 * x - .69 * y)
      const u = .924 * x + .383 * y
      const v = .924 * y - .383 * x
      const stipple = Math.cos(u * 237) + Math.sin(v * 237)
      const line = Math.cos((v + .24 * z) * 118)
      const shade = Math.pow(light, 1.85)
      const texture = .5 * (grain() - .5)
      const layer = mode === "etch" ? .72 - shade * 1.58 + line + texture * .6
        : 1.92 - shade * 2.8 + stipple + texture
      if (layer < 0 && r < .985) continue
      const offset = (row * size + col) * 4
      image.data[offset] = ink[0]
      image.data[offset + 1] = ink[1]
      image.data[offset + 2] = ink[2]
      image.data[offset + 3] = grain() > .019 ? 248 : 115
    }
  }
  pen.putImageData(image, 0, 0)
  return sheet.toDataURL("image/png").split(",")[1]
}

async function run() {
  const output = join(__dirname, "..", "assets", "atlas")
  mkdirSync(output, {recursive: true})
  const browser = await chromium.launch({channel: "chrome"})
  try {
    const page = await browser.newPage()
    for (const [name, size, ink, mode] of [
      ["sun", 1024, [239, 67, 22], "dots"],
      ["moon", 512, [32, 33, 29], "etch"]
    ]) {
      const image = await page.evaluate(engrave, {size, ink, mode})
      writeFileSync(join(output, name + ".png"), Buffer.from(image, "base64"))
    }
  } finally {
    await browser.close()
  }
}

run()
