package wall

import (
	"strings"
	"testing"
)

func TestMarkdownDiscussionFormattingAndAttachmentScope(t *testing.T) {
	origin := "https://example.test"
	imageID := strings.Repeat("a", 32)
	fileID := strings.Repeat("b", 32)
	otherID := strings.Repeat("c", 32)
	body := "# Heading\n\n- Item with `inline`\n- **bold**\n\n[link](https://example.test/page)\n\n" +
		"```copy\nprintf '<script>'\n```\n\n> Quote\n\n" +
		"![inline image](attachment:photo%20one.png)\n\n[Download](attachment:report.pdf)\n\n" +
		"![external tracker](https://tracker.test/image.png) ![different post](/images/" + otherID + ")\n\n" +
		"![not an image](attachment:report.pdf)\n\n<script>alert('unsafe')</script>\n\n[unsafe](javascript:alert%281%29)\n"
	result := renderPostMarkdown(Post{Body: body, Images: []ImageRef{{ID: imageID, Name: "photo one.png"}}, Attachments: []AttachmentRef{{ID: fileID, Name: "report.pdf", MIME: "application/pdf"}}}, origin, externalLinksExisting)
	out := string(result.HTML)
	for _, expect := range []string{"<h1", "<ul>", "<li>", "<code>inline</code>", "<strong>bold</strong>", `href="https://example.test/page"`, `data-post-copy`, "Copy text", `data-post-wrap`, "printf &#39;&lt;script&gt;&#39;", "<blockquote", `src="/images/` + imageID + `"`, `href="/attachments/` + fileID + `?download=1"`, "external tracker", "different post", "not an image"} {
		if !strings.Contains(out, expect) {
			t.Fatalf("expected %q in %s", expect, out)
		}
	}
	for _, unexpected := range []string{"<script>", "javascript:", "tracker.test/image", "/images/" + otherID} {
		if strings.Contains(out, unexpected) {
			t.Fatalf("unsafe value %q in %s", unexpected, out)
		}
	}
	if len(result.Images) != 0 || len(result.Attachments) != 0 {
		t.Fatal("inline attachment duplicated in trailing gallery", result)
	}
}

func TestMarkdownAmbiguousFilenameAndAuthorizedAbsoluteImage(t *testing.T) {
	id1, id2, id3 := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	post := Post{Body: "![duplicate](attachment:same.png) ![authorized](https://example.test/attachments/" + id3 + ")",
		Images:      []ImageRef{{ID: id1, Name: "same.png"}, {ID: id2, Name: "same.png"}},
		Attachments: []AttachmentRef{{ID: id3, Name: "unique.jpg", MIME: "image/jpeg"}}}
	result := renderPostMarkdown(post, "https://example.test", externalLinksExisting)
	out := string(result.HTML)
	if strings.Contains(out, "src=\"/images/") || !strings.Contains(out, `src="/attachments/`+id3+`"`) || len(result.Images) != 2 || len(result.Attachments) != 0 {
		t.Fatal(out, result)
	}
}

func TestMarkdownTableKeepsSemanticStructureInsideScrollRegion(t *testing.T) {
	result := renderPostMarkdown(Post{Body: "| # | Name |\n|---|---|\n| 1 | package |"}, "https://example.test", externalLinksExisting)
	out := string(result.HTML)
	for _, want := range []string{`<div class="markdown-table-scroll" tabindex="0" role="region" aria-label="Scrollable Markdown table"><table>`, "<th>#</th>", "<td>1</td>", "<td>package</td>", "</table></div>"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in %s", want, out)
		}
	}
}
