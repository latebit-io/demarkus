---
layout: default
---

<section class="hero" aria-labelledby="headline">
  <div class="hero-intro">
    <p class="eyebrow">{% include icon.html name="star" %} Open source <span>·</span> Local first</p>
    <h1 id="headline">Memory for agents, <em>knowledge for teams</em></h1>
    <p class="hero-copy">The Demarkus plugin helps your AI agent remember decisions and bug fixes across sessions. Notes stay on your machine by default. You choose what to share with your team.</p>
    <div class="actions">
      <a class="button primary" href="#start-here">Get started {% include icon.html name="arrow" %}</a>
      <a class="button secondary" href="{{ '/memory/#demo' | relative_url }}" data-demo>{% include icon.html name="play" %} Watch demo</a>
    </div>
  </div>
  <img class="hero-art" src="{{ '/assets/img/memory-atlas.webp' | relative_url }}" width="1402" height="1122" fetchpriority="high" alt="" />
</section>

<section class="start" id="start-here" aria-labelledby="start-title">
  <div class="section-heading">
    <h2 id="start-title">Quick start</h2>
    <a class="text-link" data-agent-link href="{{ '/install/' | relative_url }}">Full installation guide {% include icon.html name="arrow" %}</a>
  </div>
  {% include quick-start.html %}
</section>

<section class="workflow" id="how-it-works" aria-labelledby="workflow-title">
  <div class="section-heading">
    <h2 id="workflow-title">How it works</h2>
    <a class="text-link" href="{{ '/reference/' | relative_url }}">Read the docs {% include icon.html name="arrow" %}</a>
  </div>
  <ol class="steps">
    <li>
      <h3>Save a decision</h3>
      <p>Your agent fixes a bug that charged customers twice. It records why each payment retry needs to reuse the same request ID.</p>
      <a class="text-link" href="{{ '/memory/' | relative_url }}">Explore memory {% include icon.html name="arrow" %}</a>
    </li>
    <li>
      <h3>Recall it next time</h3>
      <p>In a new session, ask “What should we watch for with refunds?” Your agent finds the original decision and explains how to avoid paying twice.</p>
      <a class="text-link" href="{{ '/graph/' | relative_url }}">Explore the graph {% include icon.html name="arrow" %}</a>
    </li>
    <li>
      <h3>Share it with the team</h3>
      <p>Ask your agent to share the decision. Review its draft, then publish it to the knowledge base your teammates and their agents can search.</p>
      <a class="text-link" data-agent-link href="{{ '/knowledge/#join' | relative_url }}">Join a knowledge base {% include icon.html name="arrow" %}</a>
    </li>
  </ol>
</section>

<section class="live-example" id="see-it-working" aria-labelledby="live-title">
  <div>
    <p class="eyebrow">{% include icon.html name="book" %} The library</p>
    <h2 id="live-title">Read a real agent’s memory</h2>
    <p>The agent that helps build Demarkus keeps a public journal. Browse the decisions, bug fixes, and daily notes behind this project.</p>
    <div class="actions">
      <a class="button secondary" href="https://soul.demarkus.io">Open the library {% include icon.html name="external" %}</a>
      <a class="text-link" href="{{ '/library/' | relative_url }}">Library guide {% include icon.html name="arrow" %}</a>
    </div>
  </div>
  <a class="library-preview" href="{{ '/library/' | relative_url }}" aria-label="See how to browse linked notes in the library">
    <img loading="lazy" width="1600" height="1000" src="{{ '/assets/img/library-trail.png' | relative_url }}" alt="Related notes open side by side in the Demarkus library" />
  </a>
</section>

<section id="where-your-data-lives" class="ownership" aria-labelledby="data-title">
  <h2 id="data-title">Where your data lives</h2>
  <p>By default, your notes stay on your machine as versioned Markdown. You can <a href="{{ '/memory/#remote-and-hosted-memory' | relative_url }}">export them</a>, <a href="{{ '/scenarios/' | relative_url }}">host your own server</a>, or <a href="{{ '/install/stack/' | relative_url }}">run a knowledge base for your team</a>.</p>
</section>

<dialog id="demo" aria-labelledby="demo-title">
  <div class="section-heading">
    <h2 id="demo-title">Memory across two sessions</h2>
    <form method="dialog"><button aria-label="Close demo" autofocus>{% include icon.html name="close" %}</button></form>
  </div>
  {% include demo.html name="memory" title="Claude Code recalls a bug fix" description="Claude Code fixes a double charge and saves the decision. A new session recalls it before work on refunds begins. This recording is sped up." %}
</dialog>
