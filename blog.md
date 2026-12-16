---
layout: collection
title: Blog
description: How we built Demarkus, from the first local project notebook to a shared knowledge base for teams.
permalink: /blog/
art: blog
compact: true
anchor: blog
kicker: The Demarkus blog
headline: Building
accent: Demarkus
intro: We started with a notebook for one agent. Here’s how it grew into a shared library of project decisions, and what we learned along the way.
---

<div class="essays">
  {% for post in site.posts %}
    <article>
      <a href="{{ post.url | relative_url }}">
        <time datetime="{{ post.date | date: '%Y-%m-%d' }}" class="eyebrow">{{ post.date | date: "%B %-d, %Y" }}</time>
        <div>
          <h2>{{ post.title }}</h2>
          <p class="band-intro">{{ post.description }}</p>
        </div>
        {% include icon.html name="arrow" %}
      </a>
    </article>
  {% endfor %}
</div>
