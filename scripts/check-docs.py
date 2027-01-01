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
        self.images = []
        self.feed(text)

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if "id" in attrs:
            self.ids.add(attrs["id"])
        if tag == "a" and "href" in attrs:
            self.links.append(attrs["href"])
        if tag == "img" and "src" in attrs:
            self.images.append((attrs["src"], attrs.get("alt", "")))


root = Path(sys.argv[1]).resolve()
names = {"index.html", "getting-started.html", "install.html", "message-formatting.html", "mcp.html", "cli.html",
         "reconciliation.html", "relations.html", "resources.html", "releases.html",
         "workflows.html", "agents.html", "demonstration.html", "database.html", "site-map.html"}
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
    for src, alt in page.images:
        url = urlsplit(src)
        if not alt.strip():
            errors.append(f"{name}: image without accessible alternate text {src}")
        if url.scheme or url.netloc:
            errors.append(f"{name}: documentation image is not bundled {src}")
        else:
            asset = (root / unquote(url.path)).resolve()
            if not asset.is_relative_to(root) or not asset.is_file():
                errors.append(f"{name}: missing image {src}")
if errors:
    raise SystemExit("\n".join(errors))
print(f"Validated {len(pages)} generated pages and local links.")
