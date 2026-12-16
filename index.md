---
layout: default
---

<section class="hero" aria-labelledby="headline">
  <div class="hero-intro">
    <p class="eyebrow">{% include icon.html name="star" %} Open source <span>·</span> Runs locally</p>
    <h1 id="headline">Memory for agents, <em>knowledge for teams</em></h1>
    <p class="hero-copy">Demarkus gives your AI agents a project notebook. They save decisions as you work and find them again in new chats. You choose what to share with your team.</p>
    <div class="actions">
      <a class="button primary" href="#start-here">Get started {% include icon.html name="arrow" %}</a>
      <a class="button secondary" href="{{ '/memory/#demo' | relative_url }}" data-demo>{% include icon.html name="play" %} Watch the demo</a>
    </div>
  </div>
  {% include atlas.html %}
</section>

<section class="start" id="start-here" aria-labelledby="start-title">
  <div class="section-heading">
    <h2 id="start-title">Install the memory plugin</h2>
    <a class="text-link" data-agent-link href="{{ '/install/' | relative_url }}">Full installation guide {% include icon.html name="arrow" %}</a>
  </div>
  {% include quick-start.html %}
  <p class="first-try"><strong>Try it out.</strong> In a test project, say “Remember that we use UTC for timestamps.” Open a new chat and ask “Which time zone do we use?”</p>
</section>

<section class="workflow" id="how-it-works" aria-labelledby="workflow-title">
  <div class="section-heading">
    <h2 id="workflow-title">How it works</h2>
    <a class="text-link" href="{{ '/reference/' | relative_url }}">Browse the docs {% include icon.html name="arrow" %}</a>
  </div>
  <ol class="steps">
    <li>
      <h3>Save a fix</h3>
      <p>You fix a bug that charged a customer twice. Your agent notes why it happened and how reusing the same request ID prevents a second charge.</p>
      <a class="text-link" href="{{ '/memory/' | relative_url }}">How memory works {% include icon.html name="arrow" %}</a>
    </li>
    <li>
      <h3>Pick up in a new chat</h3>
      <p>Later, ask “How can we avoid refunding someone twice?” Your agent finds the payment fix and explains how the same rule applies.</p>
      <a class="text-link" href="{{ '/graph/' | relative_url }}">See how notes connect {% include icon.html name="arrow" %}</a>
    </li>
    <li>
      <h3>Share what you learned</h3>
      <p>Ask your agent to draft a note for the team. Once you approve it, your teammates and their agents can find it in your shared knowledge base.</p>
      <a class="text-link" data-agent-link href="{{ '/knowledge/#join' | relative_url }}">Join a knowledge base {% include icon.html name="arrow" %}</a>
    </li>
  </ol>
</section>

<section class="live-example" id="see-it-working" aria-labelledby="live-title">
  <div>
    <p class="eyebrow">{% include icon.html name="book" %} The library</p>
    <h2 id="live-title">Read our project journal</h2>
    <p>Our agent helps us build Demarkus. We’ve made its notes public so you can follow a bug from the first report to the fix.</p>
    <div class="actions">
      <a class="button secondary" href="https://soul.demarkus.io">Open the library {% include icon.html name="external" %}</a>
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
    <h2 id="demo-title">How your agent remembers a fix</h2>
    <form method="dialog"><button aria-label="Close demo" autofocus>{% include icon.html name="close" %}</button></form>
  </div>
  {% include demo.html name="memory" title="Claude Code recalls a bug fix" description="Claude Code saves a fix for a double charge, then finds it in a new chat about refunds. We’ve sped up the recording." %}
</dialog>
