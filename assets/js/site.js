function setupTabs(container) {
  const picker = container.querySelector(".agent-picker, .map-controls, .chapter-index")
  const isMap = container.hasAttribute("data-map")
  const primer = container.hasAttribute("data-primer")
  const tabs = Array.from(picker.querySelectorAll("a"))
  const panels = tabs.map(tab => document.getElementById(tab.hash.slice(1)))

  function select(current, updateLinks = true) {
    tabs.forEach((tab, index) => {
      const selected = tab === current
      tab.setAttribute("aria-selected", selected)
      tab.tabIndex = selected ? 0 : -1
      panels[index].hidden = !selected
      if (isMap) document.getElementById("trace-" + panels[index].id).classList.toggle("active", selected)
    })
    if (updateLinks && container.hasAttribute("data-agents")) {
      document.querySelectorAll("[data-agent-link]").forEach(link => {
        link.hash = current.hash
      })
    }
  }

  function selectFromLink(event) {
    if (event && event.newURL !== location.href) return
    const index = tabs.findIndex(tab => tab.hash === location.hash)
    if (index < 0) return
    select(tabs[index])
    const target = panels[index]
    target.focus({preventScroll: true})
    if (primer) container.scrollIntoView({block: "center"})
    else target.scrollIntoView({block: "start"})
  }

  picker.setAttribute("role", "tablist")
  if (primer) picker.setAttribute("aria-orientation", "vertical")
  tabs.forEach((tab, index) => {
    tab.setAttribute("role", "tab")
    tab.setAttribute("aria-controls", panels[index].id)
    panels[index].setAttribute("role", "tabpanel")
    panels[index].tabIndex = 0
    tab.addEventListener("click", event => {
      if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return
      event.preventDefault()
      select(tab)
      history.replaceState(history.state, "", tab.hash)
    })
    tab.addEventListener("keydown", event => {
      const keys = {
        ArrowLeft: (index + tabs.length - 1) % tabs.length,
        ArrowRight: (index + 1) % tabs.length,
        " ": index,
        Home: 0,
        End: tabs.length - 1
      }
      if (primer) {
        keys.ArrowUp = keys.ArrowLeft
        keys.ArrowDown = keys.ArrowRight
      }
      if (!Object.hasOwn(keys, event.key)) return
      event.preventDefault()
      const next = tabs[keys[event.key]]
      next.focus()
      next.click()
    })
  })
  select(tabs[0], false)
  selectFromLink()
  window.addEventListener("hashchange", selectFromLink)
}

function enableCopy(pre, index) {
  const snippet = document.createElement("div")
  snippet.className = "snippet"
  pre.before(snippet)
  const button = document.getElementById("copy-button").content.firstElementChild.cloneNode(true)
  if (!pre.id) pre.id = "command-" + (index + 1)
  button.setAttribute("aria-describedby", pre.id)
  snippet.append(pre, button)
  const label = button.querySelector("span")
  let reset
  button.addEventListener("click", async () => {
    clearTimeout(reset)
    try {
      await navigator.clipboard.writeText(pre.textContent.trimEnd())
      label.textContent = "Copied"
    } catch {
      const selection = window.getSelection()
      selection.selectAllChildren(pre)
      label.textContent = "Copy manually"
    }
    reset = setTimeout(() => { label.textContent = "Copy" }, 2500)
  })
}

function setupContents(nav) {
  const headings = Array.from(document.querySelectorAll("main h2[id]"))
  if (headings.length < 2) return
  for (const heading of headings) {
    const link = document.createElement("a")
    link.href = "#" + heading.id
    link.textContent = heading.textContent
    nav.append(link)
  }
  nav.hidden = false
  const links = nav.querySelectorAll("a")
  let current
  function highlight() {
    const atBottom = window.scrollY + window.innerHeight >= document.documentElement.scrollHeight - 1
    let index = headings.length - 1
    if (atBottom) {
      const target = headings.findIndex(h => h.matches(":target") && h.getBoundingClientRect().top >= 0)
      if (target >= 0) index = target
    } else {
      while (index > 0 && headings[index].getBoundingClientRect().top > 100) index--
    }
    if (current === links[index]) return
    current?.removeAttribute("aria-current")
    current = links[index]
    current.setAttribute("aria-current", "location")
    if (current.offsetTop < nav.scrollTop || current.offsetTop + current.offsetHeight > nav.scrollTop + nav.clientHeight) {
      nav.scrollTop = current.offsetTop - nav.clientHeight / 2
    }
  }
  window.addEventListener("scroll", highlight, {passive: true})
  window.addEventListener("resize", highlight)
  window.addEventListener("hashchange", highlight)
  highlight()
}

