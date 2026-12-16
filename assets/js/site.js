function setupAgents(container) {
  const picker = container.querySelector(".agent-picker")
  const tabs = Array.from(picker.querySelectorAll("a"))
  const panels = tabs.map(tab => document.getElementById(tab.hash.slice(1)))

  function select(current, updateLinks = true) {
    tabs.forEach((tab, index) => {
      const selected = tab === current
      tab.setAttribute("aria-selected", selected)
      tab.tabIndex = selected ? 0 : -1
      panels[index].hidden = !selected
    })
    if (updateLinks) {
      document.querySelectorAll("[data-agent-link]").forEach(link => {
        link.hash = current.hash
      })
    }
  }

  function selectFromLink() {
    const requested = tabs.find(tab => tab.hash === location.hash)
    if (requested) select(requested)
  }

  picker.setAttribute("role", "tablist")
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
  const headings = document.querySelectorAll(".prose > h2[id]")
  if (headings.length < 2) return
  for (const heading of headings) {
    const link = document.createElement("a")
    link.href = "#" + heading.id
    link.textContent = heading.textContent
    nav.append(link)
  }
  nav.hidden = false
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
document.querySelectorAll("[data-agents]").forEach(setupAgents)
document.querySelectorAll(".agent-guide pre, .copyable pre").forEach(enableCopy)
document.querySelectorAll(".contents").forEach(setupContents)
document.querySelectorAll("[data-demo]").forEach(setupDemo)
