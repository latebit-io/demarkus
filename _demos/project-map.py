"""Build the interactive diagram from the September 2026 project snapshot."""
from collections import Counter, defaultdict
import json
from math import cos, sin, sqrt
from pathlib import Path
from xml.etree import ElementTree

ROOT = Path(__file__).resolve().parents[1]
GROUPS = {
    "#7A7A88": (159, 228, 140, 175),
    "#4C8DFF": (383, 198, 104, 84),
    "#3DDC97": (414, 57, 91, 49),
    "#E8A838": (340, 103, 83, 68),
    "#9B7DFF": (627, 139, 134, 105),
    "#3DB8D8": (563, 352, 147, 80),
    "#E07070": (744, 298, 26, 37),
    "#6E6E7A": (357, 375, 96, 63),
    "#D878A8": (718, 337, 50, 40),
    "#C8A227": (728, 231, 56, 54),
}
LANDMARKS = {
    191: ("index", 391, 221, 1, 79),
    97: ("roadmap", 311, 80, 29, 13),
    25: ("architecture", 532, 339, 10, 8),
    121: ("journal", 144, 197, 1, 88),
    80: ("debugging", 252, 336, 24, 3),
    35: ("plugin", 622, 129, 25, 0),
}


def extract():
    tree = ElementTree.parse(ROOT / "demarkus-soul-graph.svg")
    lines = tree.findall(".//{*}line")
    nodes = tree.findall(".//{*}circle")[:261]
    numbers = {(node.get("cx"), node.get("cy")): i for i, node in enumerate(nodes)}
    links = [(numbers[line.get("x1"), line.get("y1")],
              numbers[line.get("x2"), line.get("y2")]) for line in lines]
    if len(numbers) != 261 or len(links) != 840:
        raise ValueError("Check the new snapshot before regenerating the map")
    return [node.get("fill") for node in nodes], links


def arrange(colors):
    sizes = Counter(colors)
    sequence = Counter()
    result = []
    for index, color in enumerate(colors):
        cx, cy, width, height = GROUPS[color]
        n = sequence[color]
        sequence[color] += 1
        if index in LANDMARKS:
            _, x, y, _, _ = LANDMARKS[index]
        else:
            distance = sqrt((n + .5) / sizes[color])
            angle = 2.39996323 * n + cx
            x = round(cx + distance * width * cos(angle))
            y = round(cy + distance * height * sin(angle))
        result.append(f"{x} {y}")
    return result


def generate():
    colors, links = extract()
    positions = arrange(colors)
    incoming = Counter(b for _, b in links)
    outgoing = Counter(a for a, _ in links)

    def path(pairs):
        return "".join(f"M{positions[a]}L{positions[b]}" for a, b in sorted(set(pairs)))

    dots = defaultdict(list)
    for i, point in enumerate(positions):
        size = min(8, 3 + round(sqrt(incoming[i] + outgoing[i]) * 1.1))
        dots[size].append(f"M{point}h.01")

    diagram = {
        "paths": path(links),
        "points": [{"width": w, "d": "".join(dots[w])} for w in sorted(dots)],
        "notes": {},
    }
    for i, (slug, x, y, citations, refs) in LANDMARKS.items():
        if (incoming[i], outgoing[i]) != (citations, refs):
            raise ValueError(f"Check the node ID for {slug}")
        neighbors = {j for link in links if i in link for j in link} - {i}
        diagram["notes"][slug] = {
            "x": x, "y": y, "incoming": citations, "outgoing": refs,
            "links": path(pair for pair in links if i in pair),
            "neighbors": "".join(f"M{positions[j]}h.01" for j in sorted(neighbors)),
        }
    (ROOT / "_data/project_map.json").write_text(json.dumps(diagram, indent=2) + "\n")


if __name__ == "__main__":
    generate()
