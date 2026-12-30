---
layout: default
---

<section class="hero home-hero" aria-labelledby="headline">
  <div class="hero-intro">
    <h1 id="headline">Your knowledge, <em>organized.</em></h1>
    <p class="hero-copy">Give AI agents memory across sessions and access to team knowledge. Use our plugins or <a href="{{ '/memory/#agent-architecture' | relative_url }}">connect your own agent</a> through MCP.</p>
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
  <p class="first-try"><strong>Try it in a test project.</strong> Tell your agent, “Remember that we release on Tuesdays because the whole team is around if something breaks.” Start a new session in the same project and ask, “When do we release, and why?”</p>
</section>

<section class="ownership" id="usefulness" aria-labelledby="usefulness-title">
  <h2 id="usefulness-title">Memory helps agents do better work</h2>
  <div>
    <p>We put memory to the test in 435 coding agent runs and 346 blind code reviews. On work that depended on earlier project decisions:</p>
    <ul>
      <li><p><strong>120 of 120 runs passed every hidden test</strong> with memory, 0 of 120 without.</p></li>
      <li><p><strong>100 of 120 changes were ready to merge</strong> with memory, 0 of 100 without.</p></li>
      <li><p><strong>20 corrections needed</strong> with memory, 322 without.</p></li>
      <li><p><strong>Approved work cost 44% less and took 36% less time</strong> with memory, across five tasks that needed project knowledge.</p></li>
    </ul>
    <p class="first-try">December 2026, Claude Sonnet 5.6. The six tasks needed rules found only in the project’s notes. On two tasks that didn’t, both sides passed every run. Claude Opus 5.6 did the reviews.</p>
    <div class="actions"><a class="text-link" href="{{ '/blog/does-memory-help-coding-agents/' | relative_url }}">See the tests and the data {% include icon.html name="arrow" %}</a></div>
  </div>
</section>

<section class="live-example" id="see-it-working" aria-labelledby="live-title">
  <div>
    <p class="eyebrow">{% include icon.html name="book" %} The library</p>
    <h2 id="live-title">Inside the Demarkus project</h2>
    <p>We use Demarkus to build Demarkus. Browse our daily journal, see which bugs we’ve fixed, or read the reasoning behind a design decision.</p>
    <div class="actions">
      <a class="button primary" href="https://soul.demarkus.io">Open the library {% include icon.html name="external" %}</a>
      <a class="text-link" href="{{ '/library/' | relative_url }}">How to use the library {% include icon.html name="arrow" %}</a>
    </div>
  </div>
  <a class="library-preview" href="{{ '/library/' | relative_url }}" aria-label="See how to follow links between knowledge documents in the library">
    <img loading="lazy" width="1600" height="1000" src="{{ '/assets/img/library-trail.png' | relative_url }}?v={{ site.time | date: '%s' }}" alt="The project index and Architecture open side by side, with the reading trail below" />
  </a>
</section>

<section id="where-your-data-lives" class="ownership" aria-labelledby="data-title">
  <h2 id="data-title">Where your knowledge lives</h2>
  <p>By default, Demarkus stores your knowledge documents as Markdown on your computer and keeps a history of every change. You can <a href="{{ '/scenarios/' | relative_url }}">host your own server</a> or <a href="{{ '/install/stack/' | relative_url }}">run a knowledge base for your team</a>.</p>
</section>

<dialog id="demo" aria-labelledby="demo-title">
  <div class="section-heading">
    <h2 id="demo-title">How an agent remembers a bug fix</h2>
    <form method="dialog"><button aria-label="Close demo" autofocus>{% include icon.html name="close" %}</button></form>
  </div>
  {% include demo.html name="memory" title="Claude Code recalls a bug fix" description="A customer was charged twice for one order. In a new chat, Claude Code recalls the fix and explains how to avoid issuing two refunds. Playback is sped up." %}
</dialog>
