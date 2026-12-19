---
layout: collection
title: Blog
description: How we built Demarkus, from personal project memory to a knowledge base shared across teams.
permalink: /blog/
art: blog
compact: true
anchor: blog
kicker: The Demarkus blog
headline: Building
accent: Demarkus
intro: We wanted our agents to remember why we made a decision. Then a teammate on another project needed the same answer. These are the stories behind Demarkus.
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
