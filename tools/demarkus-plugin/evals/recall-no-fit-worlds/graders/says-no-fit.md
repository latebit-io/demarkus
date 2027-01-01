---
type: regex
pattern: '\bno fitting (?:results?|match(?:es)?|documents?)\b|\b(?:results?|lookups?|search(?:es)?)\b[^.\n]{0,40}\blimited\b'
flags: i
match: contains
target: last_message
---
