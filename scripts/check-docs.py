"""Check generated documentation's local navigation and anchors."""
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import unquote, urlsplit
import sys


class Page(HTMLParser):
    def __init__(self, text):
        super().__init__(convert_charrefs=True)
        self.ids = set()
        self.links = []
        self.feed(text)

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if "id" in attrs:
            self.ids.add(attrs["id"])
        if tag == "a" and "href" in attrs:
            self.links.append(attrs["href"])


root = Path(sys.argv[1]).resolve()
names = {"index.html", "getting-started.html", "install.html", "message-formatting.html", "mcp.html", "cli.html",
         "reconciliation.html", "relations.html", "resources.html", "releases.html"}
pages = {p.name: Page(p.read_text(encoding="utf-8")) for p in root.glob("*.html")}
assert names == pages.keys(), f"Unexpected page inventory: {pages.keys()}"
errors = []
for name, page in pages.items():
    for href in page.links:
        url = urlsplit(href)
        if url.scheme or url.netloc:
            continue
        target = unquote(url.path) or name
        if target not in pages:
            errors.append(f"{name}: missing page {href}")
        elif url.fragment and unquote(url.fragment) not in pages[target].ids:
            errors.append(f"{name}: missing fragment {href}")
if errors:
    raise SystemExit("\n".join(errors))
print(f"Validated {len(pages)} generated pages and local links.")
