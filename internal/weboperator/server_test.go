package weboperator

import "testing"

func TestExtractArticle(t *testing.T) {
	htmlDoc := `
<html>
  <head>
    <title>Steam Security Alert</title>
    <meta name="description" content="Short summary here">
    <meta property="og:site_name" content="Example News">
    <meta property="article:published_time" content="2026-03-18T12:00:00Z">
  </head>
  <body>
    <article>
      <h1>Steam Security Alert</h1>
      <p>This is the first paragraph with enough detail to be considered article content for extraction.</p>
      <p>This is the second paragraph with additional useful details for the extracted article body.</p>
    </article>
  </body>
</html>`

	article := extractArticle(htmlDoc)
	if article.Title != "Steam Security Alert" {
		t.Fatalf("unexpected title %q", article.Title)
	}
	if article.Source != "Example News" {
		t.Fatalf("unexpected source %q", article.Source)
	}
	if article.Summary != "Short summary here" {
		t.Fatalf("unexpected summary %q", article.Summary)
	}
	if article.Content == "" {
		t.Fatalf("expected content to be extracted")
	}
}
