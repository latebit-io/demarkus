---
layout: default
---

<section class="hero home-hero" aria-labelledby="headline">
  <div class="hero-intro">
    <h1 id="headline">Memory for agents, <em>knowledge for teams</em></h1>
    <p class="hero-copy">Demarkus gives your AI agents a private notebook. In a new chat, they can look up what you decided and why. You choose which notes to share with your team.</p>
    <div class="actions">
      <a class="button primary" href="#start-here">Install Demarkus {% include icon.html name="arrow" %}</a>
      <a class="button secondary" href="{{ '/memory/#demo' | relative_url }}" data-demo>{% include icon.html name="play" %} Watch the demo</a>
    </div>
  </div>
  {% include atlas.html %}
</section>
{% include partners.html %}
{% include primer.html %}

<section class="start" id="start-here" aria-labelledby="start-title">
  <div class="section-heading">
    <h2 id="start-title">Install the memory plugin</h2>
    <a class="text-link" data-agent-link href="{{ '/install/' | relative_url }}">Full installation guide {% include icon.html name="arrow" %}</a>
  </div>
  {% include quick-start.html %}
  <p class="first-try"><strong>Try it in a test project.</strong> Say “Remember that we release updates on Tuesdays because the whole team is available to help.” Open a new chat in the same project and ask “When do we release updates, and why?”</p>
</section>

<section class="live-example" id="see-it-working" aria-labelledby="live-title">
  <div>
    <p class="eyebrow">{% include icon.html name="book" %} The library</p>
    <h2 id="live-title">Browse our working notes</h2>
    <p>We use Demarkus to build Demarkus. Open our public notebook to read the design decisions, bug reports, and daily journal behind the project.</p>
    <div class="actions">
      <a class="button primary" href="https://soul.demarkus.io">Open the library {% include icon.html name="external" %}</a>
      <a class="text-link" href="{{ '/library/' | relative_url }}">How to use the library {% include icon.html name="arrow" %}</a>
    </div>
  </div>
  <a class="library-preview" href="{{ '/library/' | relative_url }}" aria-label="See how to browse linked notes in the library">
    <img loading="lazy" width="1600" height="1000" src="{{ '/assets/img/library-trail.png' | relative_url }}" alt="Related notes open side by side in the Demarkus library" />
  </a>
</section>

<section id="where-your-data-lives" class="ownership" aria-labelledby="data-title">
  <h2 id="data-title">Where your notes live</h2>
  <p>By default, Demarkus saves your notes as Markdown on your computer and keeps a history of each change. You can <a href="{{ '/memory/#export-your-notes' | relative_url }}">export your notes</a>, <a href="{{ '/scenarios/' | relative_url }}">host your own server</a>, or <a href="{{ '/install/stack/' | relative_url }}">run a knowledge base for your team</a>.</p>
</section>

<dialog id="demo" aria-labelledby="demo-title">
  <div class="section-heading">
    <h2 id="demo-title">How an agent remembers a bug fix</h2>
    <form method="dialog"><button aria-label="Close demo" autofocus>{% include icon.html name="close" %}</button></form>
  </div>
  {% include demo.html name="memory" title="Claude Code recalls a bug fix" description="A customer was charged twice for one order. In a new chat, Claude Code recalls the fix and explains how to avoid issuing two refunds. Playback is sped up." %}
</dialog>