function setupDemo(link) {
  const dialog = document.getElementById("demo")
  if (!dialog.showModal) return
  const video = dialog.querySelector("video")
  link.setAttribute("aria-haspopup", "dialog")
  link.addEventListener("click", event => {
    if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    dialog.showModal()
    video.play().catch(() => video.focus())
  })
  dialog.addEventListener("click", event => {
    if (event.target === dialog) dialog.close()
  })
  dialog.addEventListener("close", () => {
    video.pause()
    video.currentTime = 0
  })
}

function setupAtlas(atlas) {
  const button = atlas.querySelector(".motion-toggle")
  const reduced = matchMedia("(prefers-reduced-motion: reduce)")
  function setMotion() {
    button.hidden = reduced.matches
    atlas.classList.toggle("animated", !reduced.matches)
  }
  setMotion()
  reduced.addEventListener("change", setMotion)
  button.addEventListener("click", () => {
    const paused = atlas.classList.toggle("paused")
    button.setAttribute("aria-label", paused ? "Play animation" : "Pause animation")
  })
  new IntersectionObserver(([entry]) => {
    atlas.classList.toggle("offscreen", !entry.isIntersecting)
  }).observe(atlas)
}

document.querySelectorAll(".atlas").forEach(setupAtlas)
document.querySelectorAll("[data-agents], [data-map], [data-primer]").forEach(setupTabs)
document.querySelectorAll(".agent-guide pre, .copyable pre").forEach(enableCopy)
document.querySelectorAll(".contents").forEach(setupContents)
document.querySelectorAll("[data-demo]").forEach(setupDemo)
document.querySelectorAll("[data-watch]").forEach(link => {
  const video = document.querySelector("#demo video")
  let directFocus = false
  function handlePlaybackKey(event) {
    if (event.key === "Tab") directFocus = false
    if (!directFocus || event.key !== " " || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return
    event.preventDefault()
    event.stopPropagation()
    if (event.type !== "keyup") return
    if (video.paused) video.play().catch(() => video.focus())
    else video.pause()
  }
  const player = video.closest("figure")
  player.addEventListener("keydown", handlePlaybackKey, true)
  player.addEventListener("keyup", handlePlaybackKey, true)
  video.addEventListener("blur", () => { directFocus = false })
  video.addEventListener("pointerdown", () => { directFocus = false })
  link.addEventListener("click", event => {
    if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    directFocus = true
    if (location.hash !== link.hash) history.pushState(history.state, "", link.hash)
    video.scrollIntoView({ block: "center" })
    video.focus({ preventScroll: true })
    video.play().catch(() => video.focus())
  })
})

function setupSearch(search) {
  const field = search.querySelector("input")
  const status = search.querySelector("[role=status]")
  const directory = document.getElementById("directory")
  const empty = directory.querySelector(".no-guides")
  const groups = Array.from(directory.querySelectorAll(".guide-group"))
  const guides = Array.from(directory.querySelectorAll("li"), item => ({
    item,
    text: (item.textContent + " " + item.dataset.terms).toLowerCase()
  }))

  function filter() {
    const query = field.value.toLowerCase()
      .replace(/\$?demarkus-(memory|knowledge):/g, "")
      .replace(/[\/`]/g, " ").trim()
    const words = query.split(/\s+/)
    let count = 0
    for (const {item, text} of guides) {
      item.hidden = !words.every(word => text.includes(word))
      if (!item.hidden) count++
    }
    for (const group of groups) group.hidden = !group.querySelector("li:not([hidden])")
    empty.hidden = count > 0
    status.textContent = query ? count + (count === 1 ? " result" : " results") : ""
  }

  search.hidden = false
  if (navigator.platform.startsWith("Mac")) search.querySelector("kbd").textContent = "⌘ K"
  document.addEventListener("keydown", event => {
    if (event.key.toLowerCase() === "k" && (event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey) {
      event.preventDefault()
      field.focus()
      field.select()
    }
  })
  field.addEventListener("input", filter)
  field.addEventListener("keydown", event => {
    if (event.key === "Enter" && !event.isComposing) {
      directory.querySelector("li:not([hidden]) a")?.focus()
    }
  })
  empty.querySelector("button").addEventListener("click", () => {
    field.value = ""
    filter()
    field.focus()
  })
  window.addEventListener("pageshow", filter)
  filter()
}

document.querySelectorAll(".find-guide").forEach(setupSearch)
