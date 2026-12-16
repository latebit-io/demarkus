---
layout: default
title: Blog
description: How we built Demarkus, from the first local project notebook to a shared knowledge base for teams.
permalink: /blog/
---

# Blog

How we built Demarkus and what we learned along the way.

{% if site.posts.size == 0 %}
_No posts yet._
{% else %}
<ul class="post-list">
{% for post in site.posts %}
  <li>
    <a href="{{ post.url | relative_url }}">{{ post.title }}</a>
    {% if post.description %}<p>{{ post.description }}</p>{% endif %}
    <span class="post-date">{{ post.date | date: "%B %-d, %Y" }}</span>
  </li>
{% endfor %}
</ul>
{% endif %}
